package main

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
)

func (a *App) hostingHomeFiles(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	account := hostingAccountFromRequest(r)
	if account == nil || validExternalAPIGrant(r) || account.SiteID != r.URL.Query().Get("siteId") {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	site := a.store.SiteByID(account.SiteID)
	if site == nil || !hostingRuntimeEligible(*site) || checkHostingHomeParents(*site) != nil {
		writeError(w, http.StatusNotFound, "Website home is unavailable.")
		return
	}

	home := siteHome(*site)
	path, err := cleanSecureRelative(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusNotFound, "Path not found.")
		return
	}
	path = filepath.ToSlash(path)
	if path == "." {
		path = ""
	}
	open := func(path string) (*os.File, error) {
		return openHostingHomeEntry(home, path, site.RuntimeUID)
	}
	if r.URL.Query().Get("download") == "1" {
		file, err := open(path)
		if err != nil {
			writeError(w, http.StatusNotFound, "File not found.")
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			writeError(w, http.StatusNotFound, "File not found.")
			return
		}
		name := filepath.Base(path)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, name, info.ModTime(), file)
		return
	}
	listing, err := listFileDirectory(FileListing{
		Home: home, PublicPath: sitePublicPath(*site), Path: path, SiteID: site.ID, Domain: site.Domain,
	}, open)
	if err != nil {
		writeError(w, http.StatusNotFound, "Directory not found.")
		return
	}
	writeJSON(w, http.StatusOK, listing)
}
