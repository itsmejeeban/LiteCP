package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHostingTechnologyStackReportsScopedConfiguration(t *testing.T) {
	system := &System{demo: true}
	site := Site{
		Domain: "customer.example", AppType: "wordpress", AppVersion: "6.9", PHPVersion: "8.4", SSL: true,
		Root:  "/private/website",
		Redis: &WebsiteRedis{Enabled: true, MemoryMiB: 64},
		DNSZone: &WebsiteDNSZone{
			Domain: "customer.example", Records: []WebsiteDNSRecord{{Type: "TXT", Value: "private-dns-value"}},
		},
		WAFMode: "block",
		Captcha: &CaptchaPolicy{Mode: "challenge", Exclusions: []string{"/private/exclusion"}},
	}
	stack := system.hostingTechnologyStack(site, 2)
	rows := map[string]string{}
	for _, entry := range stack {
		rows[entry.Label] = entry.Value
	}
	for label, expected := range map[string]string{
		"Web server": "Nginx", "Website application": "WordPress 6.9", "Runtime": "PHP 8.4",
		"Database": "MySQL · 2 databases", "Redis cache": "Enabled · 64 MiB limit",
		"DNS": "Managed zone · 1 record", "HTTPS": "Certificate configured",
		"Web application firewall": "Blocking", "CAPTCHA": "Challenge",
	} {
		if actual := rows[label]; actual != expected {
			t.Errorf("%s = %q, want %q", label, actual, expected)
		}
	}
	body, err := json.Marshal(stack)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{site.Root, site.DNSZone.Records[0].Value, site.Captcha.Exclusions[0]} {
		if strings.Contains(string(body), private) {
			t.Errorf("private configuration appeared in the technology stack")
		}
	}
}

func TestHostingTechnologyRuntimeReportsApplicationState(t *testing.T) {
	system := &System{demo: true}
	site := Site{
		AppType: "regular", PHPVersion: "8.3",
		Application: &ApplicationHosting{Language: "node", Version: "24", Enabled: true, Command: "private-startup-command"},
	}
	for _, test := range []struct {
		enabled, stopped bool
		want             string
	}{
		{true, false, "Node.js 24 · Enabled"},
		{true, true, "Node.js 24 · Stopped"},
		{false, false, "Node.js 24 · Disabled"},
	} {
		site.Application.Enabled, site.Application.Stopped = test.enabled, test.stopped
		if got := hostingTechnologyRuntime(site); got != test.want {
			t.Errorf("runtime = %q, want %q", got, test.want)
		}
	}
	body, err := json.Marshal(system.hostingTechnologyStack(site, 0))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), site.Application.Command) {
		t.Fatal("private startup command appeared in the technology stack")
	}
}
