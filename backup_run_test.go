package main

import (
	"testing"
	"time"
)

func TestBackupRunFolder(t *testing.T) {
	started := time.Date(2026, 12, 7, 4, 5, 6, 123, time.UTC)
	original := BackupDestination{RemotePath: "/litecp-backups/daily"}
	first := backupRunDestination(original, started)
	second := backupRunDestination(original, started)
	if first.RemotePath != second.RemotePath || first.RemotePath != "/litecp-backups/daily/2026-12-07_04-05-06.000000123_UTC" {
		t.Fatal(first.RemotePath, second.RemotePath)
	}
	if original.RemotePath != "/litecp-backups/daily" {
		t.Fatal("saved destination modified")
	}
	if backupRunDestination(original, started.Add(time.Second)).RemotePath == first.RemotePath {
		t.Fatal("runs collided")
	}
}
