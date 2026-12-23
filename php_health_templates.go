package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	phpHealthTemplatesRoute = "/api/sites/php-health/templates"
	phpHealthRegisterRoute  = "/api/sites/php-health/register"
)

func (s *System) loadPHPHealthTemplates() ([]phpHealthRecord, string, error) {
	return loadPHPHealthRecords(filepath.Join(s.dataDir, "php-health", "templates", "catalog.json"))
}

func (a *App) phpHealthTemplates(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if a.phpHealthWebsite(w, r) == nil {
			return
		}
		templates, _, err := a.system.loadPHPHealthTemplates()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Could not load reusable checks.")
			return
		}
		writeJSON(w, http.StatusOK, phpHealthViews(templates))
		return
	}
	if !a.canManagePHPWorkerSettings(r) {
		writeError(w, http.StatusForbidden, "Only the panel owner can approve or revoke reusable checks.")
		return
	}

	a.phpHealthMu.Lock()
	defer a.phpHealthMu.Unlock()
	templates, path, err := a.system.loadPHPHealthTemplates()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load reusable checks.")
		return
	}
	var activity, detail string
	switch r.Method {
	case http.MethodPut:
		site := a.phpHealthWebsite(w, r)
		if site == nil {
			return
		}
		record, ok := a.approvePHPHealthTemplate(w, r, *site, templates)
		if !ok {
			return
		}
		templates = append(templates, record)
		activity, detail = "Private PHP check approved for reuse", site.Domain
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		index := findPHPHealthRecord(templates, id)
		if index < 0 {
			writeError(w, http.StatusNotFound, "Reusable check not found.")
			return
		}
		templates = append(templates[:index], templates[index+1:]...)
		activity, detail = "Reusable PHP check approval revoked", id
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		writeError(w, http.StatusMethodNotAllowed, "Use GET, PUT or DELETE.")
		return
	}

	if err := savePHPHealthRecords(path, templates); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save reusable checks.")
		return
	}
	_ = a.store.AddActivity(activity, detail, "info")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) approvePHPHealthTemplate(w http.ResponseWriter, r *http.Request, site Site, templates []phpHealthRecord) (phpHealthRecord, bool) {
	var input struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if decodeJSONWithLimit(r, &input, 1024) != nil || !phpHealthID.MatchString(input.ID) || phpHealthName(input.Name) == "" {
		writeError(w, http.StatusBadRequest, "Choose an existing private check and enter a valid reusable check name.")
		return phpHealthRecord{}, false
	}
	name := phpHealthName(input.Name)
	for _, record := range templates {
		if strings.EqualFold(record.Name, name) {
			writeError(w, http.StatusConflict, "A reusable check with that name already exists.")
			return phpHealthRecord{}, false
		}
	}
	records, _, err := a.system.loadPHPHealth(site.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load private checks.")
		return phpHealthRecord{}, false
	}
	index := findPHPHealthRecord(records, input.ID)
	if index < 0 || records[index].TemplateID != "" {
		writeError(w, http.StatusNotFound, "Directly registered check not found for this website.")
		return phpHealthRecord{}, false
	}
	spec, err := a.system.openPHPHealthSpec(records[index])
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not open the private check configuration.")
		return phpHealthRecord{}, false
	}
	home := siteHome(site)
	if spec.Home != home || approvedPHPHealthExecutable(home, spec.Executable) != nil {
		writeError(w, http.StatusBadRequest, "The registered executable is no longer available for approval.")
		return phpHealthRecord{}, false
	}
	hash, err := phpHealthExecutableHash(spec.Executable)
	if err != nil || hash != spec.ExecutableHash {
		writeError(w, http.StatusBadRequest, "Register the current executable before approving it for reuse.")
		return phpHealthRecord{}, false
	}
	relative, err := filepath.Rel(home, spec.Executable)
	if err != nil {
		writeError(w, http.StatusBadRequest, "The registered executable is no longer available for approval.")
		return phpHealthRecord{}, false
	}
	spec.Executable, spec.Home = relative, ""
	spec.WorkerUID, spec.WorkerGID, spec.WorkerPHP = 0, 0, ""

	id, err := randomToken(16)
	encoded, _ := json.Marshal(spec)
	sealed, sealErr := a.system.EncryptSecret(string(encoded))
	if err != nil || sealErr != nil {
		writeError(w, http.StatusInternalServerError, "Could not approve this check for reuse.")
		return phpHealthRecord{}, false
	}
	return phpHealthRecord{ID: id, Name: name, Sealed: sealed}, true
}

