package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

//go:embed deploy/php-worker-health.php
var phpWorkerHealthScript []byte

const phpHealthRunRoute = "/api/sites/php-health/run"

var phpHealthID = regexp.MustCompile("^[A-Za-z0-9_-]{1,96}$")
var phpHealthSlots = struct {
	sync.Mutex
	sites map[string]bool
}{sites: map[string]bool{}}

type phpHealthSpec struct {
	Executable       string   `json:"executable"`
	Arguments        []string `json:"arguments"`
	Input            string   `json:"input"`
	ExpectedExitCode int      `json:"expectedExitCode"`
	ExpectedResponse *string  `json:"expectedResponse,omitempty"`
	Home             string   `json:"home"`
	ExpectedHash     string   `json:"expectedHash"`
}

type phpHealthRecord struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Sealed string `json:"sealed"`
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

func validatePHPHealthSpec(spec *phpHealthSpec) error {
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
	if !a.canManagePHPWorkerSettings(r) {
		writeError(w, http.StatusForbidden, "Only the panel owner can manage or run private PHP checks.")
		return nil
	}
	site := a.store.SiteByID(r.URL.Query().Get("siteId"))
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
	path := filepath.Join(s.dataDir, "php-health", siteID+".json")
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

func (a *App) phpHealthSettings(w http.ResponseWriter, r *http.Request) {
	site := a.phpHealthWebsite(w, r)
	if site == nil {
		return
	}
	records, storage, err := a.system.loadPHPHealth(site.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load private checks.")
		return
	}
	switch r.Method {
	case http.MethodGet:
		views := make([]map[string]string, 0, len(records))
		for _, record := range records {
			views = append(views, map[string]string{"id": record.ID, "name": record.Name})
		}
		writeJSON(w, http.StatusOK, views)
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
		name := strings.TrimSpace(input.Name)
		if name == "" || len(name) > 80 || strings.ContainsAny(name, "\r\n\x00") {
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
		id := r.URL.Query().Get("id")
		found := false
		for i, record := range records {
			if record.ID == id {
				records = append(records[:i], records[i+1:]...)
				found = true
				break
			}
		}
		if !found {
			writeError(w, http.StatusNotFound, "Check not found for this website.")
			return
		}
	default:
		writeError(w, http.StatusMethodNotAllowed, "Use GET, PUT or DELETE.")
		return
	}
	encoded, _ := json.Marshal(records)
	if err := os.MkdirAll(filepath.Dir(storage), 0700); err != nil || writeAtomic(storage, encoded, 0600) != nil {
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
	var fields map[string]json.RawMessage
	var id string
	if decodeJSONWithLimit(r, &fields, 1024) != nil || len(fields) != 1 ||
		json.Unmarshal(fields["id"], &id) != nil || !phpHealthID.MatchString(id) {
		writeError(w, http.StatusBadRequest, "Send only a registered check ID.")
		return
	}
	records, _, err := a.system.loadPHPHealth(site.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load private checks.")
		return
	}
	var record *phpHealthRecord
	for i := range records {
		if records[i].ID == id {
			record = &records[i]
			break
		}
	}
	if record == nil {
		writeError(w, http.StatusNotFound, "Check not found for this website.")
		return
	}
	phpHealthSlots.Lock()
	if phpHealthSlots.sites[site.ID] || len(phpHealthSlots.sites) >= 2 {
		phpHealthSlots.Unlock()
		writeError(w, http.StatusTooManyRequests, "A private check is already running.")
		return
	}
	phpHealthSlots.sites[site.ID] = true
	phpHealthSlots.Unlock()
	defer func() {
		phpHealthSlots.Lock()
		delete(phpHealthSlots.sites, site.ID)
		phpHealthSlots.Unlock()
	}()

	spec, err := a.system.DecryptSecret(record.Sealed)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not open the private check configuration.")
		return
	}
	status := a.system.executePHPHealthCheck(r.Context(), *site, []byte(spec))
	_ = a.store.AddActivity("Private PHP check completed", site.Domain+" · "+status, "info")
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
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
	if spec.Home != home {
		return "policy_denied"
	}
	directory := filepath.Join(home, ".litecp-health")
	script := filepath.Join(directory, ".litecp-dispatch.php")
	if err := writeAtomic(script, phpWorkerHealthScript, 0644); err != nil {
		return "startup_failed"
	}
	socket := s.sitePHPSocket(site)
	if resourceEnabled(site) {
		socket = filepath.Join(resourceDirectory(site.ID), "php.sock")
	}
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
