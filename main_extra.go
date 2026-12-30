package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (a *App) requestSite(r *http.Request) (*Site, error) {
	siteID := strings.TrimSpace(r.URL.Query().Get("siteId"))
	if hostingAccountFromRequest(r) != nil {
		site := a.hostingFileSite(r, siteID)
		if site == nil {
			return nil, errors.New("website not found")
		}
		return site, nil
	}
	if siteID == "server-explorer" && (r.Method != http.MethodGet || a.system.demo) {
		return nil, errors.New("Server File Explorer is read-only and requires the installed server")
	}
	if siteID == "server-explorer" && r.Method == http.MethodGet && !a.system.demo {
		for _, key := range []string{"path", "root"} {
			path := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(r.URL.Query().Get(key))), "/")
			for _, virtual := range []string{"proc", "sys", "dev", "run"} {
				if path == virtual || strings.HasPrefix(path, virtual+"/") {
					return nil, errors.New("virtual runtime filesystems are unavailable in Server File Explorer")
				}
			}
		}
		return &Site{ID: "server-explorer", Domain: "Server File Explorer", Root: "/"}, nil
	}
	if siteID == "" {
		return nil, errors.New("website is required")
	}
	site := a.store.SiteByID(siteID)
	if site == nil {
		return nil, errors.New("website not found")
	}
	return site, nil
}

