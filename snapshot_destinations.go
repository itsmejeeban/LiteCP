package main

// The same endpoint fingerprint binds selections, scans and retention. A changed
// host, account, key or path invalidates stale selections instead of redirecting them.
func (cfg snapshotSettings) destinationAt(i int) BackupDestination {
	if i == 0 {
		return cfg.Destination
	}
	return cfg.Additional[i-1]
}

func (cfg snapshotSettings) destinationIndex(id string) int {
	if id != "" {
		for i := 0; i <= len(cfg.Additional); i++ {
			d := cfg.destinationAt(i)
			if d.Host != "" && snapshotRemoteDestinationID(d) == id {
				return i
			}
		}
	}
	return -1
}

// Only for a request-local copy. Never persist this temporary selection.
func (cfg *snapshotSettings) selectRemote(id string) bool {
	if id == "" {
		return true
	}
	i := cfg.destinationIndex(id)
	if i < 0 {
		return false
	}
	cfg.Destination = cfg.destinationAt(i)
	return true
}

func publicSnapshotDestination(d BackupDestination) BackupDestination {
	d.HasPassword = d.PasswordCipher != ""
	d.PasswordCipher = ""
	if d.Host != "" {
		d.ID = snapshotRemoteDestinationID(d)
	}
	return d
}

func (cfg snapshotSettings) publicDestinations() []BackupDestination {
	list := make([]BackupDestination, 0, len(cfg.Additional)+1)
	for i := 0; i <= len(cfg.Additional); i++ {
		if d := cfg.destinationAt(i); d.Host != "" {
			list = append(list, publicSnapshotDestination(d))
		}
	}
	return list
}
