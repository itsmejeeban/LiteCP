package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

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
