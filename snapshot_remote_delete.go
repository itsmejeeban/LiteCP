package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// A scan must never authorize the same filename on a different host, account
// or folder. The identifier is a stale-selection guard, not a credential.
func snapshotRemoteDestinationID(d BackupDestination) string {
	target, _ := json.Marshal([]string{d.Protocol, d.Host, strconv.Itoa(d.Port), d.Username, d.RemotePath, d.HostKeySHA256})
	sum := sha256.Sum256(target)
	return hex.EncodeToString(sum[:])
}

func snapshotDeletionTargetAllowed(d BackupDestination) bool {
	// SFTP batch operations can expand patterns. Allow only literal folders.
	return supportedSnapshotDestination(d.Protocol) && validateBackupDestination(d, true) == nil &&
		strings.HasPrefix(d.RemotePath, "/") && !strings.ContainsAny(d.RemotePath, "*?[]{}\\\x00")
}

func generatedSnapshotName(name string) bool {
	_, ok := generatedSnapshotTime(name)
	return ok
}

func snapshotRemoteRecord(d BackupDestination, name string, size int64) Backup {
	remote := (&url.URL{Scheme: d.Protocol, Host: net.JoinHostPort(d.Host, strconv.Itoa(d.Port)), Path: path.Join(d.RemotePath, name)}).String()
	return Backup{Path: name, RemotePath: remote, Size: size}
}

func snapshotRemoteLocation(d BackupDestination) string {
	return strings.ToUpper(d.Protocol) + " · " + net.JoinHostPort(d.Host, strconv.Itoa(d.Port)) + d.RemotePath
}

func remoteSnapshotInventory(d BackupDestination, names []string) map[string]any {
	// Existing folders can also contain unrelated ZIPs. Keep them retrievable
	// while restricting deletion to LiteCP's generated snapshot names.
	deletable := []string{}
	if snapshotDeletionTargetAllowed(d) {
		for _, name := range names {
			if generatedSnapshotName(name) {
				deletable = append(deletable, name)
			}
		}
	}
	return map[string]any{
		"items": names, "destinationID": snapshotRemoteDestinationID(d), "deletable": deletable,
		"location": snapshotRemoteLocation(d),
	}
}

func (a *App) deleteRemoteSnapshot(w http.ResponseWriter, r *http.Request,
	active func(context.Context) (bool, error),
	scan func(context.Context, BackupDestination) ([]string, error),
	operation func(context.Context, *BackupDestination, Backup, string, string) error,
) {
	var input struct {
		Name          string `json:"name"`
		DestinationID string `json:"destinationID"`
		HistorySize   *int64 `json:"historySize,omitempty"`
		Confirm       bool   `json:"confirm"`
	}
	if decodeJSONWithLimit(r, &input, 4096) != nil || !input.Confirm || input.DestinationID == "" || !generatedSnapshotName(input.Name) {
		writeError(w, 400, "Select and confirm a LiteCP-generated remote snapshot.")
		return
	}
	if a.system.demo {
		writeError(w, 400, "System snapshots require an installed server.")
		return
	}
	// Serialize against settings changes and snapshot starts. Bound the lock
	// time even if the remote server stops responding during a bulk operation.
	snapshotSettingsMu.Lock()
	defer snapshotSettingsMu.Unlock()
	cfg, err := a.readSnapshotSettings()
	if err != nil {
		writeError(w, 500, "Cannot check snapshot settings.")
		return
	}
	i := cfg.destinationIndex(input.DestinationID)
	if i < 0 || !snapshotDeletionTargetAllowed(cfg.destinationAt(i)) {
		writeError(w, 409, "Check the snapshot destination and scan remote storage again.")
		return
	}
	d := cfg.destinationAt(i)
	if input.HistorySize != nil && !cfg.historyCopyMatches(input.Name, *input.HistorySize, input.DestinationID) {
		writeError(w, 409, "Snapshot history changed. Refresh history and select the remote copy again.")
		return
	}
	if cfg.Pending != "" {
		writeError(w, 409, "Wait for the snapshot upload to finish before deleting remote snapshots.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if running, err := active(ctx); err != nil {
		writeError(w, 503, "Cannot check whether a snapshot operation is running.")
		return
	} else if running {
		writeError(w, 409, "Wait for the snapshot operation to finish before deleting remote snapshots.")
		return
	}
	names, err := scan(ctx, d)
	if err != nil {
		writeError(w, 502, "Could not verify the remote snapshot listing.")
		return
	}
	if !containsAPIValue(names, input.Name) {
		writeError(w, 404, "Remote snapshot not found. Scan remote storage again.")
		return
	}
	record := snapshotRemoteRecord(d, input.Name, 0)
	if input.HistorySize != nil {
		record.Size = *input.HistorySize
		if err := operation(ctx, &d, record, "stat", ""); err != nil {
			writeError(w, 409, "Cannot verify the recorded size of this remote ZIP. Check remote storage.")
			return
		}
	}
	if err := operation(ctx, &d, record, "remove", ""); err != nil {
		writeError(w, 502, "Could not confirm remote deletion. Scan remote storage again.")
		return
	}
	_ = a.store.AddActivity("Remote system snapshot deleted", d.Host+" "+input.Name, "warning")
	if cfg.markRemoteRemoved(input.Name, input.DestinationID) {
		if err := a.writeSnapshotSettings(cfg); err != nil {
			writeJSON(w, http.StatusOK, map[string]string{"warning": "Remote ZIP deleted, but history could not be updated."})
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
