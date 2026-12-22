package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	websiteBackupManifestName   = "website-backup.json"
	websiteBackupOperationsName = "operations.zip"
	websiteBackupServicesName   = "services.zip"
	websiteBackupManifestLimit  = 1 << 20
)

type websiteBackupManifest struct {
	Version    int      `json:"version"`
	SiteID     string   `json:"siteId"`
	Domain     string   `json:"domain"`
	Hosting    bool     `json:"hosting,omitempty"`
	Operations bool     `json:"operations,omitempty"`
	DNS        bool     `json:"dns,omitempty"`
	Cron       bool     `json:"cron,omitempty"`
	Mail       bool     `json:"mail,omitempty"`
	Warnings   []string `json:"warnings,omitempty"`
}

func (a *App) hostingMailBackupAllowed(site Site, archiveDomain string) bool {
	current := a.store.SiteByID(site.ID)
	return current != nil && current.HostingBackupMailExport && domainPattern.MatchString(archiveDomain) &&
		current.Domain == archiveDomain && site.Domain == archiveDomain
}

func (a *App) setWebsiteBackupMailExport(w http.ResponseWriter, r *http.Request) {
	if !a.signedInAPIOwner(r) {
		writeError(w, http.StatusForbidden, "A signed-in panel administrator is required.")
		return
	}
	var input struct {
		SiteID  string `json:"siteId"`
		Enabled bool   `json:"enabled"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if a.store.SiteByID(input.SiteID) == nil {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	if err := a.store.UpdateSite(input.SiteID, func(site *Site) {
		site.HostingBackupMailExport = input.Enabled
	}); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.store.AddActivity("Website backup mail export updated", input.SiteID, "success")
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": input.Enabled})
}

func writeWebsiteBackupManifest(directory string, manifest websiteBackupManifest) error {
	content, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if len(content) > websiteBackupManifestLimit {
		return errors.New("website backup manifest exceeds its size limit")
	}
	return writeAtomic(filepath.Join(directory, websiteBackupManifestName), content, 0600)
}

func (a *App) addWebsiteBackupComponents(ctx context.Context, site Site, directory string, hosting, includeDNS bool) (map[string]string, websiteBackupManifest, error) {
	manifest := websiteBackupManifest{Version: 2, SiteID: site.ID, Domain: site.Domain, Hosting: hosting}
	current := a.store.SiteByID(site.ID)
	if current == nil || current.Domain != site.Domain || current.Root != site.Root {
		return nil, manifest, errors.New("website changed during backup")
	}
	site = *current
	if hosting && site.DNSZone != nil && a.hostingDNSContainsProtectedName("", site) {
		includeDNS = false
	}
	if hosting && site.DNSZone != nil && !includeDNS {
		manifest.Warnings = append(manifest.Warnings, "The managed DNS zone requires administrator backup access.")
	}
	stage, err := os.MkdirTemp(directory, ".site-backup-services-")
	if err != nil {
		return nil, manifest, err
	}
	defer os.RemoveAll(stage)
	definitions, err := a.system.exportWebsiteBackupServiceDefinitions(ctx, site, includeDNS)
	if err != nil {
		return nil, manifest, err
	}
	for name, contents := range definitions {
		switch name {
		case websiteBackupDNSPart:
			manifest.DNS = true
		case websiteBackupCronPart:
			manifest.Cron = true
		default:
			return nil, manifest, errors.New("unknown website backup service")
		}
		if err := os.WriteFile(filepath.Join(stage, name), contents, 0600); err != nil {
			return nil, manifest, err
		}
	}
	if !hosting || a.hostingMailBackupAllowed(site, site.Domain) {
		manifest.Mail, err = a.captureWebsiteBackupMail(ctx, site, stage)
		if err != nil {
			return nil, manifest, err
		}
	}
	parts := map[string]string{}
	if manifest.DNS || manifest.Cron || manifest.Mail {
		filename := filepath.Join(directory, websiteBackupServicesName)
		if err := zipWebsiteTree(ctx, stage, filename, "services", nil); err != nil {
			return nil, manifest, err
		}
		parts[websiteBackupServicesName] = filename
	}
	return parts, manifest, nil
}

func loadWebsiteBackupManifest(directory string) (*websiteBackupManifest, error) {
	file := filepath.Join(directory, websiteBackupManifestName)
	info, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > websiteBackupManifestLimit {
		return nil, errors.New("invalid website backup manifest")
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var m websiteBackupManifest
	if json.Unmarshal(content, &m) != nil || m.Version != 2 || !hostingSiteIDPattern.MatchString(m.SiteID) ||
		!domainPattern.MatchString(m.Domain) || m.Domain != strings.ToLower(m.Domain) {
		return nil, errors.New("invalid website backup manifest")
	}
	return &m, nil
}

func stageExtraWebsiteBackupParts(ctx context.Context, outer, files string, preview *MigrationPreview, limit int64, freeBytes func(context.Context, string) (int64, error)) error {
	manifest, err := loadWebsiteBackupManifest(outer)
	if err != nil {
		return err
	}
	preview.WebsiteBackup = manifest
	originalBytes := preview.Bytes
	parts := []struct {
		name, prefix string
		present      bool
	}{
		{websiteBackupOperationsName, "operations", manifest != nil && manifest.Operations},
		{websiteBackupServicesName, "services", manifest != nil && (manifest.DNS || manifest.Cron || manifest.Mail)},
	}
	for _, p := range parts {
		archive := filepath.Join(outer, p.name)
		info, statErr := os.Lstat(archive)
		if errors.Is(statErr, os.ErrNotExist) && !p.present {
			continue
		}
		if statErr != nil || !p.present || !info.Mode().IsRegular() {
			return fmt.Errorf("backup component %s does not match its manifest", p.name)
		}
		if err := stageExtraWebsiteBackupZIP(ctx, archive, files, p.prefix, preview, limit, freeBytes); err != nil {
			return err
		}
	}
	if manifest != nil && (manifest.DNS || manifest.Cron || manifest.Mail) {
		for name, required := range map[string]bool{"dns.json": manifest.DNS, "cron.json": manifest.Cron, "mail.json": manifest.Mail} {
			info, err := os.Lstat(filepath.Join(files, "services", name))
			if (err == nil) != required || err == nil && !info.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("website backup %s is missing or unexpected", name)
			}
		}
		if !manifest.Mail {
			if _, err := os.Lstat(filepath.Join(files, "services", "mailboxes")); !errors.Is(err, os.ErrNotExist) {
				return errors.New("unexpected mailbox payload")
			}
		}
	}
	preview.BackupComponentBytes = preview.Bytes - originalBytes
	return nil
}

func stageExtraWebsiteBackupZIP(ctx context.Context, archive, root, prefix string, preview *MigrationPreview, limit int64, freeBytes func(context.Context, string) (int64, error)) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	if len(z.File) > maxBackupMembers {
		return errors.New("website backup contains too many entries")
	}
	var required int64
	seen := make(map[string]bool, len(z.File))
	for _, entry := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, err := safeArchiveName(entry.Name)
		dir := entry.Mode().IsDir()
		if err != nil || seen[name] || !websiteBackupExtraPath(name, prefix, dir) || (!dir && !entry.Mode().IsRegular()) {
			return fmt.Errorf("unsafe or unexpected website backup entry in %s", prefix)
		}
		seen[name] = true
		if (name == "services/dns.json" || name == "services/cron.json") && entry.UncompressedSize64 > websiteBackupDefinitionLimit ||
			name == "services/mail.json" && entry.UncompressedSize64 > 2<<20 {
			return errors.New("website backup service definition is too large")
		}
		remaining := limit - preview.Bytes - required
		if remaining < 0 || entry.UncompressedSize64 > uint64(remaining) {
			return errors.New("website backup exceeds extraction limit")
		}
		required += int64(entry.UncompressedSize64)
	}
	available, err := freeBytes(ctx, root)
	if err != nil || available < required+(256<<20) {
		return errors.New("insufficient space to inspect website backup components")
	}
	for _, entry := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, _ := safeArchiveName(entry.Name)
		if err := secureEnsureManagedDirectory(root, filepath.ToSlash(filepath.Dir(name)), 0700, os.Getuid(), os.Getgid()); err != nil {
			return err
		}
		if entry.Mode().IsDir() {
			if err := secureEnsureManagedDirectory(root, name, 0700, os.Getuid(), os.Getgid()); err != nil {
				return err
			}
			continue
		}
		src, err := entry.Open()
		if err != nil {
			return err
		}
		n, writeErr := secureWriteManagedNoReplace(root, name, migrationContextReader{ctx, src}, int64(entry.UncompressedSize64), 0600, os.Getuid(), os.Getgid())
		src.Close()
		if writeErr != nil {
			return writeErr
		}
		if n != int64(entry.UncompressedSize64) {
			return errors.New("website backup member size mismatch")
		}
		preview.Files++
		preview.Bytes += n
	}
	return nil
}

func websiteBackupExtraPath(name, prefix string, dir bool) bool {
	if name == prefix {
		return dir
	}
	relative, ok := strings.CutPrefix(name, prefix+"/")
	if !ok {
		return false
	}
	top, more, _ := strings.Cut(relative, "/")
	switch prefix {
	case "operations":
		return (top == "logs" || top == "tmp" || top == ".trash") && (more != "" || dir)
	case "services":
		return top == "mailboxes" && (more != "" || dir) || more == "" && !dir && (top == "mail.json" || top == "dns.json" || top == "cron.json")
	}
	return false
}

func (a *App) createExpandedWebsiteBackup(ctx context.Context, site Site, databases []ManagedDatabase) (Backup, error) {
	return a.system.CreateBackup(ctx, site, databases, func(ctx context.Context, directory string) (int64, []string, error) {
		_, manifest, err := a.addWebsiteBackupComponents(ctx, site, directory, false, true)
		if err != nil {
			return 0, nil, err
		}
		var includedBytes int64
		if home := siteHome(site); home != "" {
			report, err := zipWebsiteBackupOperations(ctx, home, filepath.Join(directory, websiteBackupOperationsName), 0, site.ID)
			if err != nil {
				return 0, nil, fmt.Errorf("archive website logs, temporary files, and Trash: %w", err)
			}
			manifest.Operations = true
			manifest.Warnings = append(manifest.Warnings, report.warnings()...)
			includedBytes = report.Bytes
		}
		if err := writeWebsiteBackupManifest(directory, manifest); err != nil {
			return 0, nil, err
		}
		return includedBytes, manifest.Warnings, nil
	})
}