func rollbackUploadedFiles(system *System, site Site, files []FileEntry) error {
	failures := []string{}
	for _, created := range files {
		if err := system.DeleteManagedPath(site, created.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, created.Path+": "+err.Error())
		}
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

func (a *App) files(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		site, err := a.requestSite(r)
		if err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		if usesHostingHome(r) {
			a.serveHostingHomeFiles(w, r, *site, false)
			return
		}
		listing, err := a.system.ListFiles(*site, r.URL.Query().Get("path"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if site.hostingPublicFiles {
			listing.Home = "/"
		}
		if listing.Path == "backups" && a.canTrashManualBackups(r, *site) {
			for i := range listing.Entries {
				entry := &listing.Entries[i]
				entry.ManualBackupFolder = entry.Path == manualBackupFolder && entry.Type == "directory"
			}
		}
		writeJSON(w, http.StatusOK, listing)
	case http.MethodDelete:
		var input struct {
			SiteID            string `json:"siteId"`
			Path              string `json:"path"`
			TrashLocalBackups bool   `json:"trashLocalBackups"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		site := a.hostingFileSite(r, input.SiteID)
		if site == nil {
			writeError(w, http.StatusNotFound, "Website not found.")
			return
		}
		if input.TrashLocalBackups {
			if input.Path != manualBackupFolder || !a.canTrashManualBackups(r, *site) {
				writeError(w, http.StatusForbidden, "Only the panel owner can clear a website's manual backup folder.")
				return
			}
			result, err := a.system.trashLocalManualBackups(r.Context(), *site)
			if result.Moved > 0 {
				a.store.AddActivity("Local website backups moved to Trash", fmt.Sprintf("%s — %d moved, %d skipped", site.Domain, result.Moved, result.Skipped), "warning")
			}
			if err != nil {
				writeError(w, http.StatusConflict, fmt.Sprintf("Stopped after moving %d backups to Trash. %s", result.Moved, err))
				return
			}
			writeJSON(w, http.StatusOK, result)
			return
		}
		entry, err := a.trashFileManagerPath(r, *site, input.Path)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		a.store.AddActivity("File moved to trash", site.Domain+": "+entry.OriginalPath, "warning")
		writeJSON(w, http.StatusOK, entry)
	default:
		w.Header().Set("Allow", "GET, DELETE")
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed.")
	}
}

func (a *App) searchFiles(w http.ResponseWriter, r *http.Request) {
	site, err := a.requestSite(r)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	q := r.URL.Query()
	var result FileSearchResult
	if usesHostingHome(r) {
		w.Header().Set("Cache-Control", "no-store")
		home, err := checkedHostingHome(*site)
		if err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		root, err := cleanHostingHomeRequestPath(q.Get("root"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		result, err = searchFileDirectories(*site, root, q.Get("query"), q.Get("hidden") == "1", func(relative string) (FileListing, error) {
			return listHostingHome(*site, home, relative)
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	} else {
		result, err = a.system.SearchManagedFiles(*site, q.Get("root"), q.Get("query"), q.Get("hidden") == "1")
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *App) fileContent(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		site, err := a.requestSite(r)
		if err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		encoding, err := normalizeEditorEncoding(r.URL.Query().Get("encoding"))
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
		if usesHostingHome(r) {
			w.Header().Set("Cache-Control", "no-store")
		}
		file, err := openFileManagerEntry(r, *site, r.URL.Query().Get("path"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "File is unavailable.")
			return
		}
		defer file.Close()
		content, info, err := readFileManagerText(file, encoding)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"path": r.URL.Query().Get("path"), "content": content, "encoding": encoding, "mode": fmt.Sprintf("%04o", info.Mode().Perm())})
	case http.MethodPut:
		var input struct {
			SiteID   string `json:"siteId"`
			Path     string `json:"path"`
			Content  string `json:"content"`
			Encoding string `json:"encoding"`
		}
		if err := decodeJSONLimit(r, &input, maxEditableFileSize+64*1024); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		site := a.hostingFileSite(r, input.SiteID)
		if site == nil {
			writeError(w, http.StatusNotFound, "Website not found.")
			return
		}
		var err error
		if usesHostingHome(r) {
			err = saveHostingHomeText(*site, input.Path, input.Content, input.Encoding)
		} else {
			err = a.system.WriteManagedText(*site, input.Path, input.Content, input.Encoding)
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		a.store.AddActivity("File saved", site.Domain+": "+input.Path, "success")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed.")
	}
}

func (a *App) uploadFiles(w http.ResponseWriter, r *http.Request) {
	if contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); contentType == "application/octet-stream" {
		a.uploadFileStream(w, r)
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "Upload is too large or malformed.")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	site := a.hostingFileSite(r, r.FormValue("siteId"))
	if site == nil {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	files := r.MultipartForm.File["files"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "Choose at least one file to upload.")
		return
	}
	if usesHostingHome(r) {
		if len(files) != 1 {
			writeError(w, http.StatusBadRequest, "Upload each website home file in a separate request.")
			return
		}
		file, err := files[0].Open()
		if err != nil {
			writeError(w, http.StatusBadRequest, "Could not read uploaded file.")
			return
		}
		defer file.Close()
		a.finishFileUpload(w, r, *site, r.FormValue("path"), files[0].Filename, file)
		return
	}
	cleanNames := make([]string, len(files))
	seenNames := make(map[string]bool, len(files))
	for index, header := range files {
		name := filepath.Base(header.Filename)
		if err := validateFileName(name); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if seenNames[name] {
			writeError(w, http.StatusBadRequest, "An upload request cannot contain duplicate file names.")
			return
		}
		seenNames[name] = true
		cleanNames[index] = name
		if len(files) > 1 || r.FormValue("noReplace") == "1" {
			relative := filepath.ToSlash(filepath.Join(r.FormValue("path"), name))
			exists, err := a.system.ManagedPathExists(*site, relative)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			if exists {
				writeError(w, http.StatusConflict, "Multi-file uploads do not overwrite existing files. Rename or remove "+name+" first.")
				return
			}
		}
	}
	stored := make([]FileEntry, 0, len(files))
	for index, header := range files {
		file, err := header.Open()
		if err != nil {
			if rollbackErr := rollbackUploadedFiles(a.system, *site, stored); rollbackErr != nil {
				writeError(w, http.StatusInternalServerError, fmt.Sprintf("Upload failed (%v), and uploaded-file rollback failed (%v).", err, rollbackErr))
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var entry FileEntry
		var saveErr error
		if len(files) > 1 || r.FormValue("noReplace") == "1" {
			entry, saveErr = a.system.SaveNewUpload(*site, r.FormValue("path"), cleanNames[index], file)
		} else {
			entry, saveErr = a.system.SaveUpload(*site, r.FormValue("path"), cleanNames[index], file)
		}
		_ = file.Close()
		if saveErr != nil {
			if rollbackErr := rollbackUploadedFiles(a.system, *site, stored); rollbackErr != nil {
				writeError(w, http.StatusInternalServerError, fmt.Sprintf("Upload failed (%v), and uploaded-file rollback failed (%v).", saveErr, rollbackErr))
				return
			}
			writeError(w, http.StatusBadRequest, saveErr.Error())
			return
		}
		stored = append(stored, entry)
	}
	a.store.AddActivity("Files uploaded", fmt.Sprintf("%s: %d file(s)", site.Domain, len(stored)), "success")
	writeJSON(w, http.StatusCreated, map[string]any{"files": stored})
}

func (a *App) uploadFileStream(w http.ResponseWriter, r *http.Request) {
	site := a.hostingFileSite(r, r.Header.Get("X-LiteCP-Site"))
	if site == nil {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	directory, pathErr := url.PathUnescape(r.Header.Get("X-LiteCP-Directory"))
	name, nameErr := url.PathUnescape(r.Header.Get("X-LiteCP-Filename"))
	if pathErr != nil || nameErr != nil || validateFileName(name) != nil {
		writeError(w, http.StatusBadRequest, "Invalid upload destination or filename.")
		return
	}
	a.finishFileUpload(w, r, *site, directory, name, r.Body)
}

func (a *App) finishFileUpload(w http.ResponseWriter, r *http.Request, site Site, directory, name string, body io.Reader) {
	source := archiveContextReader{ctx: r.Context(), source: body}
	var entry FileEntry
	var err error
	if usesHostingHome(r) {
		entry, err = saveHostingHomeUpload(site, directory, name, source)
	} else {
		entry, err = a.system.SaveNewUpload(site, directory, name, source)
	}
	if errors.Is(err, os.ErrExist) {
		writeError(w, http.StatusConflict, "A file with this name already exists. Rename or remove it before uploading.")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.store.AddActivity("Files uploaded", site.Domain+": 1 file", "success")
	writeJSON(w, http.StatusCreated, map[string]any{"files": []FileEntry{entry}})
}

func (a *App) createDirectory(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SiteID string `json:"siteId"`
		Path   string `json:"path"`
		Name   string `json:"name"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	site := a.hostingFileSite(r, input.SiteID)
	if site == nil {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	var err error
	if usesHostingHome(r) {
		err = makeHostingHomeDirectory(*site, input.Path, input.Name)
	} else {
		err = a.system.CreateManagedDirectory(*site, input.Path, input.Name)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.store.AddActivity("Folder created", site.Domain+": "+input.Name, "success")
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (a *App) renameFile(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SiteID      string `json:"siteId"`
		Path        string `json:"path"`
		Destination string `json:"destination"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	site := a.hostingFileSite(r, input.SiteID)
	if site == nil {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	var err error
	if usesHostingHome(r) {
		home, homeErr := checkedHostingHome(*site)
		if homeErr != nil {
			writeError(w, http.StatusBadRequest, homeErr.Error())
			return
		}
		err = renameHostingHomePath(home, input.Path, input.Destination, site.RuntimeUID)
	} else {
		err = a.system.RenameManagedPath(*site, input.Path, input.Destination)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.store.AddActivity("File renamed", site.Domain+": "+input.Path+" → "+input.Destination, "success")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) changeFilePermissions(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SiteID string `json:"siteId"`
		Path   string `json:"path"`
		Mode   string `json:"mode"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	site := a.hostingFileSite(r, input.SiteID)
	if site == nil {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	var err error
	if usesHostingHome(r) {
		home, homeErr := checkedHostingHome(*site)
		if homeErr != nil {
			writeError(w, http.StatusBadRequest, homeErr.Error())
			return
		}
		err = chmodHostingHomePath(home, input.Path, site.RuntimeUID, input.Mode)
	} else {
		err = a.system.ChmodManagedPath(*site, input.Path, input.Mode)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) archiveFiles(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SiteID      string   `json:"siteId"`
		Paths       []string `json:"paths"`
		Destination string   `json:"destination"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	site := a.hostingFileSite(r, input.SiteID)
	if site == nil {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	home := ""
	if usesHostingHome(r) {
		var err error
		home, err = checkedHostingHome(*site)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	ctx, cancel, finish := fileOperationResponse(w, r)
	defer cancel()
	var entry FileEntry
	var err error
	if home != "" {
		entry, err = archiveHostingHomePaths(ctx, *site, home, input.Paths, input.Destination)
	} else {
		entry, err = a.system.ArchiveManagedPaths(ctx, *site, input.Paths, input.Destination)
	}
	if err != nil {
		finish(0, nil, err)
		return
	}
	a.store.AddActivity("Archive created", site.Domain+": "+entry.Path, "success")
	finish(http.StatusCreated, entry, nil)
}

func (a *App) extractArchive(w http.ResponseWriter, r *http.Request) {
	var input struct {
		OverwriteConfirmed bool   `json:"overwriteConfirmed"`
		SiteID             string `json:"siteId"`
		Path               string `json:"path"`
		Destination        string `json:"destination"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	site := a.hostingFileSite(r, input.SiteID)
	if site == nil {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	home := ""
	if usesHostingHome(r) {
		_, sourceErr := publicHostingFilePath(input.Path, false)
		_, destinationErr := publicHostingFilePath(input.Destination, true)
		if sourceErr != nil || destinationErr != nil {
			var err error
			home, err = checkedHostingHome(*site)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		} else if !publicHostingFilePaths(w, r, *site, &input.Destination, &input.Path) {
			return
		}
	}
	ctx, cancel, finish := fileOperationResponse(w, r)
	defer cancel()
	var err error
	if home != "" {
		err = extractHostingHomeArchive(ctx, *site, home, input.Path, input.Destination)
	} else {
		err = a.system.ExtractManagedArchive(ctx, *site, input.Path, input.Destination, input.OverwriteConfirmed)
	}
	if err != nil {
		finish(0, nil, err)
		return
	}
	a.store.AddActivity("Archive extracted", site.Domain+": "+input.Path, "success")
	finish(http.StatusOK, map[string]bool{"ok": true}, nil)
}

func (a *App) downloadFile(w http.ResponseWriter, r *http.Request) {
	site, err := a.requestSite(r)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	relative := r.URL.Query().Get("path")
	if usesHostingHome(r) {
		w.Header().Set("Cache-Control", "no-store")
	}
	file, err := openFileManagerEntry(r, *site, relative)
	if err != nil {
		writeError(w, http.StatusNotFound, "File not found.")
		return
	}
	defer file.Close()
	serveFileDownload(w, r, file, filepath.Base(relative), r.URL.Query().Get("preview") == "1")
}

func serveFileDownload(w http.ResponseWriter, r *http.Request, file *os.File, name string, preview bool) {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeError(w, http.StatusBadRequest, "Only regular files can be downloaded.")
		return
	}
	dispositionType := "attachment"
	contentType := "application/octet-stream"
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if preview {
		dispositionType = "inline"
		contentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
		// Browsers download PHP/source MIME types instead of displaying them.
		// Only passive media keeps its native type; source documents stay text.
		passive := strings.HasPrefix(contentType, "image/") || strings.HasPrefix(contentType, "audio/") || strings.HasPrefix(contentType, "video/") || contentType == "application/pdf"
		if !passive {
			contentType = "text/plain; charset=utf-8"
		}
		// Active document formats are rendered as text and every preview is
		// sandboxed, preventing website files from inheriting panel privileges.
		if strings.HasPrefix(contentType, "text/html") || strings.Contains(contentType, "svg") || strings.Contains(contentType, "xml") {
			contentType = "text/plain; charset=utf-8"
		}
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	disposition := mime.FormatMediaType(dispositionType, map[string]string{"filename": name})
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Content-Type", contentType)
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func (a *App) createManagedDatabase(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SiteID   string `json:"siteId"`
		Name     string `json:"name"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hosting := hostingAccountFromRequest(r)
	if hosting != nil && input.SiteID != hosting.SiteID {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	var domain string
	var site *Site
	if input.SiteID != "" {
		site = a.hostingSiteForRequest(r, input.SiteID)
		if site == nil {
			writeError(w, http.StatusNotFound, "Website not found.")
			return
		}
		domain = site.Domain
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Username = strings.TrimSpace(input.Username)
	if input.Password == "" {
		var err error
		input.Password, err = randomToken(24)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Could not generate a database password.")
			return
		}
	}
	if err := validateDatabaseObjects(input.Name, input.Username); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateDatabasePassword(input.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, err := randomToken(8)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not allocate a database identifier.")
		return
	}
	database := ManagedDatabase{ID: id, SiteID: input.SiteID, Domain: domain, Name: input.Name, Username: input.Username, CreatedAt: time.Now().UTC()}
	if hosting != nil {
		if err := verifyHostingDatabaseRecord(*site, database, a.store.Sites(), a.store.PublicState().Databases); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		database.LegacyAuth = legacyPHPDatabaseAuth(site.PHPVersion)
	}
	if err := a.system.createManagedDatabaseWithAuth(r.Context(), input.Name, input.Username, input.Password, database.LegacyAuth); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := a.store.AddDatabase(database); err != nil {
		if rollbackErr := a.system.DropManagedDatabase(context.Background(), database); rollbackErr != nil {
			writeError(w, http.StatusInternalServerError, "Panel state could not be saved, and database rollback failed: "+rollbackErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "Database was rolled back because panel state could not be saved.")
		return
	}
	a.store.AddActivity("Database created", input.Name+" with local-only access", "success")
	writeJSON(w, http.StatusCreated, map[string]any{"database": database, "password": input.Password, "host": "localhost"})
}

func (a *App) assignManagedDatabaseWebsite(w http.ResponseWriter, r *http.Request) {
	// Website assignment changes who can manage the database. Require a full panel session.
	if validExternalAPIGrant(r) || hostingAccountFromRequest(r) != nil || a.requestOperator(r) != nil {
		writeError(w, http.StatusForbidden, "Only the panel owner can change database assignments.")
		return
	}
	var input struct {
		ID     string  `json:"id"`
		SiteID *string `json:"siteId"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(input.ID) == "" || input.SiteID == nil {
		writeError(w, http.StatusBadRequest, "Choose a database and a website or Standalone.")
		return
	}
	database := a.store.DatabaseByID(strings.TrimSpace(input.ID))
	if database == nil {
		writeError(w, http.StatusNotFound, "Database not found.")
		return
	}
	siteID := strings.TrimSpace(*input.SiteID)
	if siteID != "" && siteID != database.SiteID {
		site := a.store.SiteByID(siteID)
		if site == nil {
			writeError(w, http.StatusNotFound, "Website not found.")
			return
		}
		if a.isDelegatedHostingHostname(site.Domain) {
			if systemDatabaseName(database.Name) || validateDatabaseObjects(database.Name, database.Username) != nil {
				writeError(w, http.StatusConflict, "Database is not an isolated managed schema for this website.")
				return
			}
			if err := a.system.verifyHostingDatabaseGrants(r.Context(), *database, false); err != nil {
				writeError(w, http.StatusConflict, err.Error())
				return
			}
		}
	}
	updated, err := a.store.AssignDatabaseWebsite(database.ID, siteID)
	switch {
	case errors.Is(err, errMissingManagedDatabase), errors.Is(err, errMissingDatabaseWebsite):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, errDatabaseAssignmentConflict):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, "Could not save the database website assignment.")
	default:
		writeJSON(w, http.StatusOK, map[string]ManagedDatabase{"database": updated})
	}
}

func (a *App) deleteManagedDatabase(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/databases/")
	database := a.hostingDatabaseByID(r, id)
	if database == nil {
		writeError(w, http.StatusNotFound, "Database not found.")
		return
	}
	if hostingAccountFromRequest(r) != nil {
		if err := a.verifyHostingDatabaseMutation(r.Context(), *database); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
	}
	dropErr := a.system.DropManagedDatabase(r.Context(), *database)
	var cleanupErr *databaseUserCleanupError
	if dropErr != nil && !errors.As(dropErr, &cleanupErr) {
		writeError(w, http.StatusBadGateway, dropErr.Error())
		return
	}
	if err := a.store.RemoveDatabase(id); err != nil {
		writeError(w, http.StatusInternalServerError, "MySQL deleted the database, but LiteCP could not update its records. Retry removal to reconcile the panel state.")
		return
	}
	if cleanupErr != nil {
		a.store.AddActivity("Database user cleanup failed", database.Username+": "+cleanupErr.Error(), "warning")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "warning": "The database was deleted. Its MySQL user still needs administrator cleanup."})
		return
	}
	a.store.AddActivity("Database deleted", database.Name+" and its local user were removed", "warning")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) resetManagedDatabasePassword(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID       string `json:"id"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	database := a.hostingDatabaseByID(r, input.ID)
	if database == nil {
		writeError(w, http.StatusNotFound, "Database not found.")
		return
	}
	if hostingAccountFromRequest(r) != nil {
		if err := a.verifyHostingDatabaseMutation(r.Context(), *database); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
	}
	if input.Password == "" {
		var err error
		input.Password, err = randomToken(24)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Could not generate a database password.")
			return
		}
	}
	if err := validateDatabasePassword(input.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	desiredLegacy := database.LegacyAuth
	if site := a.store.SiteByID(database.SiteID); site != nil {
		desiredLegacy = legacyPHPDatabaseAuth(site.PHPVersion)
	}
	updatedDatabase := *database
	updatedDatabase.LegacyAuth = desiredLegacy
	if desiredLegacy != database.LegacyAuth {
		if err := a.store.UpdateDatabase(database.ID, func(value *ManagedDatabase) { value.LegacyAuth = desiredLegacy }); err != nil {
			writeError(w, http.StatusInternalServerError, "Could not save database authentication state.")
			return
		}
	}
	if err := a.system.ResetDatabasePassword(r.Context(), updatedDatabase, input.Password); err != nil {
		if desiredLegacy != database.LegacyAuth {
			_ = a.store.UpdateDatabase(database.ID, func(value *ManagedDatabase) { value.LegacyAuth = database.LegacyAuth })
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	a.store.AddActivity("Database password reset", database.Username+" credentials changed", "success")
	writeJSON(w, http.StatusOK, map[string]string{"password": input.Password})
}

func (a *App) createBackupDestination(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		writeError(w, 405, "Use POST or PUT")
		return
	}
	var input struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Protocol      string `json:"protocol"`
		Host          string `json:"host"`
		Port          int    `json:"port"`
		Username      string `json:"username"`
		Password      string `json:"password"`
		RemotePath    string `json:"remotePath"`
		Bucket        string `json:"bucket"`
		HostKeySHA256 string `json:"hostKeySha256"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	input.Protocol = strings.ToLower(strings.TrimSpace(input.Protocol))
	if input.Protocol == backblazeProtocol {
		input.Host = normalizeBackblazeHost(input.Host)
		input.RemotePath = "/" + strings.Trim(strings.TrimSpace(input.RemotePath), "/")
		if input.Port == 0 {
			input.Port = 443
		}
		input.HostKeySHA256 = ""
	}
	var existing *BackupDestination
	if r.Method == http.MethodPut {
		existing = a.store.BackupDestinationByID(input.ID)
		if existing == nil {
			writeError(w, 404, "Destination not found")
			return
		}
	}
	ciphertext := ""
	if input.Password != "" {
		if len(input.Password) > 256 || strings.ContainsAny(input.Password, "\x00\r\n") {
			writeError(w, 400, "Backup password must contain 1 to 256 characters")
			return
		}
		var err error
		ciphertext, err = a.system.EncryptSecret(input.Password)
		if err != nil {
			writeError(w, 500, "Could not protect the credential")
			return
		}
	} else if existing != nil {
		if existing.Host != strings.TrimSpace(input.Host) || existing.Port != input.Port || existing.Username != strings.TrimSpace(input.Username) || existing.Protocol != strings.ToLower(strings.TrimSpace(input.Protocol)) {
			writeError(w, 400, "Enter the password again when changing server, protocol, port or username")
			return
		}
		ciphertext = existing.PasswordCipher
	} else {
		writeError(w, 400, "Enter a password")
		return
	}
	id, err := randomToken(8)
	if err != nil {
		writeError(w, 500, "Cannot allocate destination")
		return
	}
	createdAt := time.Now().UTC()
	if existing != nil {
		id = existing.ID
		createdAt = existing.CreatedAt
	}
	destination := BackupDestination{
		ID: id, Name: strings.TrimSpace(input.Name), Protocol: strings.ToLower(strings.TrimSpace(input.Protocol)),
		Host: strings.TrimSpace(input.Host), Port: input.Port, Username: strings.TrimSpace(input.Username),
		RemotePath: strings.TrimSpace(input.RemotePath), HostKeySHA256: strings.TrimSpace(input.HostKeySHA256),
		PasswordCipher: ciphertext, HasPassword: true, CreatedAt: createdAt,
	}
	if destination.Protocol == backblazeProtocol {
		destination.Bucket = strings.TrimSpace(input.Bucket)
	}
	if err := validateBackupDestination(destination, true); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var saveErr error
	if existing != nil {
		saveErr = a.store.UpdateBackupDestination(destination)
	} else {
		saveErr = a.store.AddBackupDestination(destination)
	}
	if err := saveErr; err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	destination.PasswordCipher = ""
	activity := "Backup destination added"
	if existing != nil {
		activity = "Backup destination updated"
	}
	a.store.AddActivity(activity, destination.Name+" over "+strings.ToUpper(destination.Protocol), "success")
	writeJSON(w, http.StatusCreated, destination)
}

func (a *App) deleteBackupDestination(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/backup-destinations/")
	destination := a.store.BackupDestinationByID(id)
	if destination == nil {
		writeError(w, http.StatusNotFound, "Backup destination not found.")
		return
	}
	if err := a.store.RemoveBackupDestination(id); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save backup destination removal.")
		return
	}
	a.store.AddActivity("Backup destination removed", destination.Name, "warning")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) createFirewallRule(w http.ResponseWriter, r *http.Request) {
	a.firewallMu.Lock()
	defer a.firewallMu.Unlock()
	var input FirewallRule
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, _ := randomToken(8)
	rule := normalizeFirewallRule(input)
	rule.ProfileKey = ""
	rule.ID, rule.CreatedAt = id, time.Now().UTC()
	if err := validateFirewallRule(rule); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rule = canonicalFirewallRule(rule)
	if a.store.HasFirewallRule(rule) {
		writeError(w, http.StatusConflict, "At least one address already has this firewall rule in LiteCP.")
		return
	}
	if err := a.system.ApplyFirewallRule(r.Context(), rule, false); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := a.store.AddFirewallRule(rule); err != nil {
		rollbackErr := a.system.ApplyFirewallRule(context.Background(), rule, true)
		if rollbackErr != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("Panel state could not be saved, and the new firewall rule could not be removed (%v). Check the host firewall immediately.", rollbackErr))
			return
		}
		writeError(w, http.StatusInternalServerError, "Firewall rule was rolled back because panel state could not be saved.")
		return
	}
	a.store.AddActivity("Firewall rule added", fmt.Sprintf("%s %s %d/%s", rule.Direction, rule.Action, rule.Port, rule.Protocol), "success")
	writeJSON(w, http.StatusCreated, rule)
}

func (a *App) deleteFirewallRule(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/firewall/")
	rule := a.store.FirewallRuleByID(id)
	if rule == nil {
		writeError(w, http.StatusNotFound, "Firewall rule not found.")
		return
	}
	if err := a.system.ApplyFirewallRule(r.Context(), *rule, true); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := a.store.RemoveFirewallRule(id); err != nil {
		rollbackErr := a.system.ApplyFirewallRule(context.Background(), *rule, false)
		if rollbackErr != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("Panel state could not be saved, and the removed firewall rule could not be restored (%v). Check the host firewall immediately.", rollbackErr))
			return
		}
		writeError(w, http.StatusInternalServerError, "Firewall removal was rolled back because panel state could not be saved.")
		return
	}
	a.store.AddActivity("Firewall rule removed", fmt.Sprintf("%d/%s", rule.Port, rule.Protocol), "warning")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func writeMailSyncError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errMailboxNeedsCopy):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, errCatchAllLoop), errors.Is(err, errMailboxCopyLoop), errors.Is(err, errMailboxCopySource):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

func (a *App) createMailDomain(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Domain string `json:"domain"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	domain := strings.ToLower(strings.TrimSpace(input.Domain))
	if err := validateMailDomain(domain); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if a.store.HasMailDomain(domain) {
		writeError(w, http.StatusConflict, "That mail domain already exists.")
		return
	}
	id, _ := randomToken(8)
	item := MailDomain{ID: id, Domain: domain, DKIMSelector: "default", CreatedAt: time.Now().UTC()}
	domains, mailboxes, aliases := a.store.MailConfig()
	domains = append(domains, item)
	if err := a.system.SyncMailConfig(r.Context(), domains, mailboxes, aliases); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := a.store.AddMailDomain(item); err != nil {
		if rollbackErr := a.system.SyncMailConfig(context.Background(), domains[:len(domains)-1], mailboxes, aliases); rollbackErr != nil {
			writeError(w, http.StatusInternalServerError, "Panel state could not be saved, and mail rollback failed: "+rollbackErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "Mail configuration was rolled back because panel state could not be saved.")
		return
	}
	a.store.AddActivity("Mail domain added", domain+" is ready for mailboxes", "success")
	writeJSON(w, http.StatusCreated, item)
}

func (a *App) deleteMailDomain(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/mail/domains/")
	item := a.store.MailDomainByID(id)
	if item == nil {
		writeError(w, http.StatusNotFound, "Mail domain not found.")
		return
	}
	domains, mailboxes, aliases := a.store.MailConfig()
	domains = filterMailDomains(domains, func(value MailDomain) bool { return value.ID != id })
	mailboxes = filterMailboxes(mailboxes, func(value Mailbox) bool { return value.Domain != item.Domain })
	aliases = filterMailAliases(aliases, func(value MailAlias) bool { return !strings.HasSuffix(value.Source, "@"+item.Domain) })
	if err := a.system.SyncMailConfig(r.Context(), domains, mailboxes, aliases); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := a.store.RemoveMailDomain(id); err != nil {
		originalDomains, originalMailboxes, originalAliases := a.store.MailConfig()
		if rollbackErr := a.system.SyncMailConfig(context.Background(), originalDomains, originalMailboxes, originalAliases); rollbackErr != nil {
			writeError(w, http.StatusInternalServerError, "Panel state could not be saved, and mail rollback failed: "+rollbackErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "Mail removal was rolled back because panel state could not be saved.")
		return
	}
	a.store.AddActivity("Mail domain removed", item.Domain+" routing disabled; Maildir data kept", "warning")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) createMailbox(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Domain    string `json:"domain"`
		LocalPart string `json:"localPart"`
		Password  string `json:"password"`
		QuotaMB   int    `json:"quotaMb"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	domain := strings.ToLower(strings.TrimSpace(input.Domain))
	address := strings.ToLower(strings.TrimSpace(input.LocalPart)) + "@" + domain
	newDomain := !a.store.HasMailDomain(domain)
	if newDomain && a.store.SiteByDomain(domain) == nil {
		writeError(w, http.StatusBadRequest, "Add the mail domain before creating mailboxes.")
		return
	}
	if err := validateMailboxAddress(address, domain); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if input.QuotaMB < 100 || input.QuotaMB > 102400 {
		writeError(w, http.StatusBadRequest, "Mailbox quota must be between 100 MB and 102400 MB.")
		return
	}
	domains, mailboxes, aliases := a.store.MailConfig()
	for _, mailbox := range mailboxes {
		if mailbox.Address == address {
			writeError(w, http.StatusConflict, "That mailbox already exists.")
			return
		}
	}
	for _, alias := range aliases {
		if alias.Source == address {
			writeError(w, http.StatusConflict, "That address is already used by a forwarding alias.")
			return
		}
	}
	hash, err := a.system.HashMailboxPassword(r.Context(), input.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, _ := randomToken(8)
	mailbox := Mailbox{ID: id, Domain: domain, Address: address, QuotaMB: input.QuotaMB, PasswordHash: hash, CreatedAt: time.Now().UTC()}
	prospective := append(append([]Mailbox{}, mailboxes...), mailbox)
	prospectiveDomains := append([]MailDomain{}, domains...)
	var addedDomain *MailDomain
	if newDomain {
		domainID, err := randomToken(8)
		if err != nil {
			writeError(w, 500, "Could not allocate mail domain")
			return
		}
		value := MailDomain{ID: domainID, Domain: domain, DKIMSelector: "default", CreatedAt: time.Now().UTC()}
		addedDomain = &value
		prospectiveDomains = append(prospectiveDomains, value)
	}
	if err := a.system.SyncMailConfig(r.Context(), prospectiveDomains, prospective, aliases); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := a.store.AddMailboxWithDomain(mailbox, addedDomain); err != nil {
		if rollbackErr := a.system.SyncMailConfig(context.Background(), domains, mailboxes, aliases); rollbackErr != nil {
			writeError(w, http.StatusInternalServerError, "Panel state could not be saved, and mailbox rollback failed: "+rollbackErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "Mailbox creation was rolled back because panel state could not be saved.")
		return
	}
	mailbox.PasswordHash = ""
	a.store.AddActivity("Mailbox created", address, "success")
	writeJSON(w, http.StatusCreated, mailbox)
}

func (a *App) deleteMailbox(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/mail/mailboxes/")
	mailbox := a.store.MailboxByID(id)
	if mailbox == nil {
		writeError(w, http.StatusNotFound, "Mailbox not found.")
		return
	}
	domains, mailboxes, aliases := a.store.MailConfig()
	for _, alias := range aliases {
		if alias.KeepCopy && strings.EqualFold(alias.Source, mailbox.Address) {
			writeError(w, http.StatusConflict, "Remove the inbox copy rule in Email Forward before deleting this mailbox.")
			return
		}
	}
	mailboxes = filterMailboxes(mailboxes, func(value Mailbox) bool { return value.ID != id })
	if err := a.system.SyncMailConfig(r.Context(), domains, mailboxes, aliases); err != nil {
		writeMailSyncError(w, err)
		return
	}
	if err := a.store.RemoveMailbox(id); err != nil {
		originalDomains, originalMailboxes, originalAliases := a.store.MailConfig()
		if rollbackErr := a.system.SyncMailConfig(context.Background(), originalDomains, originalMailboxes, originalAliases); rollbackErr != nil {
			writeError(w, http.StatusInternalServerError, "Panel state could not be saved, and mailbox rollback failed: "+rollbackErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "Mailbox removal was rolled back because panel state could not be saved.")
		return
	}
	a.store.AddActivity("Mailbox removed", mailbox.Address+" login disabled; Maildir data kept", "warning")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) resetMailboxPassword(w http.ResponseWriter, r *http.Request) {
	var input struct{ ID, Password string }
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	mailbox := a.store.MailboxByID(input.ID)
	if mailbox == nil {
		writeError(w, http.StatusNotFound, "Mailbox not found.")
		return
	}
	hash, err := a.system.HashMailboxPassword(r.Context(), input.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	domains, mailboxes, aliases := a.store.MailConfig()
	for i := range mailboxes {
		if mailboxes[i].ID == input.ID {
			mailboxes[i].PasswordHash = hash
		}
	}
	if err := a.system.SyncMailConfig(r.Context(), domains, mailboxes, aliases); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := a.store.UpdateMailbox(input.ID, func(value *Mailbox) { value.PasswordHash = hash }); err != nil {
		originalDomains, originalMailboxes, originalAliases := a.store.MailConfig()
		if rollbackErr := a.system.SyncMailConfig(context.Background(), originalDomains, originalMailboxes, originalAliases); rollbackErr != nil {
			writeError(w, http.StatusInternalServerError, "Panel state could not be saved, and password rollback failed: "+rollbackErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "Password change was rolled back because panel state could not be saved.")
		return
	}
	a.store.AddActivity("Mailbox password reset", mailbox.Address, "success")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) readMailForward(w http.ResponseWriter, r *http.Request, alias *MailAlias) bool {
	var input struct {
		Source, Destination string
		KeepCopy            bool `json:"keepCopy"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	input.Source = strings.ToLower(strings.TrimSpace(input.Source))
	input.Destination = strings.TrimSpace(input.Destination)
	if err := validateAliasAddress(input.Source, input.Destination); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	parts := strings.Split(input.Source, "@")
	if !a.store.HasMailDomain(parts[1]) {
		writeError(w, http.StatusBadRequest, "The alias source domain is not hosted by LiteCP.")
		return false
	}
	alias.Source, alias.Destination, alias.KeepCopy = input.Source, input.Destination, input.KeepCopy
	return true
}

func (a *App) createMailAlias(w http.ResponseWriter, r *http.Request) {
	var alias MailAlias
	if !a.readMailForward(w, r, &alias) {
		return
	}
	domains, mailboxes, aliases := a.store.MailConfig()
	for _, item := range aliases {
		if item.Source == alias.Source {
			writeError(w, http.StatusConflict, "That alias source already exists.")
			return
		}
	}
	id, err := randomToken(8)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not allocate a mail forward ID.")
		return
	}
	alias.ID, alias.CreatedAt = id, time.Now().UTC()
	if err := a.system.SyncMailConfig(r.Context(), domains, mailboxes, append(aliases, alias)); err != nil {
		writeMailSyncError(w, err)
		return
	}
	if err := a.store.AddMailAlias(alias); err != nil {
		if rollbackErr := a.system.SyncMailConfig(context.Background(), domains, mailboxes, aliases); rollbackErr != nil {
			writeError(w, http.StatusInternalServerError, "Panel state could not be saved, and alias rollback failed: "+rollbackErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "Alias creation was rolled back because panel state could not be saved.")
		return
	}
	a.store.AddActivity("Mail alias created", mailForwardDetail(alias), "success")
	writeJSON(w, http.StatusCreated, alias)
}

func (a *App) updateMailAlias(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/mail/aliases/")
	original := a.store.MailAliasByID(id)
	if original == nil {
		writeError(w, 404, "Mail forward not found.")
		return
	}
	updated := *original
	if !a.readMailForward(w, r, &updated) {
		return
	}
	domains, mailboxes, aliases := a.store.MailConfig()
	for _, item := range aliases {
		if item.ID != id && item.Source == updated.Source {
			writeError(w, 409, "That source already has a forward.")
			return
		}
	}
	next := append([]MailAlias(nil), aliases...)
	for i := range next {
		if next[i].ID == id {
			next[i] = updated
		}
	}
	if err := a.system.SyncMailConfig(r.Context(), domains, mailboxes, next); err != nil {
		writeMailSyncError(w, err)
		return
	}
	if err := a.store.UpdateMailAlias(updated); err != nil {
		if rollbackErr := a.system.SyncMailConfig(context.Background(), domains, mailboxes, aliases); rollbackErr != nil {
			writeError(w, 500, "Forward could not be saved and mail configuration rollback failed: "+rollbackErr.Error())
			return
		}
		writeError(w, 500, "Forward could not be saved; previous configuration restored.")
		return
	}
	a.store.AddActivity("Mail forward updated", mailForwardDetail(updated), "success")
	writeJSON(w, 200, updated)
}

func mailForwardDetail(alias MailAlias) string {
	detail := alias.Source + " → " + alias.Destination
	if alias.KeepCopy {
		detail += " (keep a copy in the inbox)"
	}
	return detail
}

func (a *App) deleteMailAlias(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/mail/aliases/")
	alias := a.store.MailAliasByID(id)
	if alias == nil {
		writeError(w, http.StatusNotFound, "Mail alias not found.")
		return
	}
	domains, mailboxes, aliases := a.store.MailConfig()
	aliases = filterMailAliases(aliases, func(value MailAlias) bool { return value.ID != id })
	if err := a.system.SyncMailConfig(r.Context(), domains, mailboxes, aliases); err != nil {
		writeMailSyncError(w, err)
		return
	}
	if err := a.store.RemoveMailAlias(id); err != nil {
		originalDomains, originalMailboxes, originalAliases := a.store.MailConfig()
		if rollbackErr := a.system.SyncMailConfig(context.Background(), originalDomains, originalMailboxes, originalAliases); rollbackErr != nil {
			writeError(w, http.StatusInternalServerError, "Panel state could not be saved, and alias rollback failed: "+rollbackErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "Alias removal was rolled back because panel state could not be saved.")
		return
	}
	a.store.AddActivity("Mail alias removed", alias.Source, "warning")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func filterMailDomains(values []MailDomain, keep func(MailDomain) bool) []MailDomain {
	result := make([]MailDomain, 0, len(values))
	for _, value := range values {
		if keep(value) {
			result = append(result, value)
		}
	}
	return result
}

func filterMailboxes(values []Mailbox, keep func(Mailbox) bool) []Mailbox {
	result := make([]Mailbox, 0, len(values))
	for _, value := range values {
		if keep(value) {
			result = append(result, value)
		}
	}
	return result
}

func filterMailAliases(values []MailAlias, keep func(MailAlias) bool) []MailAlias {
	result := make([]MailAlias, 0, len(values))
	for _, value := range values {
		if keep(value) {
			result = append(result, value)
		}
	}
	return result
}

func decodeJSONLimit(r *http.Request, destination any, limit int64) error {
	return decodeJSONWithLimit(r, destination, limit)
}

func parsePort(value string, fallback int) int {
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 || parsed > 65535 {
		return fallback
	}
	return parsed
}
