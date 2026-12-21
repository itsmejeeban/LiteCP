package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHostnameAddressPreservesUnrelatedHosts(t *testing.T) {
	input := "# system hosts\n127.0.0.1 localhost htws.hostingtom.org htws # local\n::1 localhost6 htws.hostingtom.org htws\n192.0.2.8 other.example other\n"
	output, err := hostnameAddressContent([]byte(input), "htws.hostingtom.org", "95.217.167.243")
	if err != nil {
		t.Fatal(err)
	}
	text := string(output)
	for _, expected := range []string{"# system hosts", "127.0.0.1\tlocalhost # local", "::1\tlocalhost6", "192.0.2.8 other.example other", "95.217.167.243\thtws.hostingtom.org htws"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("Missing preserved or updated entry %q", expected)
		}
	}
	addresses := hostnameAddressEntries(output, "htws.hostingtom.org")
	if len(addresses) != 1 || addresses[0] != "95.217.167.243" {
		t.Fatal("Conflicting hostname mapping retained", addresses)
	}
	second, err := hostnameAddressContent(output, "htws.hostingtom.org", "95.217.167.243")
	if err != nil || len(hostnameAddressEntries(second, "htws.hostingtom.org")) != 1 {
		t.Fatal("Repeat save duplicated mappings")
	}
}

func TestHostnameAddressRejectsUnsafeInput(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1", "0.0.0.0", "169.254.1.1", "224.1.1.1", "bad", "1.2.3.4\nattacker"} {
		if _, err := hostnameAddressContent(nil, "htws.example.com", ip); err == nil {
			t.Fatalf("Unsafe IP accepted %q", ip)
		}
	}
	if _, err := hostnameAddressContent(nil, "bad\nhost", "192.0.2.1"); err == nil {
		t.Fatal("Unsafe hostname accepted")
	}
	output, err := hostnameAddressContent(nil, "htws.example.com", "2001:db8::1")
	if err != nil || !strings.Contains(string(output), "2001:db8::1") {
		t.Fatal("IPv6 address rejected", err)
	}
}

func TestHostnameAddressTaskUsesSystemdJournal(t *testing.T) {
	const dataDir = "/var/lib/litecp-test"
	const hostname = "panel.example.com"
	const address = "2001:db8::1"
	taskErr := errors.New("host task failed")
	run := func(_ context.Context, timeout time.Duration, command string, args ...string) (string, error) {
		if command != "systemd-run" || timeout != 30*time.Second || slices.Contains(args, "--pipe") {
			t.Fatalf("unexpected hostname task runner: %s %v (timeout %s)", command, args, timeout)
		}
		for _, option := range []string{
			"--wait", "--collect", "--unit=litecp-hostname-address.service",
			"--property=StandardInput=null", "--property=StandardOutput=journal", "--property=StandardError=journal",
			"--setenv=LITECP_DATA_DIR=" + dataDir,
		} {
			if !slices.Contains(args, option) {
				t.Errorf("missing systemd option %s", option)
			}
		}
		separator := slices.Index(args, "--")
		if separator < 0 || !slices.Equal(args[separator+1:], []string{"/usr/local/bin/litecp", "host-hostname-address", hostname, address}) {
			t.Errorf("unexpected hostname task command: %v", args)
		}
		return "", taskErr
	}
	if err := runHostnameAddressTask(context.Background(), dataDir, hostname, address, run); !errors.Is(err, taskErr) {
		t.Fatalf("host task failure was not returned: %v", err)
	}
}
