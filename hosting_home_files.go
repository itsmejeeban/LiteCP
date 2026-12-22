package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const hostingHomePublicPath = "public_html"

func usesHostingHome(r *http.Request) bool {
	return hostingAccountFromRequest(r) != nil && !validExternalAPIGrant(r) && r.URL.Query().Get("scope") == "home"
}

func checkedHostingHome(site Site) (string, error) {
	if !hostingRuntimeEligible(site) || checkHostingHomeParents(site) != nil {
		return "", errors.New("website home is unavailable")
	}
	return siteHome(site), nil
}

func cleanHostingHomeRequestPath(value string) (string, error) {
	if strings.ContainsAny(value, "\\\x00") || strings.HasPrefix(value, "/") {
		return "", errors.New("invalid website path")
	}
	for _, component := range strings.Split(value, "/") {
		if component == ".." {
			return "", errors.New("parent path components are unavailable")
		}
	}
	clean, err := cleanSecureRelative(value)
	if clean == "." {
		clean = ""
	}
	return filepath.ToSlash(clean), err
}

func listHostingHome(site Site, home, relative string) (FileListing, error) {
	return listFileDirectory(FileListing{
		Home: home, PublicPath: hostingHomePublicPath, HostingHome: true,
		Path: relative, SiteID: site.ID, Domain: site.Domain,
	}, func(directory string) (*os.File, error) {
		return openHostingHomeEntry(home, directory, site.RuntimeUID)
	}, func(child string) (*os.File, error) {
		return openHostingHomeMetadata(home, child, site.RuntimeUID)
	})
}

func (a *App) hostingHomeFiles(w http.ResponseWriter, r *http.Request) {
	if hostingAccountFromRequest(r) == nil || validExternalAPIGrant(r) {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	site := a.hostingFileSite(r, r.URL.Query().Get("siteId"))
	if site == nil {
		writeError(w, http.StatusNotFound, "Website not found.")
		return
	}
	a.serveHostingHomeFiles(w, r, *site, r.URL.Query().Get("download") == "1")
}

func (a *App) serveHostingHomeFiles(w http.ResponseWriter, r *http.Request, site Site, download bool) {
	w.Header().Set("Cache-Control", "no-store")
	home, err := checkedHostingHome(site)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	relative, err := cleanHostingHomeRequestPath(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if download {
		file, err := openHostingHomeEntry(home, relative, site.RuntimeUID)
		if err != nil {
			writeError(w, http.StatusNotFound, "File not found.")
			return
		}
		defer file.Close()
		// Keep the legacy home-download endpoint attachment-only.
		serveFileDownload(w, r, file, path.Base(relative), false)
		return
	}
	listing, err := listHostingHome(site, home, relative)
	if err != nil {
		writeError(w, http.StatusNotFound, "Directory not found.")
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

func openFileManagerEntry(r *http.Request, site Site, relative string) (*os.File, error) {
	if !usesHostingHome(r) {
		return secureOpenManaged(managedSiteRoot(site), relative, os.O_RDONLY, 0)
	}
	home, err := checkedHostingHome(site)
	if err != nil {
		return nil, err
	}
	relative, err = cleanHostingHomeRequestPath(relative)
	if err != nil {
		return nil, err
	}
	return openHostingHomeEntry(home, relative, site.RuntimeUID)
}

// Actions that only support public files still take home-relative paths from File Manager.
func publicHostingFilePaths(w http.ResponseWriter, r *http.Request, site Site, destinationDirectory *string, files ...*string) bool {
	if !usesHostingHome(r) {
		return true
	}
	home, err := checkedHostingHome(site)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	dir, err := openHostingHomeEntry(home, hostingHomePublicPath, site.RuntimeUID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Public website directory is unavailable.")
		return false
	}
	info, err := dir.Stat()
	_ = dir.Close()
	if err != nil || !info.IsDir() {
		writeError(w, http.StatusBadRequest, "Public website directory is unavailable.")
		return false
	}
	if destinationDirectory != nil {
		*destinationDirectory, err = publicHostingFilePath(*destinationDirectory, true)
	}
	for _, file := range files {
		if err == nil {
			*file, err = publicHostingFilePath(*file, false)
		}
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

func publicHostingFilePath(relative string, allowRoot bool) (string, error) {
	clean, err := cleanHostingHomeRequestPath(relative)
	if err != nil {
		return "", err
	}
	if clean == hostingHomePublicPath && allowRoot {
		return "", nil
	}
	if public, ok := strings.CutPrefix(clean, hostingHomePublicPath+"/"); ok {
		return public, nil
	}
	return "", errors.New("this action is available inside public_html")
}

func hostingHomeDestination(directory, name string) (string, error) {
	if err := validateFileName(name); err != nil {
		return "", err
	}
	directory, err := cleanHostingHomeRequestPath(directory)
	if err != nil {
		return "", err
	}
	return path.Join(directory, name), nil
}

func saveHostingHomeUpload(site Site, directory, name string, source io.Reader) (FileEntry, error) {
	home, err := checkedHostingHome(site)
	if err != nil {
		return FileEntry{}, err
	}
	relative, err := hostingHomeDestination(directory, name)
	if err != nil {
		return FileEntry{}, err
	}
	size, err := uploadHostingHomeFile(home, relative, site.RuntimeUID, site.RuntimeGID, source, maxUploadSize)
	if err != nil {
		return FileEntry{}, err
	}
	return FileEntry{Name: name, Path: relative, Type: "file", Size: size, Mode: "0640", Modified: time.Now().UTC()}, nil
}

func saveHostingHomeText(site Site, relative, content, encoding string) error {
	home, err := checkedHostingHome(site)
	if err != nil {
		return err
	}
	relative, err = cleanHostingHomeRequestPath(relative)
	if err != nil {
		return err
	}
	converted, err := encodeFileManagerText(content, encoding)
	if err != nil {
		return err
	}
	return writeHostingHomeFile(home, relative, site.RuntimeUID, bytes.NewReader(converted), maxEditableFileSize)
}

func makeHostingHomeDirectory(site Site, directory, name string) error {
	home, err := checkedHostingHome(site)
	if err != nil {
		return err
	}
	relative, err := hostingHomeDestination(directory, name)
	if err != nil {
		return err
	}
	return createHostingHomeDirectory(home, relative, site.RuntimeUID, site.RuntimeGID)
}
