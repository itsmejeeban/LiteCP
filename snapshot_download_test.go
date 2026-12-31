package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSnapshotHistoryCopySelection(t *testing.T) {
	root := t.TempDir()
	d := snapshotDeleteDestination()
	other := d
	other.RemotePath = "/another"
	cfg := snapshotSettings{Destination: d, Additional: []BackupDestination{other}, Pending: remoteDeleteName, PendingTarget: snapshotRemoteDestinationID(other), PendingRemoteOnly: true}
	run := cfg.snapshotRun()
	if run.DestinationID != cfg.PendingTarget {
		t.Fatal("did not capture the selected destination")
	}
	cfg.Pending = ""
	cfg.recordSnapshot(run, "complete", "Saved", 3)
	if err := os.WriteFile(filepath.Join(root, run.Name), []byte("zip"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(source string) {
		t.Helper()
		got := cfg.historyItems(root)[0]
		if got.Source != source || (source == "remote" && got.DestinationID != cfg.PendingTarget) {
			t.Fatalf("expected %q, got %+v", source, got)
		}
	}
	check("remote") // Never substitute a same-named local file for remote-only.
	cfg.History[0].Storage = "remote"
	check("local")
	cfg.History[0].Size = 5
	check("remote")
	cfg.History[0].Storage = "local"
	check("")
	cfg.History[0].Storage = "remote-only"
	cfg.Additional = nil
	check("") // Same label but a different folder.
	cfg.History[0].DestinationID = ""
	cfg.Additional = []BackupDestination{other}
	check("") // Ambiguous legacy record.
	cfg.Destination = other
	cfg.Additional = nil
	check("remote")
	cfg.History[0].State = "failed"
	check("")
}

func TestSnapshotDownloadStreams(t *testing.T) {
	d := snapshotDeleteDestination()
	for _, tc := range []struct {
		scenario, name string
		code           int
	}{
		{"ok", remoteDeleteName, 200}, {"missing", "absent.zip", 404}, {"transfer", remoteDeleteName, 502},
		{"stale", remoteDeleteName, 409}, {"glob", "*.zip", 400}, {"escape", "../a.zip", 400},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", remoteDeleteRoute+"?size=3", nil)
			serveRemoteSnapshot(w, r, d, tc.name, func(context.Context, BackupDestination) ([]string, error) {
				return []string{remoteDeleteName}, nil
			}, func(_ context.Context, target BackupDestination, name string, send sendSnapshot) error {
				if name != remoteDeleteName || target != d {
					t.Fatal("wrong remote selection")
				}
				if tc.scenario == "transfer" {
					return errors.New("secret diagnostic")
				}
				content := "ZIP"
				if tc.scenario == "stale" {
					content = "changed"
				}
				return send(strings.NewReader(content), int64(len(content)))
			})
			if w.Code != tc.code || strings.Contains(w.Body.String(), "secret") {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if tc.code == 200 && (w.Body.String() != "ZIP" || !strings.Contains(w.Header().Get("Content-Disposition"), remoteDeleteName) || w.Header().Get("Content-Type") != "application/zip") {
				t.Fatal("incorrect download")
			}
			if tc.code == 200 && (w.Header().Get("Content-Length") != "3" || w.Header().Get("X-Accel-Buffering") != "no") {
				t.Fatal("missing length or buffering enabled")
			}
		})
	}
}

func TestSnapshotDownloadAccess(t *testing.T) {
	if hostingRouteAllowed("GET", remoteDeleteRoute) {
		t.Fatal("hosting account can download system snapshots")
	}
	for _, role := range []string{"viewer", "backups", "websites", "email"} {
		if operatorRouteAllowed(role, "GET", remoteDeleteRoute) {
			t.Fatal("unexpected remote access for", role)
		}
	}
	a := snapshotScheduleApp(t)
	d := snapshotDeleteDestination()
	if err := a.writeSnapshotSettings(snapshotSettings{Destination: d}); err != nil {
		t.Fatal(err)
	}
	id := snapshotRemoteDestinationID(d)
	for _, tc := range []struct {
		id       string
		external bool
		code     int
	}{
		{"missing", false, 409}, {"", false, 403}, {id, true, 403},
	} {
		r := httptest.NewRequest("GET", remoteDeleteRoute+"?download="+remoteDeleteName+"&destinationID="+tc.id, nil)
		if tc.external {
			r = r.WithContext(context.WithValue(r.Context(), externalAPIGrantKey{}, externalAPIGrant{Path: remoteDeleteRoute, Method: "GET"}))
		}
		w := httptest.NewRecorder()
		a.snapshotRemoteAPI(w, r)
		if w.Code != tc.code {
			t.Fatalf("unexpected access: %d %s", w.Code, w.Body.String())
		}
	}
}

func listFixtureSnapshot(context.Context, BackupDestination) ([]string, error) {
	return []string{remoteDeleteName}, nil
}

// Only produce the first block of a 100 GiB source. If the handler tries to
// spool the entire file, the client cannot receive this block before timeout.
func TestSnapshotStreamingStartsEarlyAndCancels(t *testing.T) {
	const size int64 = 100 << 30
	stopped := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(stopped)
		serveRemoteSnapshot(w, r, snapshotDeleteDestination(), remoteDeleteName, listFixtureSnapshot,
			func(ctx context.Context, _ BackupDestination, _ string, send sendSnapshot) error {
				pr, pw := io.Pipe()
				defer pr.Close()
				go func() {
					defer pw.Close()
					if _, err := pw.Write(make([]byte, 256<<10)); err == nil {
						<-ctx.Done()
					}
				}()
				return send(pr, size)
			})
	}))
	defer srv.Close()
	client := srv.Client()
	client.Timeout = 5 * time.Second
	res, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if res.ContentLength != size {
		res.Body.Close()
		t.Fatal(res.ContentLength)
	}
	_, err = io.ReadFull(res.Body, make([]byte, 4096))
	res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("transfer continued after browser disconnect")
	}
}

