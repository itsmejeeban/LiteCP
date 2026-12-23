package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed deploy/php-worker-health.php
var phpWorkerHealthScript []byte

const phpHealthRunRoute = "/api/sites/php-health/run"

var phpHealthID = regexp.MustCompile("^[A-Za-z0-9_-]{1,96}$")

type phpHealthLimiter struct {
	sync.Mutex
	sites, runtimes map[string]*phpHealthUsage
	active          int
}

type phpHealthUsage struct {
	active int
	last   time.Time
}

var phpHealthSlots = phpHealthLimiter{sites: map[string]*phpHealthUsage{}, runtimes: map[string]*phpHealthUsage{}}

func (l *phpHealthLimiter) reserve(site, runtime string, now time.Time) (func(), bool) {
	l.Lock()
	defer l.Unlock()
	usage := func(entries map[string]*phpHealthUsage, key string) *phpHealthUsage {
		for id, entry := range entries {
			if entry.active == 0 && now.Sub(entry.last) > time.Minute {
				delete(entries, id)
			}
		}
		if entries[key] == nil {
			entries[key] = &phpHealthUsage{}
		}
		return entries[key]
	}
	if l.active >= 4 {
		return nil, false
	}
	siteUsage, runtimeUsage := usage(l.sites, site), usage(l.runtimes, runtime)
	if siteUsage.active != 0 || runtimeUsage.active >= 2 ||
		now.Sub(siteUsage.last) < 3*time.Second || now.Sub(runtimeUsage.last) < 500*time.Millisecond {
		return nil, false
	}
	siteUsage.active++
	runtimeUsage.active++
	l.active++
	siteUsage.last, runtimeUsage.last = now, now
	return func() {
		l.Lock()
		defer l.Unlock()
		siteUsage.active--
		runtimeUsage.active--
		l.active--
	}, true
}

type phpHealthSpec struct {
	Executable       string   `json:"executable"`
	ExecutableHash   string   `json:"executableHash"`
	TimeoutSeconds   int      `json:"timeoutSeconds"`
	WorkerUID        int      `json:"workerUid"`
	WorkerGID        int      `json:"workerGid"`
	WorkerPHP        string   `json:"workerPhp"`
	Arguments        []string `json:"arguments"`
	Input            string   `json:"input"`
	ExpectedExitCode int      `json:"expectedExitCode"`
	ExpectedResponse *string  `json:"expectedResponse,omitempty"`
	Home             string   `json:"home"`
	ExpectedHash     string   `json:"expectedHash"`
}

type phpHealthRecord struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Sealed     string `json:"sealed,omitempty"`
	TemplateID string `json:"templateId,omitempty"`
}

type phpHealthView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	TemplateID string `json:"templateId,omitempty"`
}

var errPHPExecutableUnavailable = errors.New("the executable is missing or unreadable")
var errPHPExecutablePolicy = errors.New("the executable is outside the approved private location or has unsafe permissions")

func approvedPHPHealthExecutable(home, target string) error {
	private := filepath.Join(home, ".litecp-health")
	bin := filepath.Join(private, "bin")
	if !filepath.IsAbs(target) || filepath.Clean(target) != target || !strings.HasPrefix(target, bin+string(os.PathSeparator)) {
		return errPHPExecutablePolicy
	}
	// Verify every ancestor and reject links before the worker uses the same
	// name. The site UID cannot modify these root-owned directory entries.
	for entry := target; ; entry = filepath.Dir(entry) {
		info, err := os.Lstat(entry)
		if err != nil {
			return errPHPExecutableUnavailable
		}
		if !updateCredentialRootOwned(info) || info.Mode().Perm()&0022 != 0 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSymlink) != 0 {
			return errPHPExecutablePolicy
		}
		if entry == target {
			if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
				return errPHPExecutableUnavailable
			}
		} else if !info.IsDir() {
			return errPHPExecutablePolicy
		}
		if filepath.Dir(entry) == entry {
			return nil
		}
	}
}

