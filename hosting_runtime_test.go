package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostingPHPPoolAcceptsTuningWithoutChangingIdentity(t *testing.T) {
	s := &System{}
	site := Site{ID: "customer", Domain: "customer.example", Root: defaultSiteRoot("customer.example"),
		RuntimeUID: 100001, RuntimeGID: 100001, PHPVersion: "8.3"}
	pool := strings.Replace(s.phpPoolConfig(site), "pm = ondemand", "pm = dynamic", 1)
	pool = preserveFPMDirective("php_admin_value[memory_limit] = 256M", pool, "php_admin_value[memory_limit]")
	if got := s.phpPoolConfigWithTuning(site, pool); got != pool {
		t.Fatal("configured PHP pool tuning was not accepted")
	}
	wrongIdentity := strings.Replace(pool, "user = 100001", "user = 100002", 1)
	if got := s.phpPoolConfigWithTuning(site, wrongIdentity); got != pool {
		t.Fatal("the expected pool inherited the wrong site UID")
	}
	site.PHPSettings = map[string]string{"memory_limit": "160M"}
	if got := s.phpPoolConfigWithTuning(site, pool); !strings.Contains(got, "php_admin_value[memory_limit] = 160M") {
		t.Fatal("an existing pool default displaced the website's PHP.ini setting")
	}
}

func TestHostingAccountRuntimeMarker(t *testing.T) {
	s := &System{dataDir: t.TempDir(), demo: true}
	site := Site{ID: "hosting-1_", Domain: "example.test", Root: defaultSiteRoot("example.test"), RuntimeUID: 100001, RuntimeGID: 100001, PHPVersion: "8.3"}
	other := Site{ID: "other", Domain: "other.test", Root: defaultSiteRoot("other.test"), RuntimeUID: site.RuntimeUID, RuntimeGID: 100002}
	if err := s.prepareHostingAccount(context.Background(), site, []Site{site, other}); err == nil || s.hostingAccountRuntimeReady(site) {
		t.Fatal("shared runtime identity was accepted")
	}
	if err := s.prepareHostingAccount(context.Background(), site, []Site{site}); err != nil {
		t.Fatal(err)
	}
	if !s.hostingAccountRuntimeReady(site) ||
		!strings.Contains(s.nginxConfig(site), hostingAccountHostGuard(site)+hostingAccountNginxGuard) {
		t.Fatal("prepared boundary was not applied to regenerated site routing")
	}
	site.PHPVersion = "8.5"
	if s.hostingAccountRuntimeReady(site) {
		t.Fatal("changed runtime accepted an old boundary marker")
	}
}

func TestProtectHostingNginxPreservesTLSAndRejectsUnsafeOverrides(t *testing.T) {
	site := Site{Domain: "example.test", Root: defaultSiteRoot("example.test")}
	socket := "/run/php/hosting.sock"
	config := fmt.Sprintf("# managed site\nserver {\n server_name example.test;\n return 301 https://$host$request_uri;\n}\n"+
		"server {\n server_name example.test;\n root %s;\n ssl_certificate /etc/letsencrypt/live/example.test/fullchain.pem;\n"+
		" location / { try_files $uri /index.php?$query_string; }\n"+
		" location ~ \\.php$ { include fastcgi_params; fastcgi_pass unix:%s; fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name; }\n"+
		" location /test { return 200 'literal { server } # text'; }\n}\n", filepath.ToSlash(site.Root), socket)
	protected, err := protectHostingNginx(config, site, socket)
	if err != nil {
		t.Fatal(err)
	}
	guard := hostingAccountHostGuard(site) + hostingAccountNginxGuard
	if count := strings.Count(protected, guard); count != 2 ||
		strings.ReplaceAll(protected, "\n"+guard, "") != config {
		t.Fatalf("expected protection in both blocks without changing routing:\n%s", protected)
	}
	if second, err := protectHostingNginx(protected, site, socket); err != nil || second != protected {
		t.Fatal("symlink protection must be idempotent", err)
	}
	withHost := strings.Replace(config, "server {\n", "server {\n"+hostingAccountHostGuard(site), 1)
	withBoth, err := protectHostingNginx(withHost, site, socket)
	if checked, checkErr := protectHostingNginx(withBoth, site, socket); err != nil || checkErr != nil || checked != withBoth {
		t.Fatal("an existing host guard must remain intact when adding the symlink guard", err, checkErr)
	}
	for _, unsafe := range []string{
		"disable_symlinks off;", "alias /outside;", "autoindex on;", "random_index on;",
		"dav_methods PUT;", "root /outside;", "include custom.conf;", "fastcgi_pass unix:/run/php/other.sock;",
	} {
		changed := strings.Replace(config, "location / {", "location / { "+unsafe, 1)
		if _, err := protectHostingNginx(changed, site, socket); err == nil {
			t.Fatalf("unsafe delegated site configuration accepted: %s", unsafe)
		}
	}
}

func TestHostingApplicationKeepsProtectedRouting(t *testing.T) {
	s := &System{dataDir: t.TempDir(), demo: true}
	site := Site{ID: "application-site", Domain: "application.example", Root: defaultSiteRoot("application.example"),
		AppType: "regular", PHPVersion: "8.3", RuntimeUID: 100011, RuntimeGID: 100011}
	if err := s.prepareHostingAccount(context.Background(), site, []Site{site}); err != nil {
		t.Fatal(err)
	}
	site.Application = &ApplicationHosting{Language: "node", Version: "24", Command: "node index.js", Port: 25000}
	if !s.hostingAccountRuntimeReady(site) {
		t.Fatal("application configuration invalidated hosting account access")
	}
	for _, state := range []struct{ enabled, stopped bool }{{false, false}, {true, false}, {true, true}} {
		site.Application.Enabled, site.Application.Stopped = state.enabled, state.stopped
		config := s.nginxConfig(site)
		if protected, err := protectHostingNginx(config, site, s.sitePHPSocket(site)); err != nil || protected != config {
			t.Fatalf("protected app routing differs for runtime state %+v: %v", state, err)
		}
	}
	site.Application.Enabled, site.Application.Stopped = true, false
	config := strings.Replace(s.nginxConfig(site), "127.0.0.1:25000", "127.0.0.1:25001", 1)
	if _, err := protectHostingNginx(config, site, s.sitePHPSocket(site)); err == nil {
		t.Fatal("application routing accepted a different container port")
	}
	for _, server := range []bool{false, true} {
		args := strings.Join(s.applicationContainerArgs(site, *site.Application, "customer", "node server.js", server), " ")
		if !strings.Contains(args, "--network=slirp4netns:allow_host_loopback=false") {
			t.Fatal("hosting application did not retain loopback isolation")
		}
	}
	site.Application.Enabled = false
	config, err := webrootSSLConfig(s.nginxConfig(site), site, true, hostingACMEWebroot(site))
	if err != nil {
		t.Fatal(err)
	}
	challenge := websiteACMELocation(hostingACMEWebroot(site))
	for _, suspension := range []bool{true, false} {
		config = suspensionSiteConfig(config, site, suspension)
		checked, err := protectHostingNginx(config, site, s.sitePHPSocket(site))
		if err != nil || checked != config || !strings.Contains(config, challenge) {
			t.Fatalf("suspension=%t changed the application hosting or ACME boundary: %v", suspension, err)
		}
	}
}
