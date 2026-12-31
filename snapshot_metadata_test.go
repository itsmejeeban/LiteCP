package main

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestSnapshotSourceNames(t *testing.T) {
	now := time.Date(2026, 12, 31, 22, 46, 43, 0, time.FixedZone("IST", 19800))
	const stem = "litecp-system-20261231-171643"
	for _, tc := range []struct{ host, address, identity string }{
		{"panel.example.com.", "192.0.2.10", "panel.example.com-ip-192.0.2.10"},
		{"node-ip-1", "10.0.0.1", "node-ip-1-ip-10.0.0.1"},
		{"node_2", "2001:db8::2", "node_2-ip-2001_db8__2"},
		{"../bad\n*", "127.0.0.1", "unknown-host-ip-unknown"},
		{"", "", "unknown-host-ip-unknown"},
	} {
		name := snapshotNameFor(now, tc.host, net.ParseIP(tc.address))
		if want := stem + "-host-" + tc.identity + ".zip"; name != want {
			t.Fatalf("got %q, want %q", name, want)
		}
		for _, base := range []string{name, stem + ".zip"} {
			for _, suffix := range []string{"", "-auto-Abc_01234-xY", "-auto-a-ip-unknown"} {
				full := strings.TrimSuffix(base, ".zip") + suffix + ".zip"
				run := (snapshotSettings{Pending: full}).snapshotRun()
				if !run.Started.Equal(now) || run.Automatic != (suffix != "") {
					t.Fatalf("incorrect history for %s: %+v", full, run)
				}
				if _, err := snapshotPath(full); err != nil {
					t.Fatal(err)
				}
				inventory := remoteSnapshotInventory(snapshotDeleteDestination(), []string{full})
				if len(inventory["deletable"].([]string)) != 1 {
					t.Fatal("remote inventory did not recognize", full)
				}
			}
		}
	}
	auto, err := scheduledSnapshotName(now)
	if err != nil || !strings.HasPrefix(auto, stem+"-host-") || !strings.Contains(auto, "-ip-") || !scheduledSnapshot(auto) {
		t.Fatal("scheduled name missing identity or token", auto, err)
	}
}

func TestSnapshotSourceNameRejectsMalformedRemoteNames(t *testing.T) {
	const prefix = "litecp-system-20261231-171643-host-"
	for _, name := range []string{
		prefix + "../node-ip-192.0.2.10.zip",
		prefix + "node..example-ip-192.0.2.10.zip",
		prefix + "node*-ip-192.0.2.10.zip",
		prefix + "node-ip-999.0.0.1.zip",
		prefix + "node-ip-2001:db8::1.zip",
		prefix + "node-ip-192.0.2.10-auto-bad.zip",
		prefix + "node.zip",
		"litecp-system-20260230-171643-host-node-ip-192.0.2.10.zip",
	} {
		if generatedSnapshotName(name) || scheduledSnapshot(name) {
			t.Fatal("recognized an invalid name", name)
		}
	}
}
