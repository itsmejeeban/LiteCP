package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func coturnFixture() coturnConfig {
	return coturnConfig{Hostname: "turn.example.test", Realm: "example.test", ListenIP: "10.0.0.10", PublicIP: "8.8.8.8", Port: 3478, TLSPort: 5349, RelayMin: 49152, RelayMax: 49999}
}

func TestCoturnDisabledByDefault(t *testing.T) {
	for _, system := range []OSInfo{{ID: "ubuntu", Version: "22.04"}, {ID: "ubuntu", Version: "24.04"}, {ID: "almalinux", Version: "8.9"}, {ID: "almalinux", Version: "9.4"}, {ID: "almalinux", Version: "10.1"}} {
		s := &System{os: system}
		if !s.supportsCoturn() {
			t.Fatal(system)
		}
		s.demo = true
		if s.supportsCoturn() {
			t.Fatal("demo server allowed")
		}
	}
	if (&System{os: OSInfo{ID: "unknown"}}).supportsCoturn() {
		t.Fatal("unknown distro")
	}
	dir := t.TempDir()
	if c, e := readCoturnConfig(dir); e != nil || c != nil {
		t.Fatal(c, e)
	}
	info := coturnStatus(context.Background(), nil, "", false, true)
	if info["installed"] != false || info["running"] != false || info["enabled"] != false || info["firewall"] != false || info["managed"] != false || info["config"] != nil {
		t.Fatal(info)
	}
	for _, f := range []string{"scripts/install.sh", "scripts/bootstrap-install.sh"} {
		data, err := os.ReadFile(f)
		if err != nil || strings.Contains(string(data), "coturn") {
			t.Fatal("Coturn must remain opt-in", f)
		}
	}
}

func TestCoturnOnlySignedInOwner(t *testing.T) {
	a := apiTestApp(t)
	a.sessions["limited"] = session{OperatorID: "operator", Expires: time.Now().Add(time.Hour)}
	a.sessions["hosting"] = session{HostingAccountID: "tenant", Expires: time.Now().Add(time.Hour)}
	for _, tc := range []struct {
		scheme, cookie, origin, method string
		code                           int
	}{
		{"https", "", "", "GET", 403}, {"https", "hosting", "", "POST", 403}, {"https", "limited", "", "GET", 403},
		{"http", "test-session", "", "GET", 403}, {"https", "test-session", "https://other.example", "POST", 403},
		{"https", "test-session", "", "DELETE", 405}, {"https", "test-session", "", "GET", 200}, {"https", "test-session", "", "POST", 409},
	} {
		r := httptest.NewRequest(tc.method, tc.scheme+"://panel.example/api/coturn", strings.NewReader(`{"action":"secret"}`))
		r.AddCookie(&http.Cookie{Name: "litecp_session", Value: tc.cookie})
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		a.coturnAPI(w, r)
		if w.Code != tc.code || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("%+v: %d", tc, w.Code)
		}
	}
	if !brokerAllowedOperations["/api/coturn"] {
		t.Fatal("broker route missing")
	}
}

func TestCoturnValidation(t *testing.T) {
	c := coturnFixture()
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*coturnConfig){
		func(c *coturnConfig) { c.Hostname = "../etc" }, func(c *coturnConfig) { c.Realm += "\nno-auth" },
		func(c *coturnConfig) { c.ListenIP = "0.0.0.0" }, func(c *coturnConfig) { c.PublicIP = "169.254.169.254" },
		func(c *coturnConfig) { c.PublicIP = "100.64.3.2" }, func(c *coturnConfig) { c.PublicIP = "::ffff:8.8.8.8" },
		func(c *coturnConfig) { c.Port = c.TLSPort }, func(c *coturnConfig) { c.TLSPort = c.RelayMin },
		func(c *coturnConfig) { c.RelayMax = c.RelayMin + 14 }, func(c *coturnConfig) { c.RelayMax = -5 },
		func(c *coturnConfig) { c.RelayMin = 2048 }, func(c *coturnConfig) { c.Port = 22 }, func(c *coturnConfig) { c.FirewallZone = "public" },
	} {
		bad := c
		mutate(&bad)
		if (coturnRequest{Action: "install", Config: &bad}).validate() == nil {
			t.Fatal("accepted", bad)
		}
	}
	for _, v := range []coturnRequest{{Action: "install"}, {Action: "shell"}, {Action: "test", Config: &c}, {Action: "enable", ApproveFirewall: true}} {
		if v.validate() == nil {
			t.Fatal(v)
		}
	}
	if coturnPortConflict(c, "tcp LISTEN 0 100 0.0.0.0:3478 0.0.0.0:* users:((other,pid=25,fd=3))", "5") == nil {
		t.Fatal("missed conflicting port")
	}
	if coturnPortConflict(c, "udp UNCONN 0 0 *:49153 *:* users:((coturn,pid=5,fd=2))", "5") != nil {
		t.Fatal("blocked own socket")
	}
}

