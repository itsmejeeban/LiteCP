package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

//go:embed scripts/prepare-low-memory.sh
var lowMemoryInstaller string

//go:embed scripts/install-features.sh
var webmailFeatureInstaller string

//go:embed scripts/install-webmail-signon.sh
var webmailSignonInstaller string

//go:embed scripts/panel-bind.sh
var webmailPanelBindReader string

//go:embed deploy/litecp_signon.php
var webmailSignonPlugin string

type webmailSetupInput struct {
	Hostname    string `json:"hostname"`
	Certificate string `json:"certificate"`
	PrivateKey  string `json:"privateKey"`
	Port        int    `json:"port"`
}

func validateWebmailSetup(input webmailSetupInput) error {
	if !domainPattern.MatchString(input.Hostname) || !strings.Contains(input.Hostname, ".") {
		return fmt.Errorf("Enter a public mail hostname, such as mail.example.com.")
	}
	if input.Port < 1024 || input.Port > 65535 {
		return fmt.Errorf("Webmail port must be between 1024 and 65535.")
	}
	for _, path := range []string{input.Certificate, input.PrivateKey} {
		if !filepath.IsAbs(path) || strings.ContainsAny(path, "\r\n\t ;{}'\"\\") {
			return fmt.Errorf("Enter absolute certificate paths without spaces or configuration delimiters.")
		}
	}
	return nil
}

