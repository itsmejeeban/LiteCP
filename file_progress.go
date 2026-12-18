package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

const fileProgressMediaType = "application/x-ndjson"

type fileWorkKey struct{}

type fileWorkProgress struct {
	send         func(any)
	phase        string
	bytes, total int64
	last         time.Time
}

func fileOperationResponse(w http.ResponseWriter, r *http.Request) (context.Context, func(), func(int, any, error)) {
	flusher, supportsFlush := w.(http.Flusher)
	if r.Header.Get("Accept") != fileProgressMediaType || !supportsFlush {
		return r.Context(), func() {}, func(status int, result any, err error) {
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, status, result)
		}
	}
	ctx, cancel := context.WithCancel(r.Context())
	w.Header().Set("Content-Type", fileProgressMediaType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	work := &fileWorkProgress{send: func(value any) {
		if ctx.Err() != nil {
			return
		}
		if err := json.NewEncoder(w).Encode(value); err != nil {
			cancel()
			return
		}
		flusher.Flush()
	}}
	ctx = context.WithValue(ctx, fileWorkKey{}, work)
	startFileWork(ctx, "checking", 0)
	return ctx, cancel, func(_ int, _ any, err error) {
		if err != nil {
			work.send(map[string]string{"status": "error", "error": err.Error()})
			return
		}
		work.send(map[string]string{"status": "complete"})
	}
}

func startFileWork(ctx context.Context, phase string, total int64) {
	if work, ok := ctx.Value(fileWorkKey{}).(*fileWorkProgress); ok {
		work.phase, work.bytes, work.total = phase, 0, total
		work.report()
	}
}

func (work *fileWorkProgress) report() {
	work.last = time.Now()
	work.send(map[string]any{"status": "running", "phase": work.phase, "bytes": work.bytes, "total": work.total})
}

func fileWorkReader(ctx context.Context, source io.Reader) io.Reader {
	reader := archiveContextReader{ctx: ctx, source: source}
	if work, ok := ctx.Value(fileWorkKey{}).(*fileWorkProgress); ok {
		reader.count = func(n int) {
			work.bytes += int64(n)
			if time.Since(work.last) >= 250*time.Millisecond {
				work.report()
			}
		}
	}
	return reader
}