func TestSnapshotStreamingRejectsTruncation(t *testing.T) {
	const block = 256 << 10
	for _, length := range []int{block - 1, block, 2*block - 1, 2*block + 1} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", remoteDeleteRoute, nil)
		serveRemoteSnapshot(w, r, snapshotDeleteDestination(), remoteDeleteName, listFixtureSnapshot,
			func(_ context.Context, _ BackupDestination, _ string, send sendSnapshot) error {
				return send(strings.NewReader(strings.Repeat("z", length)), 2*block)
			})
		if length < block {
			if w.Code != 502 {
				t.Fatal(w.Code)
			}
		} else if w.Body.Len() != block || w.Header().Get("Content-Length") != strconv.Itoa(2*block) || strings.Contains(w.Body.String(), "error") {
			t.Fatal("transfer failure not visible as short response", w.Body.Len())
		}
	}
}

func TestBrokerLargeDownloadBudgetIsSnapshotOnly(t *testing.T) {
	const size int64 = 100 << 30
	h := http.Header{"Content-Type": {"application/zip"}, "Content-Length": {strconv.FormatInt(size, 10)}}
	for _, tc := range []struct {
		url, method string
		status      int
		want        int64
	}{
		{remoteDeleteRoute + "?download=file.zip", "GET", 200, size},
		{remoteDeleteRoute + "?download=file.zip", "POST", 200, 0},
		{remoteDeleteRoute + "?download=file.zip", "GET", 403, 0},
		{remoteDeleteRoute, "GET", 200, 0},
		{"/api/other?download=file.zip", "GET", 200, 0},
	} {
		r := httptest.NewRequest(tc.method, tc.url, nil)
		if got := brokerSnapshotSize(r, tc.status, h); got != tc.want {
			t.Fatalf("%v got %d", tc, got)
		}
	}
}

// Count logical bytes without allocating a multi-gigabyte fixture or writing
// the payload to a disk, socket or httptest.ResponseRecorder.
type virtualSnapshot struct{ remaining int64 }

func (v *virtualSnapshot) Read(p []byte) (int, error) {
	if v.remaining == 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > v.remaining {
		n = v.remaining
	}
	v.remaining -= n
	return int(n), nil
}

type snapshotCounter struct {
	*httptest.ResponseRecorder
	sent    int64
	largest int
}

func (w *snapshotCounter) Write(b []byte) (int, error) {
	if len(b) > w.largest {
		w.largest = len(b)
	}
	w.sent += int64(len(b))
	return len(b), nil
}
func TestSnapshotStreamingBeyondDefaultBrokerBudget(t *testing.T) {
	const size int64 = 100<<30 + 17
	r := httptest.NewRequest("GET", remoteDeleteRoute+"?download="+remoteDeleteName, nil)
	w := &snapshotCounter{ResponseRecorder: httptest.NewRecorder()}
	serveRemoteSnapshot(w, r, snapshotDeleteDestination(), remoteDeleteName, listFixtureSnapshot,
		func(_ context.Context, _ BackupDestination, _ string, send sendSnapshot) error {
			return send(&virtualSnapshot{remaining: size}, size)
		})
	if w.sent != size || w.largest > 256<<10 || w.largest == 0 {
		t.Fatalf("bytes=%d largest block=%d", w.sent, w.largest)
	}
	wire := &brokerResponseWriter{request: r, header: w.Header(), conn: io.Discard, body: brokerBodyWriter{target: io.Discard, remaining: brokerStreamLimit}}
	wire.WriteHeader(200)
	if wire.body.remaining != size {
		t.Fatal("broker did not adopt the exact download length")
	}
}
