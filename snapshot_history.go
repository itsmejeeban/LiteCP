package main

import (
	"strings"
	"time"
)

const snapshotHistoryLimit = 200

// Store the destination as it was when the job ran. Never copy credentials,
// raw transfer errors, or connection settings into the history response.
type snapshotRun struct {
	Name        string    `json:"name"`
	Started     time.Time `json:"started"`
	Automatic   bool      `json:"automatic"`
	Storage     string    `json:"storage"`
	Destination string    `json:"destination,omitempty"`
	Size        int64     `json:"size,omitempty"`
	State       string    `json:"state"`
	Detail      string    `json:"detail"`
}

func (cfg snapshotSettings) snapshotRun() snapshotRun {
	started, _ := generatedSnapshotTime(cfg.Pending)
	run := snapshotRun{Name: cfg.Pending, Started: started, Automatic: scheduledSnapshot(cfg.Pending), State: "running", Detail: "Creating snapshot", Storage: "remote"}
	switch {
	case run.Automatic:
		run.Storage = cfg.ScheduleStorage
	case cfg.LocalCapture != "":
		run.Storage = "local"
	case cfg.PendingRemoteOnly:
		run.Storage = "remote-only"
	}
	if run.Storage != "local" && cfg.selectRemote(cfg.PendingTarget) {
		d := cfg.Destination
		run.Destination = d.Name + " · " + d.Host
	}
	if cfg.UploadStatus == "Uploading snapshot" || cfg.UploadStatus == "Finishing local snapshot" {
		run.Detail = cfg.UploadStatus
	}
	return run
}

func (cfg *snapshotSettings) recordSnapshot(run snapshotRun, state, detail string, size int64) {
	run.State, run.Detail, run.Size = state, detail, size
	if len(cfg.History) >= snapshotHistoryLimit {
		cfg.History = cfg.History[:snapshotHistoryLimit-1]
	}
	cfg.History = append([]snapshotRun{run}, cfg.History...)
}

func (cfg *snapshotSettings) finishSnapshot(run snapshotRun, size int64, captureErr, uploadErr, cleanupErr error, retentionFailed bool) {
	switch {
	case captureErr != nil:
		cfg.recordSnapshot(run, "failed", "Local ZIP verification failed. Check snapshot storage.", 0)
	case uploadErr != nil:
		cfg.recordSnapshot(run, "failed", "Remote upload or verification failed. Check the local ZIP and remote destination.", size)
	case cleanupErr != nil:
		cfg.recordSnapshot(run, "warning", "Remote upload verified. Check local storage and retention.", size)
	case retentionFailed:
		cfg.recordSnapshot(run, "warning", "Snapshot saved. Automatic retention needs attention.", size)
	default:
		cfg.recordSnapshot(run, "complete", strings.TrimSpace(cfg.UploadStatus), size)
	}
}
