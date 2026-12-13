package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCronTestOutputIsBounded(t *testing.T) {
	output := &cronTestOutput{}
	input := []byte(strings.Repeat("x", 100000))
	n, err := output.Write(input)
	if err != nil || n != len(input) || len(output.data) != 65536 || !output.truncated {
		t.Fatal("cron output was not bounded")
	}
	if _, err = output.Write([]byte("more")); err != nil || len(output.data) != 65536 {
		t.Fatal("output limit changed")
	}
}

func TestHostingCronLauncherRestrictsFilesystemAndIdentity(t *testing.T) {
	system := &System{dataDir: t.TempDir(), demo: true}
	site := Site{ID: "hosting-cron", Domain: "hosting.example", Root: defaultSiteRoot("hosting.example"),
		RuntimeUID: 100011, RuntimeGID: 100012, PHPVersion: "8.3"}
	if err := system.prepareHostingCronLauncher(site); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(system.hostingCronLauncherPath(site))
	if err != nil {
		t.Fatal(err)
	}
	sandbox := string(content)
	writable := site.Root + " " + filepath.Join(siteHome(site), "tmp")
	for _, option := range []string{
		"--reuid=100011", "--regid=100012", "--clear-groups", "--no-new-privs", "--property=ProtectHome=tmpfs",
		"--property=ProtectSystem=strict", "--property=BindPaths=" + writable, "--property=ReadWritePaths=" + writable,
		"--property=IPAddressDeny=localhost", "--property=PrivateTmp=yes",
	} {
		if !strings.Contains(sandbox, option) {
			t.Errorf("cron sandbox is missing %s", option)
		}
	}
	other := site
	other.Root = defaultSiteRoot("another.example")
	if err := system.prepareHostingCronLauncher(other); err == nil {
		t.Fatal("cron accepted an unrelated website root")
	}
}

func TestCronTestDropsToWebsiteIdentityBeforeShell(t *testing.T) {
	args := strings.Join(cronTestArguments(Site{RuntimeUID: 1934344478, RuntimeGID: 1934344478}), " ")
	if !strings.Contains(args, "-- /usr/bin/setpriv --reuid=1934344478 --regid=1934344478 --clear-groups --no-new-privs /bin/sh") {
		t.Fatal("website identity drop missing")
	}
	for _, property := range []string{"RuntimeMaxSec=30", "MemoryMax=256M", "TasksMax=32", "NoNewPrivileges=yes"} {
		if !strings.Contains(args, property) {
			t.Fatal("resource protection missing: " + property)
		}
	}
}