func stageWebmailInstaller(directory string) error {
	// Setup attempts have no sibling deploy directory. Keep the policy next
	// to prepare-low-memory.sh so it uses the same threshold as the panel.
	policy := strings.ReplaceAll(memoryProfileThreshold, "\r\n", "\n")
	if err := os.WriteFile(filepath.Join(directory, "memory-profile-threshold-kib"), []byte(policy), 0600); err != nil {
		return err
	}
	for name, content := range map[string]string{
		"prepare-low-memory.sh":     lowMemoryInstaller,
		"panel-bind.sh":             webmailPanelBindReader,
		"install-features.sh":       webmailFeatureInstaller,
		"install-webmail-signon.sh": webmailSignonInstaller,
		"selinux-runtime.sh":        selinuxRuntimeScript,
		"litecp_signon.php":         webmailSignonPlugin,
	} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(strings.ReplaceAll(content, "\r\n", "\n")), 0700); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) configureWebmail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	baseDirectory := filepath.Join(a.system.dataDir, "webmail-setup")
	directory := ""
	if latest, err := os.ReadFile(filepath.Join(baseDirectory, "latest")); err == nil {
		name := strings.TrimSpace(string(latest))
		if filepath.Base(name) == name && strings.HasPrefix(name, "attempt-") {
			directory = filepath.Join(baseDirectory, name)
		}
	}
	status := func() string {
		if directory == "" {
			return "not-started"
		}
		value, err := os.ReadFile(filepath.Join(directory, "result"))
		if err == nil {
			if strings.TrimSpace(string(value)) == "0" {
				return "complete"
			}
			return "failed"
		}
		if _, err := os.Stat(directory); err == nil {
			active, _ := runCommand(r.Context(), 5*time.Second, "systemctl", "is-active", "litecp-webmail-setup.service")
			if strings.TrimSpace(active) == "active" || strings.TrimSpace(active) == "activating" {
				return "running"
			}
			return "interrupted"
		}
		return "not-started"
	}
	if r.Method == http.MethodGet {
		setupStatus := status()
		response := map[string]any{
			"status":     setupStatus,
			"configured": a.system.WebmailAvailable() && setupStatus != "running",
			"url":        a.system.WebmailURL(),
		}
		// Mail tabs need only the current status, never setup logs or settings.
		if r.URL.Query().Get("statusOnly") == "1" {
			writeJSON(w, http.StatusOK, response)
			return
		}
		host := a.system.mailHostname(r.Context())
		port := 8444
		var saved webmailSetupInput
		if data, err := os.ReadFile(filepath.Join(directory, "request.json")); directory != "" && err == nil && json.Unmarshal(data, &saved) == nil {
			host = saved.Hostname
			port = saved.Port
		}
		var stageBytes []byte
		if directory != "" {
			stageBytes, _ = os.ReadFile(filepath.Join(directory, "progress"))
		}
		stage := strings.TrimSpace(string(stageBytes))
		logLines := []string{}
		if directory != "" {
			logLines = webmailSetupLog(filepath.Join(directory, "setup.log"))
		}
		response["hostname"] = host
		response["stage"] = stage
		response["log"] = logLines
		response["port"] = port
		response["certificate"] = "/etc/letsencrypt/live/" + host + "/fullchain.pem"
		response["privateKey"] = "/etc/letsencrypt/live/" + host + "/privkey.pem"
		response["logPath"] = filepath.Join(directory, "setup.log")
		writeJSON(w, http.StatusOK, response)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeError(w, 405, "Method not allowed.")
		return
	}
	if a.system.demo {
		writeError(w, 400, "Webmail installation is unavailable in preview mode.")
		return
	}
	if a.system.WebmailAvailable() {
		writeError(w, 409, "Webmail is already configured. Existing configuration was preserved.")
		return
	}
	if !a.store.Settings().EmailHostingEnabled {
		writeError(w, 400, "Enable email hosting before configuring webmail.")
		return
	}
	if status() == "running" {
		writeError(w, 409, "Webmail setup is already running.")
		return
	}
	var input webmailSetupInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	input.Hostname = strings.ToLower(strings.TrimSpace(input.Hostname))
	// Certificate locations are server-owned defaults, never browser-supplied paths.
	input.Certificate = filepath.Join("/etc/letsencrypt/live", input.Hostname, "fullchain.pem")
	input.PrivateKey = filepath.Join("/etc/letsencrypt/live", input.Hostname, "privkey.pem")
	if input.Port == 0 {
		input.Port = 8444
	}
	if err := validateWebmailSetup(input); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	listener, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(input.Port)))
	if err != nil {
		writeError(w, 400, "This webmail port is already in use or unavailable. Choose another port.")
		return
	}
	listener.Close()
	if err := os.MkdirAll(baseDirectory, 0700); err != nil {
		writeError(w, 500, "Cannot prepare webmail setup.")
		return
	}
	directory, err = os.MkdirTemp(baseDirectory, "attempt-")
	if err != nil {
		writeError(w, 500, "Cannot prepare a new setup attempt.")
		return
	}
	if err := os.WriteFile(filepath.Join(baseDirectory, "latest"), []byte(filepath.Base(directory)), 0600); err != nil {
		writeError(w, 500, "Cannot record setup status.")
		return
	}
	if err := stageWebmailInstaller(directory); err != nil {
		writeError(w, 500, "Cannot prepare webmail installer.")
		return
	}
	requestData, _ := json.Marshal(input)
	if err := os.WriteFile(filepath.Join(directory, "request.json"), requestData, 0600); err != nil {
		writeError(w, 500, "Cannot record setup details.")
		return
	}
	// A system service keeps installation alive when the browser closes and runs
	// outside the web service's read-only filesystem sandbox. Inputs are arguments.
	wrapper := `set -e; umask 077; cd "$1"; trap 'result=$?; printf "%s\n" "$result" > result' EXIT; exec > setup.log 2>&1
printf 'certificate' > progress
echo '[1/3] Checking hostname certificate'
export LITECP_MAIL_HOSTNAME="$2" LITECP_MAIL_CERT="$3" LITECP_MAIL_KEY="$4" LITECP_WEBMAIL_PORT="$5"
if ! test -s "$3" || ! test -s "$4" || ! openssl x509 -in "$3" -noout -checkhost "$2" -checkend 86400; then
  echo "Obtaining a trusted TLS certificate for $2. DNS and HTTP port 80 must reach this server."
  certbot certonly --nginx --non-interactive --agree-tos --register-unsafely-without-email --cert-name "$2" -d "$2" --keep-until-expiring
fi
openssl x509 -in "$3" -noout -checkhost "$2" -checkend 0
printf 'install' > progress
echo '[2/3] Installing and configuring webmail services'
/bin/bash ./install-features.sh mail
printf 'verify' > progress
echo '[3/3] Verifying webmail services'
nginx -t
systemctl is-active --quiet dovecot
printf 'complete' > progress
echo 'Webmail configuration completed successfully.'`
	_, err = runCommand(context.Background(), 15*time.Second, "systemd-run", "--quiet", "--collect", "--unit=litecp-webmail-setup", "--property=RuntimeMaxSec=3600", "--property=UMask=0077", "--", "/bin/bash", "-c", wrapper, "litecp-webmail-setup", directory, input.Hostname, input.Certificate, input.PrivateKey, strconv.Itoa(input.Port))
	if err != nil {
		writeError(w, 502, "Webmail setup could not start. Existing mailboxes were preserved; review server service logs.")
		return
	}
	a.store.AddActivity("Webmail setup started", input.Hostname+" background configuration requested", "info")
	writeJSON(w, 202, map[string]string{"status": "running"})
}
