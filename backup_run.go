package main

import (
	"path"
	"time"
)

// UTC makes folders unambiguous across servers and daylight-saving changes.
func backupRunFolder(started time.Time) string {
	return started.UTC().Format("2006-01-02_15-04-05.000000000") + "_UTC"
}

func backupRunDestination(destination BackupDestination, started time.Time) BackupDestination {
	destination.RemotePath = path.Join(destination.RemotePath, backupRunFolder(started))
	return destination
}
