package main

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

func validSnapshotTransfer(d BackupDestination, name string) bool {
	_, err := snapshotPath(name)
	return err == nil && supportedSnapshotDestination(d.Protocol) &&
		!strings.ContainsAny(name+d.RemotePath, "*?[]{}\\\x00\r\n")
}

// History provides a recorded size. Files discovered by scanning another
// server's folder may have no size on record.
func snapshotRestoreSpace(w http.ResponseWriter, r *http.Request) bool {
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

// Keep the transfer bounded even on a slow browser. Only this authenticated
// response can exceed the broker's ordinary byte and time limits.
const snapshotStreamLimit int64 = 1 << 40
const snapshotStreamTimeout = 24 * time.Hour

var snapshotDownloadMu sync.Mutex

type sendSnapshot func(io.Reader, int64) error

func serveRemoteSnapshot(w http.ResponseWriter, r *http.Request, d BackupDestination, name string,
	scan func(context.Context, BackupDestination) ([]string, error),
	stream func(context.Context, BackupDestination, string, sendSnapshot) error,
) {
	if !validSnapshotTransfer(d, name) || r.ContentLength != 0 {
		writeError(w, 400, "Choose a valid remote ZIP file.")
		return
	}
	// Consume the empty request frame so that the broker observes disconnects
	// even if the source stalls before it sends the first bytes.
	if r.Body != nil {
		var b [1]byte
		if n, err := r.Body.Read(b[:]); n != 0 || err != io.EOF {
			writeError(w, 400, "Downloads require an empty request.")
			return
		}
	}
	if !snapshotDownloadMu.TryLock() {
		writeError(w, 409, "Wait for the current snapshot download to finish.")
		return
	}
	defer snapshotDownloadMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), snapshotStreamTimeout)
	defer cancel()
	names, err := scan(ctx, d)
	if err != nil {
		writeError(w, 502, "Cannot verify the remote snapshot listing.")
		return
	}
	if !containsAPIValue(names, name) {
		writeError(w, 404, "This snapshot is no longer available in the selected remote folder.")
		return
	}
	started := false
	stale := errors.New("snapshot size changed")
	err = stream(ctx, d, name, func(src io.Reader, size int64) error {
		if size <= 0 || size > snapshotStreamLimit {
			return errors.New("unsupported snapshot size")
		}
		if want := r.URL.Query().Get("size"); want != "" && want != strconv.FormatInt(size, 10) {
			return stale
		}

		// Hold only the last block until the transport confirms EOF. On a
		// late error the browser sees a short response, never a successful ZIP.
		buf := make([]byte, 256<<10)
		for remaining := size; remaining > 0; {
			if err := ctx.Err(); err != nil {
				return err
			}
			block := buf
			if remaining < int64(len(buf)) {
				block = buf[:remaining]
			}
			if _, err := io.ReadFull(src, block); err != nil {
				return err
			}
			remaining -= int64(len(block))
			if remaining == 0 {
				var extra [1]byte
				if n, err := io.ReadFull(src, extra[:]); n != 0 || err != io.EOF {
					return errors.New("incomplete or changed snapshot")
				}
			}
			if !started {
				w.Header().Set("Cache-Control", "private, no-store")
				w.Header().Set("Content-Type", "application/zip")
				w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
				w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
				w.Header().Set("X-Accel-Buffering", "no")
				started = true
			}
			n, err := w.Write(block)
			if err != nil {
				return err
			}
			if n != len(block) {
				return io.ErrShortWrite
			}
		}
		return nil
	})
	if started || ctx.Err() != nil {
		return
	}
	if errors.Is(err, stale) {
		writeError(w, 409, "The remote ZIP size differs from the recorded snapshot. Scan remote storage again.")
		return
	}
	writeError(w, 502, "Cannot stream the selected ZIP. Check the remote file and connection.")
}