func TestCoturnScopedFirewallApproval(t *testing.T) {
	c := coturnFixture()
	req := coturnRequest{Action: "install", Config: &c}
	if o, n, e := coturnFirewallPlan(req, nil); o != nil || n != nil || e != nil {
		t.Fatal("unexpected firewall change")
	}
	req.ApproveFirewall = true
	if o, n, e := coturnFirewallPlan(req, nil); o != nil || n != &c || e != nil {
		t.Fatal("missing approved rules")
	}
	previous := c
	previous.FirewallZone = "public"
	req.Action = "configure"
	req.ApproveFirewall = false
	c.Port++
	if _, _, e := coturnFirewallPlan(req, &previous); e == nil {
		t.Fatal("missing approval")
	}
	c.Port--
	if o, n, e := coturnFirewallPlan(req, &previous); o != nil || n != nil || e != nil || c.FirewallZone != "public" {
		t.Fatal("lost managed state")
	}
	for _, action := range []string{"start", "stop", "enable", "disable", "update"} {
		if o, n, e := coturnFirewallPlan(coturnRequest{Action: action}, &previous); o != nil || n != nil || e != nil {
			t.Fatal(action)
		}
	}
	if o, n, e := coturnFirewallPlan(coturnRequest{Action: "uninstall"}, &previous); o != &previous || n != nil || e != nil {
		t.Fatal("wrong removal")
	}
}

func TestCoturnSecretAndURLs(t *testing.T) {
	c := coturnFixture()
	key, err := randomToken(32)
	if err != nil {
		t.Fatal(err)
	}
	conf, err := c.render(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\nuse-auth-secret\n", "external-ip=" + c.PublicIP + "/" + c.ListenIP, "static-auth-secret=" + key, "no-multicast-peers", "no-tcp-relay", "denied-peer-ip=169.254.", "cert=/run/litecp-coturn/fullchain.pem", "pkey=/run/litecp-coturn/privkey.pem"} {
		if !strings.Contains(conf, want) {
			t.Fatal("missing Coturn directive")
		}
	}
	if strings.Contains(conf, "\nno-auth") || strings.Contains(conf, "allow-loopback-peers") {
		t.Fatal("unsafe relay")
	}
	if _, err := c.render(key + "\nno-auth"); err == nil {
		t.Fatal("unsafe secret")
	}
	expires := time.Now().Add(time.Hour)
	username, pw, err := coturnCredentials(key, expires)
	if err != nil || !strings.HasPrefix(username, strconv.FormatInt(expires.Unix(), 10)+":") {
		t.Fatal("expiry")
	}
	mac := hmac.New(sha1.New, []byte(key))
	mac.Write([]byte(username))
	if pw != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatal("TURN REST credentials")
	}
	urls := strings.Join(c.urls(), " ")
	if !strings.Contains(urls, "turns:turn.example.test:5349?transport=tcp") || !strings.Contains(urls, "turn:turn.example.test:3478?transport=udp") {
		t.Fatal(urls)
	}
	data, _ := json.Marshal(c)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if saved, e := readCoturnConfig(dir); e != nil || *saved != c {
		t.Fatal(e)
	}
	logs := coturnLogs("service started\nstatic-auth-secret=" + key + "\n" + key + "\npassword=private\nservice stopped")
	if strings.Contains(string(data)+urls+strings.Join(logs, " "), key) || len(logs) != 2 {
		t.Fatal("leaked secret")
	}
}

func TestCoturnStats(t *testing.T) {
	stats := coturnStats(coturnFixture(), "IPIngressBytes=4000\nIPEgressBytes=5000",
		"UNCONN 0 0 10.0.0.10:49300 0.0.0.0:* users:((turnserver,pid=23,fd=8))\nUNCONN 0 0 10.0.0.10:49301 0.0.0.0:* users:((other,pid=123,fd=2))", "23")
	if stats["connections"] != 1 || stats["received"] != 4000 || stats["sent"] != 5000 {
		t.Fatal(stats)
	}
	if len(coturnStats(coturnFixture(), "IPIngressBytes=18446744073709551615\nIPEgressBytes=[not set]", "", "")) != 0 {
		t.Fatal("unavailable counters should not look real")
	}
}
