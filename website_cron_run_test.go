package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestCronTestCapturesServiceOutputAndLauncherFailure(t *testing.T) {
	dir, err := os.MkdirTemp("", "litecp-cron-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if len(filepath.Join(dir, "cron-test-4294967295", "output.sock")) >= 108 {
		t.Skip("temporary directory path is too long for a Unix socket")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	script := "printf test\n"
	output, err := captureCronTestOutput(ctx, dir, []byte(script), func(args []string, _ io.Writer) error {
		if len(args) != 3 || args[2] != "--property=StandardError=inherit" {
			t.Fatalf("unexpected systemd stream arguments: %v", args)
		}
		input, err := os.ReadFile(strings.TrimPrefix(args[0], "--property=StandardInput=file:"))
		if err != nil || string(input) != script {
			t.Fatalf("cron input %q, %v", input, err)
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", strings.TrimPrefix(args[1], "--property=StandardOutput=file:"))
		if err != nil {
			return err
		}
		defer conn.Close()
		_, err = io.WriteString(conn, strings.Repeat("a", 70<<10))
		return err
	})
	if err != nil || output != strings.Repeat("a", 64<<10)+"\n[Output truncated at 64 KiB]" {
		t.Fatalf("length of captured output = %d, %v", len(output), err)
	}
	startupErr := errors.New("unit could not start")
	output, err = captureCronTestOutput(ctx, dir, []byte(script), func(_ []string, capture io.Writer) error {
		_, _ = io.WriteString(capture, startupErr.Error())
		return startupErr
	})
	if !errors.Is(err, startupErr) || output != startupErr.Error() {
		t.Fatalf("launcher failure output %q, %v", output, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected test files after cleanup: %v, %v", entries, err)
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
		"--pipe",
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
	site := Site{RuntimeUID: 1934344478, RuntimeGID: 1934344478}
	args := strings.Join(cronTestArguments(site), " ")
	if strings.Contains(args, "--pipe") || strings.Contains(strings.Join(hostingCronArguments(site, 30, "/bin/sh"), " "), "--pipe") {
		t.Fatal("cron tests must let systemd open standard streams")
	}
	if !strings.Contains(args, "-- /usr/bin/setpriv --reuid=1934344478 --regid=1934344478 --clear-groups --no-new-privs /bin/sh") {
		t.Fatal("website identity drop missing")
	}
	for _, property := range []string{"RuntimeMaxSec=30", "MemoryMax=256M", "TasksMax=32", "NoNewPrivileges=yes"} {
		if !strings.Contains(args, property) {
			t.Fatal("resource protection missing: " + property)
		}
	}
}
