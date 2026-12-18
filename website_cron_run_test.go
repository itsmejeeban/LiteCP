package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultCronRunUsesTheWebsitePHPAndApplicationScript(t *testing.T) {
	system := &System{}
	site := Site{AppType: "whmcs", Root: filepath.Join(t.TempDir(), "site root"), PHPVersion: "7.4", RuntimeUID: 15001, RuntimeGID: 15002}
	whmcs := filepath.Join(site.Root, "crons", "cron.php")
	if target := applicationCronTarget(site); target != whmcs {
		t.Fatalf("unexpected WHMCS cron script %q", target)
	}
	script := string(nativeApplicationCronRunScript(site, system.phpBinary(site.PHPVersion), whmcs))
	if !strings.Contains(script, "cd "+cronShellQuote(site.Root)+" || exit 1\n") ||
		!strings.HasSuffix(script, "exec '/opt/remi/php74/root/usr/bin/php' -q "+cronShellQuote(whmcs)+"\n") {
		t.Fatalf("unexpected WHMCS PHP 7.4 invocation %q", script)
	}
	site.AppType = "wordpress"
	if target := applicationCronTarget(site); target != filepath.Join(site.Root, "wp-cron.php") {
		t.Fatalf("unexpected WordPress cron script %q", target)
	}
	container := strings.Join(php73ApplicationCronRunArguments(site, whmcs), " ")
	if strings.Contains(container, "--pipe") || !strings.Contains(container, "-- /usr/bin/podman exec --user 15001:15002 --workdir "+site.Root) ||
		!strings.Contains(container, "litecp-php73 /usr/bin/timeout -k 2s 27s /usr/local/bin/php -q "+whmcs) {
		t.Fatalf("unexpected PHP 7.3 container invocation %q", container)
	}
	site.Root = "/home/litecp/example%$site"
	target := applicationCronTarget(site)
	container = strings.Join(php73ApplicationCronRunArguments(site, target), " ")
	if !strings.Contains(container, "--workdir /home/litecp/example%$$site ") ||
		!strings.HasSuffix(container, strings.ReplaceAll(target, "$", "$$")) {
		t.Fatalf("unexpected PHP 7.3 container path escaping %q", container)
	}
}

func TestDefaultCronRunRejectsAmbiguousOrUnavailableRequests(t *testing.T) {
	app, wordpress, regular := cronFixture(t)
	for _, request := range []struct {
		id, body string
		code     int
	}{
		{wordpress.ID, `{"application":true,"id":"some-custom-job"}`, 400},
		{regular.ID, `{"application":true}`, 404},
		{"missing-site", `{"application":true}`, 404},
		{wordpress.ID, `{"application":true}`, 400}, // Demo refuses execution, even with a valid target.
	} {
		response := httptest.NewRecorder()
		app.runWebsiteCron(response, httptest.NewRequest("POST", "/api/website-cron/run?siteId="+request.id, strings.NewReader(request.body)))
		if response.Code != request.code {
			t.Fatalf("request %s for %s returned %d, expected %d: %s", request.body, request.id, response.Code, request.code, response.Body.String())
		}
	}
	app.system.demo = false
	if err := app.store.UpdateSite(wordpress.ID, func(site *Site) { site.Suspended = true }); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	app.runWebsiteCron(response, httptest.NewRequest("POST", "/api/website-cron/run?siteId="+wordpress.ID, strings.NewReader(`{"application":true}`)))
	if response.Code != 409 {
		t.Fatalf("suspended website returned %d: %s", response.Code, response.Body.String())
	}
}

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
