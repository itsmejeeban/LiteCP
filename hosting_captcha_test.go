package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostingNginxKeepsManagedCaptchaAndHostGuards(t *testing.T) {
	system := &System{dataDir: t.TempDir(), demo: true}
	site := Site{ID: "customer", Domain: "customer.example", Root: defaultSiteRoot("customer.example"),
		AppType: "regular", PHPVersion: "8.4", RuntimeUID: 100021, RuntimeGID: 100021}
	if err := system.prepareHostingAccount(context.Background(), site, []Site{site}); err != nil {
		t.Fatal(err)
	}
	// Nginx consumes Linux-style paths even when this test runs on Windows.
	actualSocket := system.sitePHPSocket(site)
	socket := filepath.ToSlash(actualSocket)
	original := strings.ReplaceAll(system.nginxConfig(site), site.Root, filepath.ToSlash(site.Root))
	original = strings.ReplaceAll(original, actualSocket, socket)
	site.Captcha = &CaptchaPolicy{Mode: "challenge", Connections: 20}
	enabled := injectCaptchaConfig(original, site)
	guardAt := strings.Index(enabled, strings.TrimSpace(hostingAccountHostGuard(site)))
	if guardAt < 0 || strings.Index(enabled, "# BEGIN LITECP CAPTCHA") <= guardAt {
		t.Fatal("CAPTCHA was placed before the hosting account's host guard")
	}
	if got := injectCaptchaConfig(enabled, site); got != enabled {
		t.Fatal("reapplying managed CAPTCHA changed the guarded configuration")
	}
	if checked, err := protectHostingNginx(enabled, site, socket); err != nil || checked != enabled {
		t.Fatalf("guarded PHP hosting rejected managed CAPTCHA: %v", err)
	}
	for _, changed := range []string{
		strings.Replace(enabled, "proxy_pass http://127.0.0.1:9092/check;", "proxy_pass http://127.0.0.1:9093/check;", 1),
		strings.Replace(enabled, "location = /_litecp_captcha_check {", "location = /custom-check {", 1),
		strings.Replace(enabled, "location / {", "location / { proxy_pass http://127.0.0.1:9092;", 1),
	} {
		if _, err := protectHostingNginx(changed, site, socket); err == nil {
			t.Fatal("an unrecognized CAPTCHA proxy was accepted")
		}
	}
	site.Application = &ApplicationHosting{Language: "node", Version: "24", Command: "node index.js", Enabled: true, Port: 25000}
	appConfig := system.nginxConfig(site)
	if checked, err := protectHostingNginx(appConfig, site, socket); err != nil || checked != appConfig {
		t.Fatalf("managed CAPTCHA interfered with the isolated application proxy: %v", err)
	}
	site.Captcha = nil
	if _, err := protectHostingNginx(enabled, site, socket); err == nil {
		t.Fatal("CAPTCHA proxies were accepted for a website without managed CAPTCHA")
	}
	if got := injectCaptchaConfig(enabled, site); got != original {
		t.Fatal("removing managed CAPTCHA changed the original guarded PHP configuration")
	}
}
