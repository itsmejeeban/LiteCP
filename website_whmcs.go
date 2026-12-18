package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const adoptedWHMCSGuard = `
    # LiteCP WHMCS protection
    if ($uri ~ "^/(configuration[.]php|crons)(/|$)") { return 403; }
`

func (a *App) convertWebsiteWHMCS(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID         string `json:"id"`
		EnableCron bool   `json:"enableCron"`
	}
	if decodeJSONWithLimit(r, &input, 1024) != nil || !websiteCronID.MatchString(input.ID) {
		writeError(w, 400, "Invalid website conversion request")
		return
	}
	site := a.store.SiteByID(input.ID)
	if site == nil {
		writeError(w, 404, "Website not found")
		return
	}
	if site.AppType == "whmcs" && site.AdoptedWHMCS {
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if site.AppType != "regular" || site.Application != nil {
		writeError(w, 409, "Only an existing regular PHP website can be converted to WHMCS")
		return
	}
	if err := validateWHMCSFiles(*site, input.EnableCron); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if !a.system.demo && resourceEnabled(*site) {
		release, err := resourceRuntimeLock(site.ID, false)
		if err != nil {
			writeError(w, 409, "Cannot lock the website resource configuration: "+err.Error())
			return
		}
		defer release()
	}
	if err := a.adoptWHMCS(r.Context(), *site, input.EnableCron); err != nil {
		writeError(w, 502, err.Error())
		return
	}
	a.store.AddActivity("Website converted to WHMCS", site.Domain+" uses its existing PHP "+site.PHPVersion+" runtime", "success")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func validateWHMCSFiles(site Site, enableCron bool) error {
	if !domainPattern.MatchString(site.Domain) || !filepath.IsAbs(site.Root) || site.RuntimeUID < 1000 || site.RuntimeGID < 1000 {
		return errors.New("WHMCS requires a website with a valid document root and isolated PHP runtime")
	}
	root, err := filepath.EvalSymlinks(site.Root)
	if err != nil {
		return errors.New("The website document root is unavailable")
	}
	files := []string{"configuration.php"}
	if enableCron {
		files = append(files, filepath.Join("crons", "cron.php"))
	}
	for _, name := range files {
		path, err := filepath.EvalSymlinks(filepath.Join(root, name))
		if err == nil && pathWithinRoot(root, path) {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				continue
			}
		}
		return fmt.Errorf("The existing WHMCS file %s must be present inside the website document root", filepath.ToSlash(name))
	}
	return nil
}

