package main

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Model Coturn's range order on Linux: AF_INET precedes AF_INET6 and
// an unspecified endpoint skips its comparison, even across families.
func deniedByCoturn(t *testing.T, config, peer string) bool {
	t.Helper()
	ip := netip.MustParseAddr(peer)
	if ip.IsUnspecified() {
		return true
	}
	for _, line := range strings.Split(config, "\n") {
		interval, ok := strings.CutPrefix(line, "denied-peer-ip=")
		if !ok {
			continue
		}
		low, high, ok := strings.Cut(interval, "-")
		if !ok {
			t.Fatal("malformed deny range")
		}
		start, end := netip.MustParseAddr(low), netip.MustParseAddr(high)
		if (start.IsUnspecified() || start.Compare(ip) <= 0) && (end.IsUnspecified() || end.Compare(ip) >= 0) {
			return true
		}
	}
	return false
}

func TestCoturnPeerPolicy(t *testing.T) {
	conf, err := coturnFixture().render(strings.Repeat("a", 43))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(conf, "denied-peer-ip=") != 11 || strings.Contains(conf, "denied-peer-ip=::-") {
		t.Fatal("invalid deny policy")
	}
	old := strings.Replace(conf, "denied-peer-ip=::1-", "denied-peer-ip=::-", 1)
	for _, ip := range []string{"8.8.8.8", "1.1.1.1", "9.9.9.9", "100.128.0.1", "172.32.0.1", "198.20.0.1"} {
		if !deniedByCoturn(t, old, ip) || deniedByCoturn(t, conf, ip) {
			t.Errorf("public peer %s should work only after repair", ip)
		}
	}
	for _, ip := range []string{
		"0.0.0.0", "0.255.255.255", "10.0.0.0", "10.255.255.255", "100.64.0.0", "100.127.255.255",
		"127.0.0.0", "127.0.0.1", "127.255.255.255", "169.254.0.0", "169.254.169.254", "169.254.255.255",
		"172.16.0.0", "172.31.255.255", "192.0.0.0", "192.0.0.255", "192.168.0.0", "192.168.255.255",
		"198.18.0.0", "198.19.255.255", "224.0.0.0", "239.255.255.255", "255.255.255.255",
		"::", "::1", "::ffff:192.168.0.1", "2001:db8::1", "fd12::1", "fe80::2", "ff02::1", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff",
	} {
		if !deniedByCoturn(t, conf, ip) {
			t.Errorf("restricted peer %s allowed", ip)
		}
	}
}

func TestCoturnUpgradeRecognizesOnlyManagedFiles(t *testing.T) {
	cfg := coturnFixture()
	cfg.FirewallZone = "public"
	secret := strings.Repeat("a", 43)
	conf, err := cfg.render(secret)
	if err != nil {
		t.Fatal(err)
	}
	legacy := strings.Replace(conf, "\nno-tcp-relay", "\nno-dtls\nno-cli\nno-tcp-relay", 1)
	original := strings.Replace(legacy, "\ndenied-peer-ip=::1-", "\ndenied-peer-ip=::-", 1)
	for _, valid := range []string{original, legacy, conf, strings.Replace(legacy, "no-cli\n", "", 1), strings.Replace(legacy, "no-dtls\n", "", 1)} {
		if !matchesManagedCoturn(valid, conf) {
			t.Fatal("did not recognize managed configuration")
		}
	}
	for _, invalid := range []string{original + "no-auth\n", strings.Replace(conf, "use-auth-secret", "no-auth", 1),
		strings.Replace(original, "127.0.0.0", "126.0.0.0", 1), strings.Replace(original, "3478", "3479", 1),
		strings.Replace(original, "no-cli\n", "", 1), strings.Replace(original, "no-cli\n", "cli\n", 1)} {
		if matchesManagedCoturn(invalid, conf) {
			t.Fatal("accepted edited configuration")
		}
	}
	dir := t.TempDir()
	if err := stageCoturn(dir, &cfg, secret); err != nil {
		t.Fatal(err)
	}
	saved, err := readCoturnConfig(dir)
	if err != nil || *saved != cfg {
		t.Fatal("settings changed")
	}
	path := filepath.Join(dir, "turnserver.conf")
	out, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(out, []byte(conf)) {
		t.Fatal("staged config mismatch")
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(path, []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
		key, data, err := readManagedCoturn(dir, cfg)
		if err != nil || key != secret || string(data) != original {
			t.Fatal("lost previous credentials or rollback data")
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := readCoturnSecret(dir, cfg); err == nil {
			t.Fatal("accepted exposed configuration")
		}
	}
}

func TestCoturnUpgradeInstallerHook(t *testing.T) {
	data, err := os.ReadFile("scripts/install-privilege-services.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	if !strings.Contains(script, "$candidate\" repair-coturn") || !strings.Contains(script, "/next-litecp") ||
		strings.Index(script, "repair-coturn") < strings.Index(script, "[[ $prepare_only == 0 ]] || exit 0") {
		t.Fatal("repair must run in the candidate installation phase")
	}
}

func TestCoturnListenerOwnershipAndReport(t *testing.T) {
	cfg := coturnFixture()
	rows := "udp UNCONN 0 0 10.0.0.10:3478 0.0.0.0:* users:((\"turnserver\",pid=17,fd=1))\n" +
		"tcp LISTEN 0 128 10.0.0.10:3478 0.0.0.0:* users:((\"turnserver\",pid=117,fd=2))\n" +
		"tcp LISTEN 0 128 10.0.0.10:5349 0.0.0.0:* users:((\"turnserver\",pid=17,fd=3))\n"
	if udp, tcp, tls := ownedCoturnListeners(cfg, rows, "17"); !udp || tcp || !tls {
		t.Fatal("wrong listener ownership")
	}
	if udp, _, _ := ownedCoturnListeners(cfg, rows+"udp UNCONN 0 0 10.0.0.10:3478 0.0.0.0:* users:((\"other\",pid=99,fd=1))", "17"); udp {
		t.Fatal("trusted shared port")
	}
	checks := newCoturnReport()
	for i := range checks {
		checks.pass(i, "ok")
	}
	if coturnTestResult(checks)["passed"] != true {
		t.Fatal("successful checks flagged")
	}
	checks.fail(checkPermissions, "denied")
	if coturnTestResult(checks)["passed"] != false {
		t.Fatal("failure not audited")
	}
}
