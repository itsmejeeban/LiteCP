package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestWebrootSSLConfigPreservesWebsiteRules(t *testing.T) {
	site := Site{Domain: "example.com"}
	original := "server {\n listen 80;\n server_name example.com;\n root /home/litecp/example.com/public_html;\n modsecurity on;\n location / { try_files $uri /index.php; }\n}\n"
	challenge, err := webrootSSLConfig(original, site, false)
	if err != nil {
		t.Fatal(err)
	}
	active, err := webrootSSLConfig(challenge, site, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"modsecurity on;", "root /home/litecp/example.com/public_html;", "listen 443 ssl;", "/etc/letsencrypt/live/example.com/fullchain.pem", "location ^~ /.well-known/acme-challenge/"} {
		if !strings.Contains(active, part) {
			t.Fatal("lost rule:", part)
		}
	}
	again, err := webrootSSLConfig(active, site, true)
	if err != nil || again != active {
		t.Fatal("SSL application must be idempotent", err)
	}
	if strings.Contains(challenge, "listen 443 ssl") {
		t.Fatal("TLS enabled before issuance")
	}
}
func TestWebrootSSLConfigRejectsAmbiguousConfiguration(t *testing.T) {
	if _, err := webrootSSLConfig("server { }\nserver { }", Site{Domain: "example.com"}, true); err == nil {
		t.Fatal("ambiguous configuration accepted")
	}
}

func TestHostingSSLConfigUsesProtectedWebrootAndPreservesBoundary(t *testing.T) {
	site := Site{ID: "customer", Domain: "example.com", Root: defaultSiteRoot("example.com")}
	socket := "/run/php/hosting.sock"
	original := "server {\n listen 80;\n server_name example.com;\n root " + filepath.ToSlash(site.Root) +
		";\n location ~ \\.php$ { fastcgi_pass unix:" + socket + "; fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name; }\n}\n"
	protected, err := protectHostingNginx(original, site, socket)
	if err != nil {
		t.Fatal(err)
	}
	challenge, err := webrootSSLConfig(protected, site, false, hostingACMEWebroot(site))
	if err != nil {
		t.Fatal(err)
	}
	active, err := webrootSSLConfig(challenge, site, true, hostingACMEWebroot(site))
	if err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{challenge, active} {
		checked, err := protectHostingNginx(content, site, socket)
		if err != nil || checked != content {
			t.Fatalf("SSL changed the hosting account boundary: %v", err)
		}
		if strings.Count(content, websiteACMELocation(hostingACMEWebroot(site))) != 1 {
			t.Fatal("expected one protected ACME route")
		}
	}
}

func TestWebrootSSLConfigResourceProxyAndSuspension(t *testing.T) {
	site := Site{Domain: "example.test", Root: "/home/litecp/example.test/public_html", Suspended: true}
	original := resourceFrontendConfig("server {\n listen 80;\n location / { proxy_pass http://127.0.0.1:21000; }\n}\n", "", site)
	challenge, err := webrootSSLConfig(original, site, false)
	if err != nil || challenge != original {
		t.Fatalf("challenge preparation changed existing routing: %v", err)
	}
	active, err := webrootSSLConfig(challenge, site, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(active, suspensionTLSMarker) ||
		!strings.Contains(active, "return 503") ||
		!strings.Contains(active, "proxy_pass http://127.0.0.1:21000") ||
		strings.Count(active, "location ^~ /.well-known/acme-challenge/") != 1 {
		t.Fatal("TLS activation did not preserve proxy, suspension and challenge routing")
	}
}