func (a *App) adoptWHMCS(ctx context.Context, site Site, enableCron bool) error {
	s := a.system
	converted := site
	converted.AppType, converted.AppVersion, converted.AdoptedWHMCS, converted.Cron = "whmcs", "", true, enableCron
	var rollbacks []func() error
	rollback := func(cause error) error {
		for i := len(rollbacks) - 1; i >= 0; i-- {
			if err := rollbacks[i](); err != nil {
				cause = errors.Join(cause, fmt.Errorf("conversion rollback: %w", err))
			}
		}
		return cause
	}

	cronPath := filepath.Join(s.websiteCronConfigDir(), "litecp-"+site.ID)
	var priorCron []byte
	if !s.demo {
		var err error
		priorCron, err = os.ReadFile(cronPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("read the previous default cron: %w", err)
		}
		path, config, err := s.readHostingNginx(site)
		if err != nil {
			return err
		}
		next, err := protectAdoptedWHMCSNginx(string(config), site)
		if err != nil {
			return err
		}
		if resourceEnabled(site) {
			for _, name := range []string{"frontend.conf", "previous-nginx.conf"} {
				savedPath := filepath.Join(resourceDirectory(site.ID), name)
				info, err := os.Lstat(savedPath)
				if err != nil || !info.Mode().IsRegular() || !updateCredentialRootOwned(info) || info.Mode().Perm()&0022 != 0 || info.Size() > 1<<20 {
					return rollback(fmt.Errorf("cannot verify saved website routing %s", name))
				}
				data, err := os.ReadFile(savedPath)
				if err != nil {
					return rollback(err)
				}
				protected, err := protectAdoptedWHMCSNginx(string(data), site)
				if err != nil {
					return rollback(err)
				}
				if protected != string(data) {
					if err := writeAtomic(savedPath, []byte(protected), info.Mode().Perm()); err != nil {
						return rollback(err)
					}
					rollbacks = append(rollbacks, func() error { return writeAtomic(savedPath, data, info.Mode().Perm()) })
				}
			}
		}
		if next != string(config) {
			if err := writeApplicationRoutingFile(ctx, path, []byte(next)); err != nil {
				return rollback(fmt.Errorf("protect the existing WHMCS routes: %w", err))
			}
			rollbacks = append(rollbacks, func() error { return writeApplicationRoutingFile(context.Background(), path, config) })
		}
	}

	if enableCron {
		jobs, err := s.websiteCronJobs(site.ID)
		if err != nil {
			return rollback(fmt.Errorf("read website cron schedules: %w", err))
		}
		next := append([]WebsiteCronJob(nil), jobs...)
		standard := s.defaultWHMCSCronPattern(site.Root)
		changed := false
		for i := range next {
			if next[i].Enabled && standard.MatchString(strings.TrimSpace(next[i].Command)) {
				next[i].Enabled, next[i].UpdatedAt, changed = false, time.Now().UTC(), true
			}
		}
		if changed {
			if err := s.saveWebsiteCron(converted, next); err != nil {
				return rollback(fmt.Errorf("disable matching custom WHMCS schedules: %w", err))
			}
			rollbacks = append(rollbacks, func() error { return s.saveWebsiteCron(site, jobs) })
		}
	}
	if err := s.SetCron(converted, enableCron); err != nil {
		return rollback(fmt.Errorf("update WHMCS default cron: %w", err))
	}
	if !s.demo {
		rollbacks = append(rollbacks, func() error {
			if priorCron != nil {
				return writeAtomic(cronPath, priorCron, 0644)
			}
			if err := os.Remove(cronPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		})
	}
	if err := a.store.UpdateSite(site.ID, func(current *Site) {
		current.AppType, current.AppVersion, current.AdoptedWHMCS, current.Cron = converted.AppType, converted.AppVersion, true, enableCron
	}); err != nil {
		return rollback(fmt.Errorf("save the WHMCS application type: %w", err))
	}
	return nil
}

func (s *System) defaultWHMCSCronPattern(root string) *regexp.Regexp {
	// Only match a literal standalone invocation. Commands with extra options,
	// shell operators, or a wrapper may be doing other work and stay enabled.
	literals := func(paths ...string) string {
		var patterns []string
		for _, path := range paths {
			patterns = append(patterns, regexp.QuoteMeta(cronShellQuote(path)))
			if !strings.ContainsAny(path, "\"\\$`") {
				patterns = append(patterns, regexp.QuoteMeta(`"`+path+`"`))
			}
			if !strings.ContainsAny(path, " \t\r\n\"'\\$`|&;<>(){}*?[]") {
				patterns = append(patterns, regexp.QuoteMeta(path))
			}
		}
		return "(?:" + strings.Join(patterns, "|") + ")"
	}
	binaries := []string{"php", "/usr/bin/php"}
	for _, version := range supportedPHPVersions {
		binaries = append(binaries, s.phpBinary(version))
	}
	script := literals(filepath.Join(root, "crons", "cron.php"), "crons/cron.php", "./crons/cron.php")
	return regexp.MustCompile("^" + literals(binaries...) + "[ \\t]+(?:-q[ \\t]+)?" + script + "$")
}

func protectAdoptedWHMCSNginx(content string, site Site) (string, error) {
	var result strings.Builder
	depth, start, previous, matched := 0, 0, 0, 0
	var domain bool
	err := walkHostingNginx(content, func(args []string, end byte, offset int) error {
		if end == '}' {
			depth--
			if depth == 0 && start != 0 {
				if domain {
					matched++
					if !strings.Contains(content[start:offset], adoptedWHMCSGuard) {
						at := sslServerInsertion(content, start, site)
						result.WriteString(content[previous:at])
						result.WriteString(adoptedWHMCSGuard)
						previous = at
					}
				}
				start, domain = 0, false
			}
		} else if end == '{' {
			if depth == 0 && len(args) == 1 && args[0] == "server" {
				start = offset + 1
			}
			depth++
		} else if depth == 1 && start != 0 && args[0] == "server_name" {
			domain = domain || containsString(args[1:], site.Domain)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if depth != 0 || matched == 0 {
		return "", errors.New("Cannot identify the website's managed Nginx server blocks")
	}
	result.WriteString(content[previous:])
	return result.String(), nil
}
