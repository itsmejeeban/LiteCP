package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type websiteBackupJob struct {
	ID        string    `json:"id"`
	SiteID    string    `json:"siteId"`
	Hosting   bool      `json:"hosting,omitempty"`
	Status    string    `json:"status"`
	Message   string    `json:"message"`
	StartedAt time.Time `json:"startedAt"`
}

var websiteBackupWorkers = struct {
	sync.Mutex
	active map[string]bool
}{active: map[string]bool{}}

type websiteZIPBackup struct {
	RemotePath    string    `json:"remotePath,omitempty"`
	DestinationID string    `json:"destinationId,omitempty"`
	RemoteOnly    bool      `json:"remoteOnly,omitempty"`
	Hosting       bool      `json:"hosting,omitempty"`
	MailDomain    string    `json:"mailDomain,omitempty"`
	Warnings      []string  `json:"warnings,omitempty"`
	ID            string    `json:"id"`
	SiteID        string    `json:"siteId"`
	Domain        string    `json:"domain"`
	Size          int64     `json:"size"`
	CreatedAt     time.Time `json:"createdAt"`
}

func (item websiteZIPBackup) availableToHosting() bool {
	return item.Hosting && !item.RemoteOnly && item.RemotePath == "" && item.DestinationID == ""
}

func (a *App) hostingZIPBackupAvailable(site Site, item websiteZIPBackup) bool {
	return item.availableToHosting() && (item.MailDomain == "" || a.hostingMailBackupAllowed(site, item.MailDomain))
}

func websiteBackupPathWithoutLinks(name string) bool {
	absolute, err := filepath.Abs(name)
	if err != nil {
		return false
	}
	for current := absolute; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		if filepath.Dir(current) == current {
			return true
		}
	}
}

func hostingWebsiteBackupRootVerified(root string) bool {
	if !websiteBackupPathWithoutLinks(root) {
		return false
	}
	for _, directory := range []string{root, filepath.Dir(root)} {
		info, err := os.Lstat(directory)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 || !updateCredentialRootOwned(info) {
			return false
		}
	}
	return true
}

func loadWebsiteZIPBackup(root, id, siteID string) (websiteZIPBackup, error) {
	var item websiteZIPBackup
	if !liveJobIDPattern.MatchString(id) {
		return item, fmt.Errorf("invalid backup ID")
	}
	directory := filepath.Join(root, id)
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() {
		return item, fmt.Errorf("backup not found")
	}
	content, err := os.ReadFile(filepath.Join(directory, "manifest.json"))
	if err != nil || json.Unmarshal(content, &item) != nil || item.ID != id || item.SiteID != siteID {
		return item, fmt.Errorf("backup not found for this website")
	}
	if item.RemoteOnly && item.RemotePath != "" && item.DestinationID != "" {
		return item, nil
	}
	info, err = os.Lstat(filepath.Join(directory, "website.zip"))
	if err != nil || !info.Mode().IsRegular() || info.Size() != item.Size || item.Size <= 0 {
		return item, fmt.Errorf("backup archive is incomplete or unavailable")
	}
	return item, nil
}
func zipWebsite(ctx context.Context, root, destination string) error {
	return zipWebsiteTree(ctx, root, destination, "public_html", nil)
}
func zipWebsiteTree(ctx context.Context, root, destination, prefix string, excluded map[string]bool) error {
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer output.Close()
	archive := zip.NewWriter(output)
	err = filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		if excluded[filepath.ToSlash(relative)] {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return fmt.Errorf("unsupported link or special file: %s; backup stopped", relative)
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name = prefix + "/" + filepath.ToSlash(relative)
		if info.IsDir() {
			header.Name += "/"
		} else {
			header.Method = zip.Deflate
		}
		entry, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		input, err := secureOpenManaged(root, filepath.ToSlash(relative), os.O_RDONLY, 0)
		if err != nil {
			return err
		}
		defer input.Close()
		_, err = io.Copy(entry, migrationContextReader{ctx, input})
		return err
	})
	closeErr := archive.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func zipBackupParts(destination string, parts map[string]string) (err error) {
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := output.Close(); err == nil {
			err = closeErr
		}
	}()
	archive := zip.NewWriter(output)
	for name, path := range parts {
		entry, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return err
		}
		input, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(entry, input)
		input.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return output.Sync()
}

