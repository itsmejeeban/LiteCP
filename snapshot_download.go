package main

import (
	"context"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
)

func validSnapshotTransfer(d BackupDestination, name string) bool {
	_, err := snapshotPath(name)
	return err == nil && supportedSnapshotDestination(d.Protocol) &&
		!strings.ContainsAny(name+d.RemotePath, "*?[]{}\\\x00\r\n")
}

// History provides a recorded size. Files discovered by scanning another
// server's folder may have no size on record.
func snapshotTransferSpace(w http.ResponseWriter, r *http.Request) bool {
	value := r.URL.Query().Get("size")
	if value == "" {
		return true
	}
	expected, err := strconv.ParseInt(value, 10, 64)
	if err != nil || expected <= 0 {
		writeError(w, 400, "Invalid snapshot size.")
		return false
	}
	if err := os.MkdirAll(snapshotRoot, 0700); err != nil {
		writeError(w, 500, "Cannot access snapshot storage.")
		return false
	}
	free, err := migrationFreeBytes(r.Context(), snapshotRoot)
	if err != nil || free-(512<<20) < expected {
		writeError(w, 507, "Cannot confirm enough local space for the remote ZIP plus 512 MiB.")
		return false
	}
	return true
}

// Avoid staging several large temporary downloads at once. The transfer is
// independent of restore and never creates an entry in the local ZIP list.
var snapshotDownloadMu sync.Mutex

func serveRemoteSnapshot(w http.ResponseWriter, r *http.Request, root string, d BackupDestination, name string,
	scan func(context.Context, BackupDestination) ([]string, error),
	operation func(context.Context, *BackupDestination, Backup, string, string) error,
) {
	if !validSnapshotTransfer(d, name) {
		writeError(w, 400, "Choose a valid remote ZIP file.")
		return
	}
	if !snapshotDownloadMu.TryLock() {
		writeError(w, 409, "Wait for the current snapshot download to finish.")
		return
	}
	defer snapshotDownloadMu.Unlock()
	ctx := r.Context()
	names, err := scan(ctx, d)
	if err != nil {
		writeError(w, 502, "Cannot verify the remote snapshot listing.")
		return
	}
	if !containsAPIValue(names, name) {
		writeError(w, 404, "This snapshot is no longer available in the selected remote folder.")
		return
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		writeError(w, 500, "Cannot access snapshot storage.")
		return
	}
	file, err := os.CreateTemp(root, ".download-*.part")
	if err != nil {
		writeError(w, 500, "Cannot allocate temporary snapshot storage.")
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	record := snapshotRemoteRecord(d, name, 1<<40)
	if err := operation(ctx, &d, record, "download", file.Name()); err != nil {
		writeError(w, 502, "Remote download failed. Check the destination and available local space.")
		return
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		writeError(w, 502, "Remote snapshot is empty or unavailable.")
		return
	}
	if expected := r.URL.Query().Get("size"); expected != "" && expected != strconv.FormatInt(info.Size(), 10) {
		writeError(w, 409, "The remote ZIP size differs from the recorded snapshot. Scan remote storage again.")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, info.ModTime(), file)
}