func (a *App) phpHealthTemplateRegistration(w http.ResponseWriter, r *http.Request) {
	site := a.phpHealthWebsite(w, r)
	if site == nil {
		return
	}
	a.phpHealthMu.Lock()
	defer a.phpHealthMu.Unlock()
	records, path, err := a.system.loadPHPHealth(site.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load private checks.")
		return
	}
	var activity string
	switch r.Method {
	case http.MethodPost:
		record, ok := a.registerPHPHealthTemplate(w, r, *site, records)
		if !ok {
			return
		}
		records = append(records, record)
		activity = "Approved PHP check registered"
	case http.MethodDelete:
		index := findPHPHealthRecord(records, r.URL.Query().Get("id"))
		if index < 0 || records[index].TemplateID == "" {
			writeError(w, http.StatusNotFound, "Reusable check registration not found for this website.")
			return
		}
		records = append(records[:index], records[index+1:]...)
		activity = "Approved PHP check registration removed"
	default:
		w.Header().Set("Allow", "POST, DELETE")
		writeError(w, http.StatusMethodNotAllowed, "Use POST or DELETE.")
		return
	}
	if err := savePHPHealthRecords(path, records); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save private checks.")
		return
	}
	_ = a.store.AddActivity(activity, site.Domain, "info")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) registerPHPHealthTemplate(w http.ResponseWriter, r *http.Request, site Site, records []phpHealthRecord) (phpHealthRecord, bool) {
	id := phpHealthRequestedID(r)
	if id == "" {
		writeError(w, http.StatusBadRequest, "Send only an approved reusable check ID.")
		return phpHealthRecord{}, false
	}
	templates, _, err := a.system.loadPHPHealthTemplates()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load reusable checks.")
		return phpHealthRecord{}, false
	}
	index := findPHPHealthRecord(templates, id)
	if index < 0 {
		writeError(w, http.StatusNotFound, "Reusable check not found.")
		return phpHealthRecord{}, false
	}
	template := templates[index]
	for _, existing := range records {
		if existing.TemplateID == id || strings.EqualFold(existing.Name, template.Name) {
			writeError(w, http.StatusConflict, "A check with that name is already registered for this website.")
			return phpHealthRecord{}, false
		}
	}
	if len(records) >= 20 {
		writeError(w, http.StatusBadRequest, "Website check limit reached.")
		return phpHealthRecord{}, false
	}
	spec, err := a.system.phpHealthTemplateSpec(site, template)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not open the approved check configuration.")
		return phpHealthRecord{}, false
	}
	if err := approvedPHPHealthExecutable(spec.Home, spec.Executable); err != nil {
		writeError(w, http.StatusBadRequest, "Ask the panel owner to install the approved executable in this website’s private check directory.")
		return phpHealthRecord{}, false
	}
	hash, err := phpHealthExecutableHash(spec.Executable)
	if err != nil || hash != spec.ExecutableHash {
		writeError(w, http.StatusBadRequest, "This website’s executable does not match the approved check.")
		return phpHealthRecord{}, false
	}
	recordID, err := randomToken(16)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not register the approved check.")
		return phpHealthRecord{}, false
	}
	return phpHealthRecord{ID: recordID, Name: template.Name, TemplateID: id}, true
}

func (s *System) openPHPHealthSpec(record phpHealthRecord) (phpHealthSpec, error) {
	var spec phpHealthSpec
	decoded, err := s.DecryptSecret(record.Sealed)
	if err != nil {
		return spec, err
	}
	err = json.Unmarshal([]byte(decoded), &spec)
	return spec, err
}

func (s *System) phpHealthTemplateSpec(site Site, template phpHealthRecord) (phpHealthSpec, error) {
	spec, err := s.openPHPHealthSpec(template)
	relative := spec.Executable
	privatePrefix := filepath.Join(".litecp-health", "bin") + string(os.PathSeparator)
	if err != nil || spec.Home != "" || len(spec.ExecutableHash) != 64 ||
		filepath.Clean(relative) != relative || !strings.HasPrefix(relative, privatePrefix) {
		return phpHealthSpec{}, errors.New("invalid approved check configuration")
	}
	spec.Home = siteHome(site)
	if spec.Home == "" {
		return phpHealthSpec{}, errors.New("approved check website home could not be resolved")
	}
	spec.Executable = filepath.Join(spec.Home, relative)
	return spec, nil
}

func (a *App) phpHealthRunSpec(w http.ResponseWriter, site Site, record phpHealthRecord) ([]byte, bool) {
	if record.TemplateID == "" {
		spec, err := a.system.DecryptSecret(record.Sealed)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Could not open the private check configuration.")
			return nil, false
		}
		return []byte(spec), true
	}
	templates, _, err := a.system.loadPHPHealthTemplates()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load reusable checks.")
		return nil, false
	}
	index := findPHPHealthRecord(templates, record.TemplateID)
	if index < 0 {
		writeError(w, http.StatusConflict, "The panel owner revoked approval for this reusable check.")
		return nil, false
	}
	spec, err := a.system.phpHealthTemplateSpec(site, templates[index])
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not open the approved check configuration.")
		return nil, false
	}
	encoded, _ := json.Marshal(spec)
	return encoded, true
}