// Check the final ZIP directory against this job's components before publishing
// it. Read only the central directory so large archives do not need a second copy.
func verifyWebsiteZIPParts(directory string, parts map[string]string) error {
	archive, err := zip.OpenReader(filepath.Join(directory, "website.zip"))
	if err != nil {
		return err
	}
	defer archive.Close()
	seen := make(map[string]bool, len(parts))
	for _, entry := range archive.File {
		source, ok := parts[entry.Name]
		if !ok || seen[entry.Name] {
			return fmt.Errorf("unexpected website backup component")
		}
		info, err := os.Lstat(source)
		if err != nil || !info.Mode().IsRegular() || uint64(info.Size()) != entry.UncompressedSize64 {
			return fmt.Errorf("incomplete website backup component")
		}
		seen[entry.Name] = true
	}
	if len(seen) != len(parts) {
		return fmt.Errorf("missing website backup component")
	}
	return nil
}

func cleanupWebsiteZIPParts(directory string, groups ...map[string]string) error {
	for _, group := range groups {
		for name, file := range group {
			if name != filepath.Base(name) || name == "." || name == ".." ||
				name == "website.zip" || name == "manifest.json" || name == "job.json" ||
				file != filepath.Join(directory, name) {
				return fmt.Errorf("unexpected website backup temporary path")
			}
		}
	}
	for _, group := range groups {
		for _, file := range group {
			if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

func (a *App) websiteBackups(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		a.deleteWebsiteZIPBackup(w, r)
		return
	}
	hosting := hostingAccountFromRequest(r) != nil
	site := a.hostingSiteForRequest(r, r.URL.Query().Get("siteId"))
	if site == nil {
		writeError(w, 404, "Website not found.")
		return
	}
	root := a.system.websiteBackupsRoot(*site)
	if hosting && !a.system.demo && !hostingWebsiteBackupRootVerified(root) {
		writeError(w, 409, "Website backup storage needs administrator review.")
		return
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	if r.Method == http.MethodGet {
		if id := r.URL.Query().Get("id"); id != "" {
			if !liveJobIDPattern.MatchString(id) {
				writeError(w, 400, "Invalid backup ID")
				return
			}
			if item, err := loadWebsiteZIPBackup(root, id, site.ID); err != nil || (hosting && !a.hostingZIPBackupAvailable(*site, item)) {
				writeError(w, 404, "Complete backup not found for this website")
				return
			}
			var file *os.File
			var err error
			if hosting {
				file, err = secureOpenManaged(root, filepath.Join(id, "website.zip"), os.O_RDONLY, 0)
			} else {
				archive, cleanup, archiveErr := a.websiteBackupArchive(r.Context(), root, id, site.ID)
				if archiveErr != nil {
					writeError(w, 502, archiveErr.Error())
					return
				}
				defer cleanup()
				file, err = os.Open(archive)
			}
			if err != nil {
				writeError(w, 404, "Backup not found")
				return
			}
			defer file.Close()
			info, err := file.Stat()
			if err != nil || !info.Mode().IsRegular() {
				writeError(w, 500, "Cannot inspect backup")
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.zip"`, site.Domain, id))
			http.ServeContent(w, r, "website.zip", info.ModTime(), file)
			return
		}
		items := []websiteZIPBackup{}
		jobs := []websiteBackupJob{}
		entries, _ := os.ReadDir(root)
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			var job websiteBackupJob
			data, readErr := os.ReadFile(filepath.Join(root, entry.Name(), "job.json"))
			if readErr == nil && json.Unmarshal(data, &job) == nil && job.SiteID == site.ID && job.ID == entry.Name() && (!hosting || job.Hosting) {
				if job.Status == "running" {
					websiteBackupWorkers.Lock()
					active := websiteBackupWorkers.active[filepath.Join(root, job.ID)]
					websiteBackupWorkers.Unlock()
					if !active {
						job.Status = "interrupted"
						job.Message = "Panel restarted during backup. Partial files retained; create a new backup."
					}
				}
				if job.Status != "complete" {
					jobs = append(jobs, job)
				}
			}
			if item, err := loadWebsiteZIPBackup(root, entry.Name(), site.ID); err == nil && (!hosting || a.hostingZIPBackupAvailable(*site, item)) {
				items = append(items, item)
			}
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, 200, map[string]any{"items": items, "jobs": jobs})
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, 405, "Use GET, POST or DELETE")
		return
	}
	var input struct {
		Storage       string `json:"storage"`
		DestinationID string `json:"destinationId"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, "Choose backup storage")
		return
	}
	if input.Storage == "" {
		input.Storage = "local"
	}
	if input.Storage != "local" && input.Storage != "remote" && input.Storage != "both" {
		writeError(w, 400, "Invalid backup storage")
		return
	}
	if hosting && (input.Storage != "local" || input.DestinationID != "") {
		writeError(w, 403, "Hosting accounts can create local website backups.")
		return
	}
	if a.system.demo {
		writeError(w, 400, "Backup generation requires the installed server")
		return
	}
	var destination *BackupDestination
	if input.Storage != "local" {
		destination = a.store.BackupDestinationByID(input.DestinationID)
		if destination == nil {
			writeError(w, 400, "Choose a configured remote destination")
			return
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	available, err := migrationFreeBytes(ctx, root)
	if err != nil || available < 1<<30 {
		cancel()
		writeError(w, 409, "At least 1 GiB free space is required.")
		return
	}
	websiteBackupWorkers.Lock()
	for key := range websiteBackupWorkers.active {
		if filepath.Dir(key) == root {
			websiteBackupWorkers.Unlock()
			cancel()
			writeError(w, 409, "A backup is already running for this website.")
			return
		}
	}
	if len(websiteBackupWorkers.active) >= 2 {
		websiteBackupWorkers.Unlock()
		cancel()
		writeError(w, 409, "Two backups are already running. Try again after one finishes.")
		return
	}
	defer websiteBackupWorkers.Unlock()
	id, err := randomToken(18)
	if err != nil {
		cancel()
		writeError(w, 500, "Cannot allocate backup")
		return
	}
	id = safeSiteID(id)
	directory := filepath.Join(root, id)
	if err = os.Mkdir(directory, 0700); err != nil {
		cancel()
		writeError(w, 500, err.Error())
		return
	}
	job := websiteBackupJob{ID: id, SiteID: site.ID, Hosting: hosting, Status: "running", Message: "Creating backup in the background. You may close this page.", StartedAt: time.Now().UTC()}
	saveJob := func() error {
		data, err := json.Marshal(job)
		if err != nil {
			return err
		}
		return writeAtomic(filepath.Join(directory, "job.json"), data, 0600)
	}
	if err := saveJob(); err != nil {
		cancel()
		writeError(w, 500, "Could not save backup job")
		return
	}
	websiteBackupWorkers.active[directory] = true
	savedSite := *site
	requestHost := r.Host
	acceptedJob := job // Response snapshot must not race with worker status updates.
	go func() {
		defer cancel()
		defer func() {
			websiteBackupWorkers.Lock()
			delete(websiteBackupWorkers.active, directory)
			websiteBackupWorkers.Unlock()
		}()
		site := &savedSite
		var err error
		fail := func(err error) {
			job.Status = "failed"
			job.Message = "Backup stopped: " + err.Error() + ". Partial files retained; website data unchanged."
			if hosting {
				job.Message = "Backup stopped. Check website storage or contact your administrator."
				entries, _ := os.ReadDir(directory)
				for _, entry := range entries {
					if entry.Name() != "job.json" && !entry.IsDir() {
						_ = os.Remove(filepath.Join(directory, entry.Name()))
					}
				}
			}
			saveJob()
			a.recordOperationsEvent("backup", job.ID, "Website backup failed", site.Domain+": review the backup job for details.", "warning", "website-backups")
		}
		next, release, slotErr := enterMemoryJob(ctx)
		if slotErr != nil {
			fail(slotErr)
			return
		}
		defer release()
		ctx = next
		hostingUID := 0
		publicArchive := filepath.Join(directory, "public_html.zip")
		var fileReport websiteBackupFileReport
		if hosting {
			if site.RuntimeUID <= 0 || site.Root != defaultSiteRoot(site.Domain) {
				fail(fmt.Errorf("hosting backup requires an isolated website home"))
				return
			}
			if err := checkHostingHomeParents(*site); err != nil {
				fail(err)
				return
			}
			hostingUID = site.RuntimeUID
			fileReport, err = zipHostingWebsitePublicFiles(ctx, *site, publicArchive)
		} else {
			err = zipWebsite(ctx, site.Root, publicArchive)
		}
		if err != nil {
			fail(err)
			return
		}
		dumps, err := a.dumpWebsiteBackupDatabases(ctx, *site, directory, hosting)
		if err != nil {
			fail(err)
			return
		}
		if len(dumps) == 0 {
			path := filepath.Join(directory, "README.txt")
			if err = os.WriteFile(path, []byte("No managed database is associated with this website. External or unregistered databases are not included."), 0600); err != nil {
				fail(err)
				return
			}
			dumps["README.txt"] = path
		}
		if err = zipBackupParts(filepath.Join(directory, "databases.zip"), dumps); err != nil {
			fail(err)
			return
		}
		parts := map[string]string{"public_html.zip": publicArchive, "databases.zip": filepath.Join(directory, "databases.zip")}
		if home := siteHome(*site); home != "" {
			privateArchive := filepath.Join(directory, "home_directories.zip")
			privateReport, err := zipWebsiteBackupHome(ctx, home, privateArchive, hostingUID)
			if err != nil {
				fail(err)
				return
			}
			fileReport.add(privateReport)
			parts["home_directories.zip"] = privateArchive
			operationsArchive := filepath.Join(directory, websiteBackupOperationsName)
			operationsReport, err := zipWebsiteBackupOperations(ctx, home, operationsArchive, hostingUID, site.ID)
			if err != nil {
				fail(err)
				return
			}
			fileReport.add(operationsReport)
			parts[websiteBackupOperationsName] = operationsArchive
		}
		serviceParts, archiveManifest, err := a.addWebsiteBackupComponents(ctx, *site, directory, hosting, !hosting || !a.hostingDNSContainsProtectedName(requestHost, *site))
		if err != nil {
			fail(err)
			return
		}
		_, archiveManifest.Operations = parts[websiteBackupOperationsName]
		archiveManifest.Warnings = append(archiveManifest.Warnings, fileReport.warnings()...)
		if err := writeWebsiteBackupManifest(directory, archiveManifest); err != nil {
			fail(err)
			return
		}
		parts[websiteBackupManifestName] = filepath.Join(directory, websiteBackupManifestName)
		for name, filename := range serviceParts {
			parts[name] = filename
		}
		if err = zipBackupParts(filepath.Join(directory, "website.zip"), parts); err != nil {
			fail(err)
			return
		}
		if err = verifyWebsiteZIPParts(directory, parts); err != nil {
			fail(err)
			return
		}
		info, err := os.Stat(filepath.Join(directory, "website.zip"))
		if err != nil {
			fail(err)
			return
		}
		item := websiteZIPBackup{ID: id, SiteID: site.ID, Hosting: hosting, Domain: site.Domain, Size: info.Size(), CreatedAt: time.Now().UTC(), Warnings: archiveManifest.Warnings}
		if archiveManifest.Mail {
			item.MailDomain = archiveManifest.Domain
		}
		content, _ := json.Marshal(item)
		if err = writeAtomic(filepath.Join(directory, "manifest.json"), content, 0600); err != nil {
			fail(err)
			return
		}
		if destination != nil {
			job.Message = "Uploading backup to remote storage"
			_ = saveJob()
			temporaryFiles := []string{}
			for name := range dumps {
				temporaryFiles = append(temporaryFiles, name)
			}
			for name := range parts {
				temporaryFiles = append(temporaryFiles, name)
			}
			if err = a.uploadWebsiteZIP(ctx, directory, &item, *destination, input.Storage == "remote", temporaryFiles); err != nil {
				fail(err)
				return
			}
		}
		job.Status = "complete"
		job.Message = "Backup ready"
		if !item.RemoteOnly {
			if err := cleanupWebsiteZIPParts(directory, parts, dumps); err != nil {
				job.Message = "Backup ready. An administrator should review leftover temporary files."
				a.recordOperationsEvent("backup", job.ID, "Website backup cleanup incomplete", site.Domain+": review the backup job directory.", "warning", "website-backups")
			}
		}
		saveJob()
		a.store.AddActivity("Website backup completed", site.Domain, "success")
	}()
	writeJSON(w, http.StatusAccepted, acceptedJob)
}

func (a *App) dumpWebsiteBackupDatabases(ctx context.Context, site Site, directory string, hosting bool) (map[string]string, error) {
	if hosting {
		// A managed database can be deleted and recreated under another site.
		// Keep the ownership and grants check tied to the privileged dump.
		a.mutationMu.Lock()
		defer a.mutationMu.Unlock()
		current := a.store.SiteByID(site.ID)
		if current == nil || current.Root != site.Root || current.Domain != site.Domain {
			return nil, fmt.Errorf("website changed during backup")
		}
		site = *current
	}
	allDatabases := a.store.PublicState().Databases
	databases := map[string]ManagedDatabase{}
	for _, database := range allDatabases {
		if database.SiteID == site.ID {
			databases[database.Name] = database
		}
	}
	if _, recorded := databases[site.Database]; !recorded && site.Database != "" {
		databases[site.Database] = ManagedDatabase{SiteID: site.ID, Name: site.Database, Username: site.DBUser}
	}
	sites := a.store.Sites()
	dumps := map[string]string{}
	for name, database := range databases {
		if !databaseObjectPattern.MatchString(name) {
			return nil, fmt.Errorf("invalid database name")
		}
		if hosting {
			if verifyHostingDatabaseRecord(site, database, sites, allDatabases) != nil {
				return nil, fmt.Errorf("database is not isolated to this website")
			}
			if err := a.system.verifyHostingDatabaseGrants(ctx, database, false); err != nil {
				return nil, err
			}
		}
		path := filepath.Join(directory, name+".sql")
		_, err := runCommand(ctx, 5*time.Minute, firstAvailableCommand("mysqldump", "mariadb-dump"), "--protocol=socket", "--user=root", "--single-transaction", "--routines", "--triggers", "--events", "--result-file="+path, name)
		if err != nil {
			return nil, err
		}
		dumps[name+".sql"] = path
	}
	return dumps, nil
}

// DELETE resolves the saved backup owner without provisioning a deleted website
// or creating missing backup directories. The same handler serves retained ZIPs.
func (a *App) deleteWebsiteZIPBackup(w http.ResponseWriter, r *http.Request) {
	a.deleteWebsiteZIPBackupWithOperations(w, r, retainedWebsite, a.system.historyRemoteOperation)
}

func (a *App) deleteWebsiteZIPBackupWithOperations(w http.ResponseWriter, r *http.Request, retained func(string) (Site, error), remote func(context.Context, *BackupDestination, Backup, string, string) error) {
	var input struct {
		ID                    string
		Confirm, RemoveRemote bool
	}
	if decodeJSON(r, &input) != nil || !input.Confirm || !liveJobIDPattern.MatchString(input.ID) {
		writeError(w, 400, "Confirm permanent backup deletion.")
		return
	}
	siteID := r.URL.Query().Get("siteId")
	if !retainedWebsiteIDPattern.MatchString(siteID) {
		writeError(w, 400, "Invalid backup website ID.")
		return
	}
	hosting := hostingAccountFromRequest(r) != nil
	if hosting && input.RemoveRemote {
		writeError(w, 403, "Hosting accounts can delete local website backups.")
		return
	}
	site := a.hostingSiteForRequest(r, siteID)
	if site == nil {
		if hosting {
			writeError(w, 404, "Backup website not found.")
			return
		}
		saved, err := retained(siteID)
		if err != nil || saved.ID != siteID {
			writeError(w, 404, "Backup website not found.")
			return
		}
		site = &saved
	}
	root := a.system.websiteBackupsRoot(*site)
	if !hosting {
		root = a.restoreManualBackupRoot(*site)
	} else if !a.system.demo && !hostingWebsiteBackupRootVerified(root) {
		writeError(w, 409, "Website backup storage needs administrator review.")
		return
	}
	directory := filepath.Join(root, input.ID)
	websiteBackupWorkers.Lock()
	active := websiteBackupWorkers.active[directory]
	websiteBackupWorkers.Unlock()
	if active {
		writeError(w, 409, "Backup is still running. Wait until it finishes.")
		return
	}
	if !websiteBackupPathWithoutLinks(filepath.Join(directory, "manifest.json")) {
		writeError(w, 400, "Backup path could not be safely verified.")
		return
	}
	item, err := loadWebsiteZIPBackup(root, input.ID, site.ID)
	if err != nil || item.Size <= 0 || !domainPattern.MatchString(item.Domain) || (hosting && !item.availableToHosting()) {
		writeError(w, 404, "Complete backup not found for this website.")
		return
	}
	if input.RemoveRemote && item.RemotePath != "" {
		record := Backup{Path: item.Domain + "-" + item.ID + ".zip", RemotePath: item.RemotePath, Size: item.Size}
		if err := remote(r.Context(), a.store.BackupDestinationByID(item.DestinationID), record, "remove", ""); err != nil {
			writeError(w, 502, err.Error())
			return
		}
	}
	// Only this validated generated backup directory is removed. A failed remote
	// operation above leaves its local archive and manifest available for retry.
	if err := os.RemoveAll(directory); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	detail := "generated backup removed; website files and databases retained"
	if item.RemotePath != "" {
		if input.RemoveRemote {
			detail += "; remote copy removed"
		} else {
			detail += "; remote copy retained"
		}
	}
	a.store.AddActivity("Website backup removed", site.Domain+" "+detail, "warning")
	writeJSON(w, 200, map[string]bool{"ok": true})
}