func phpHealthExecutableHash(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", errPHPExecutableUnavailable
	}
	defer f.Close()
	digest := sha256.New()
	const limit = 64 << 20
	n, err := io.Copy(digest, io.LimitReader(f, limit+1))
	if err != nil || n > limit {
		return "", errPHPExecutableUnavailable
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func validatePHPHealthSpec(spec *phpHealthSpec) error {
	if spec.TimeoutSeconds == 0 {
		spec.TimeoutSeconds = 4
	}
	if spec.TimeoutSeconds < 1 || spec.TimeoutSeconds > 10 {
		return errors.New("Choose a check timeout from 1 to 10 seconds.")
	}
	if len(spec.Executable) > 1024 || strings.ContainsAny(spec.Executable, "\r\n\x00") || len(spec.Arguments) > 16 ||
		len(spec.Input) > 4096 || spec.ExpectedExitCode < 0 || spec.ExpectedExitCode > 255 ||
		spec.ExpectedExitCode == 137 || spec.ExpectedExitCode >= 124 && spec.ExpectedExitCode <= 127 {
		return errors.New("Invalid check configuration or reserved exit code.")
	}
	for _, arg := range spec.Arguments {
		if len(arg) > 256 || strings.ContainsRune(arg, 0) {
			return errors.New("A check argument is invalid.")
		}
	}
	spec.ExpectedHash = ""
	if spec.ExpectedResponse != nil {
		if len(*spec.ExpectedResponse) > 4096 {
			return errors.New("Expected response is too long.")
		}
		digest := sha256.Sum256([]byte(*spec.ExpectedResponse))
		spec.ExpectedHash = hex.EncodeToString(digest[:])
		spec.ExpectedResponse = nil
	}
	if spec.Arguments == nil {
		spec.Arguments = []string{}
	}
	return nil
}

func (a *App) phpHealthWebsite(w http.ResponseWriter, r *http.Request) *Site {
	owner := a.canManagePHPWorkerSettings(r)
	account := hostingAccountFromRequest(r)
	hostingAllowed := r.Method == http.MethodGet ||
		r.URL.Path == phpHealthRunRoute && r.Method == http.MethodPost ||
		r.URL.Path == phpHealthRegisterRoute && (r.Method == http.MethodPost || r.Method == http.MethodDelete)
	if !owner && (account == nil || !hostingAllowed || validExternalAPIGrant(r)) {
		writeError(w, http.StatusForbidden, "Only the panel owner can manage private check definitions. Hosting users can register approved checks and run checks for their website.")
		return nil
	}
	site := a.hostingSiteForRequest(r, r.URL.Query().Get("siteId"))
	if site == nil {
		writeError(w, http.StatusNotFound, "Website not found.")
		return nil
	}
	if a.system.demo || siteHome(*site) == "" || !phpHealthID.MatchString(site.ID) ||
		site.RuntimeUID <= 0 || site.RuntimeGID <= 0 || !hostingRuntimeExclusive(*site, a.store.Sites()) ||
		(site.Application != nil && site.Application.Enabled) ||
		validatePHPVersionSwitch(site.PHPVersion) != nil || site.PHPVersion == "7.3" {
		writeError(w, http.StatusConflict, "Private checks require an isolated managed website with native PHP-FPM 7.4 or newer.")
		return nil
	}
	return site
}

func (s *System) loadPHPHealth(siteID string) ([]phpHealthRecord, string, error) {
	return loadPHPHealthRecords(filepath.Join(s.dataDir, "php-health", siteID+".json"))
}

func loadPHPHealthRecords(path string) ([]phpHealthRecord, string, error) {
	content, err := os.ReadFile(path)
	records := []phpHealthRecord{}
	if errors.Is(err, os.ErrNotExist) {
		return records, path, nil
	}
	if err != nil || json.Unmarshal(content, &records) != nil {
		return nil, path, errors.New("could not load the private checks")
	}
	return records, path, nil
}

func savePHPHealthRecords(path string, records []phpHealthRecord) error {
	encoded, err := json.Marshal(records)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return writeAtomic(path, encoded, 0600)
}

func phpHealthViews(records []phpHealthRecord) []phpHealthView {
	views := make([]phpHealthView, 0, len(records))
	for _, record := range records {
		views = append(views, phpHealthView{ID: record.ID, Name: record.Name, TemplateID: record.TemplateID})
	}
	return views
}

func findPHPHealthRecord(records []phpHealthRecord, id string) int {
	for i, record := range records {
		if record.ID == id {
			return i
		}
	}
	return -1
}

func phpHealthName(name string) string {
	name = strings.TrimSpace(name)
	if len(name) > 80 || strings.ContainsAny(name, "\r\n\x00") {
		return ""
	}
	return name
}

func phpHealthRequestedID(r *http.Request) string {
	var fields map[string]json.RawMessage
	var id string
	if decodeJSONWithLimit(r, &fields, 1024) != nil || len(fields) != 1 ||
		json.Unmarshal(fields["id"], &id) != nil || !phpHealthID.MatchString(id) {
		return ""
	}
	return id
}

func (a *App) phpHealthSettings(w http.ResponseWriter, r *http.Request) {
	site := a.phpHealthWebsite(w, r)
	if site == nil {
		return
	}
	if r.Method != http.MethodGet {
		a.phpHealthMu.Lock()
		defer a.phpHealthMu.Unlock()
	}
	records, storage, err := a.system.loadPHPHealth(site.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load private checks.")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, phpHealthViews(records))
		return
	case http.MethodPut:
		var input struct {
			Name string        `json:"name"`
			Spec phpHealthSpec `json:"spec"`
		}
		if len(records) >= 20 || decodeJSONWithLimit(r, &input, 16<<10) != nil {
			writeError(w, http.StatusBadRequest, "Invalid check or website check limit reached.")
			return
		}
		name := phpHealthName(input.Name)
		if name == "" {
			writeError(w, http.StatusBadRequest, "Enter a valid check name.")
			return
		}
		for _, record := range records {
			if strings.EqualFold(record.Name, name) {
				writeError(w, http.StatusConflict, "A check with that name already exists.")
				return
			}
		}
		if err := validatePHPHealthSpec(&input.Spec); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := approvedPHPHealthExecutable(siteHome(*site), input.Spec.Executable); err != nil {
			writeError(w, http.StatusBadRequest, "Choose a readable root-managed executable inside this website’s approved private directory.")
			return
		}
		hash, err := phpHealthExecutableHash(input.Spec.Executable)
		if err != nil {
			writeError(w, http.StatusBadRequest, "Could not approve the executable.")
			return
		}
		input.Spec.ExecutableHash = hash
		id, err := randomToken(16)
		input.Spec.Home = siteHome(*site)
		encoded, _ := json.Marshal(input.Spec)
		sealed, protectErr := a.system.EncryptSecret(string(encoded))
		if err != nil || protectErr != nil {
			writeError(w, http.StatusInternalServerError, "Could not save the private check.")
			return
		}
		records = append(records, phpHealthRecord{ID: id, Name: name, Sealed: sealed})
	case http.MethodDelete:
		index := findPHPHealthRecord(records, r.URL.Query().Get("id"))
		if index < 0 {
			writeError(w, http.StatusNotFound, "Check not found for this website.")
			return
		}
		records = append(records[:index], records[index+1:]...)
	default:
		writeError(w, http.StatusMethodNotAllowed, "Use GET, PUT or DELETE.")
		return
	}
	if err := savePHPHealthRecords(storage, records); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save private checks.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) runPHPHealthCheck(w http.ResponseWriter, r *http.Request) {
	site := a.phpHealthWebsite(w, r)
	if site == nil {
		return
	}
	// Reject all other fields so the running request can never supply the
	// invocation, including arguments, expected output or stdin.
	id := phpHealthRequestedID(r)
	if id == "" {
		writeError(w, http.StatusBadRequest, "Send only a registered check ID.")
		return
	}
	spec, release := a.preparePHPHealthRun(w, *site, id)
	if release == nil {
		return
	}
	defer release()

	status := a.system.executePHPHealthCheck(r.Context(), *site, spec)
	_ = a.store.AddActivity("Private PHP check completed", site.Domain+" · "+status, "info")
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

func (a *App) preparePHPHealthRun(w http.ResponseWriter, site Site, id string) ([]byte, func()) {
	// A reusable check is accepted under the same lock as approval revocation.
	// Release the lock before running PHP, so other sites can start checks.
	a.phpHealthMu.Lock()
	defer a.phpHealthMu.Unlock()
	records, _, err := a.system.loadPHPHealth(site.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load private checks.")
		return nil, nil
	}
	index := findPHPHealthRecord(records, id)
	if index < 0 {
		writeError(w, http.StatusNotFound, "Check not found for this website.")
		return nil, nil
	}
	spec, ok := a.phpHealthRunSpec(w, site, records[index])
	if !ok {
		return nil, nil
	}
	runtime := a.system.phpUnitForVersion(site.PHPVersion)
	if resourceEnabled(site) {
		runtime = resourceUnit(site.ID, "php")
	}
	release, ok := phpHealthSlots.reserve(site.ID, runtime, time.Now())
	if !ok {
		writeError(w, http.StatusTooManyRequests, "Private check limit reached. Try again shortly.")
		return nil, nil
	}
	return spec, release
}

func (s *System) verifiedPHPHealthSocket(site Site) (string, error) {
	socket, config := s.sitePHPSocket(site), s.phpPoolConfigPath(site)
	dedicated := resourceEnabled(site)
	if dedicated {
		if !resourceRuntimeRead(site.ID).Enforced {
			return "", errors.New("dedicated PHP-FPM runtime is unavailable")
		}
		socket, config = resourceSocket(site.ID, "php"), filepath.Join(resourceDirectory(site.ID), "php.conf")
	} else if s.newPoolMaxChildren() < 2 {
		return "", errors.New("low-memory shared PHP-FPM runtime has no spare worker capacity")
	}
	configInfo, err := os.Lstat(config)
	if err != nil || !configInfo.Mode().IsRegular() || !updateCredentialRootOwned(configInfo) || configInfo.Mode().Perm()&0022 != 0 {
		return "", errors.New("PHP-FPM pool configuration could not be verified")
	}
	data, err := os.ReadFile(config)
	if err != nil {
		return "", errors.New("PHP-FPM pool configuration could not be read")
	}
	want := s.phpPoolConfigWithTuning(site, string(data))
	if dedicated {
		want, _, _ = resourceNativeConfigs(s, resourceRuntimePlan{Site: site, Policy: *site.ResourceLimits})
	}
	if string(data) != want {
		return "", errors.New("managed PHP-FPM pool configuration does not match this website")
	}
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm()&0002 != 0 {
		return "", errors.New("PHP-FPM socket could not be verified")
	}
	return socket, nil
}

func phpHealthDependencies(paths ...string) bool {
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || !updateCredentialRootOwned(info) || info.Mode().Perm()&0111 == 0 || info.Mode().Perm()&0022 != 0 {
			return false
		}
	}
	return true
}

func (s *System) executePHPHealthCheck(ctx context.Context, site Site, input []byte) string {
	var spec phpHealthSpec
	if json.Unmarshal(input, &spec) != nil || len(input) > 20000 {
		return "startup_failed"
	}
	home := siteHome(site)
	if err := approvedPHPHealthExecutable(home, spec.Executable); err != nil {
		if errors.Is(err, errPHPExecutableUnavailable) {
			return "executable_unavailable"
		}
		return "policy_denied"
	}
	if spec.Home != home || spec.ExecutableHash == "" || spec.TimeoutSeconds < 1 || spec.TimeoutSeconds > 10 {
		return "policy_denied"
	}
	if !phpHealthDependencies("/usr/bin/timeout", "/usr/bin/bwrap") {
		return "startup_failed"
	}
	socket, err := s.verifiedPHPHealthSocket(site)
	if err != nil {
		return "policy_denied"
	}
	spec.WorkerUID, spec.WorkerGID, spec.WorkerPHP = site.RuntimeUID, site.RuntimeGID, site.PHPVersion
	input, _ = json.Marshal(spec)
	directory := filepath.Join(home, ".litecp-health")
	script := filepath.Join(directory, ".litecp-dispatch.php")
	if err := writeAtomic(script, phpWorkerHealthScript, 0644); err != nil {
		return "startup_failed"
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(spec.TimeoutSeconds+4)*time.Second)
	defer cancel()
	data, err := privateFPMRequest(ctx, socket, script, directory, input)
	return phpHealthResult(data, err)
}

func phpHealthResult(data []byte, err error) string {
	if err != nil {
		var connectionError net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &connectionError) && connectionError.Timeout() {
			return "timeout"
		}
		return "startup_failed"
	}
	var result struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(data, &result) == nil {
		switch result.Status {
		case "passed", "policy_denied", "executable_unavailable", "startup_failed", "timeout", "unexpected_response", "output_limit":
			return result.Status
		}
	}
	return "startup_failed"
}
