package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMailCatchAllValidation(t *testing.T) {
	const source = "*@example.com"
	const destination = "Owner+inbox@outside.test"
	if err := validateAliasAddress(source, destination); err != nil {
		t.Fatal(err)
	}
	if err := validateMailboxAddress(source, "example.com"); err == nil {
		t.Fatal("catch-all accepted as a mailbox login")
	}
	for _, value := range []string{"@example.com", "*", "**@example.com", "*sales@example.com", "sales*@example.com", "*@ example.com", "*@*.example.com", "*@example.com\n@other.test", "*@@example.com"} {
		if validateAliasAddress(value, destination) == nil {
			t.Errorf("accepted invalid source %q", value)
		}
	}
	for _, value := range []string{source, "sales*@outside.test", "user@example.com,other@example.com", "user@outside.test\n@other.test me@example.com"} {
		if validateAliasAddress(source, value) == nil {
			t.Errorf("accepted invalid destination %q", value)
		}
	}
}

func TestMailCatchAllRouting(t *testing.T) {
	domains := []MailDomain{{Domain: "example.com"}, {Domain: "sub.example.com"}}
	boxes := []Mailbox{
		{Address: "owner@example.com", Domain: "example.com"},
		{Address: "owner@sub.example.com", Domain: "sub.example.com"},
	}
	exact := MailAlias{Source: "sales@example.com", Destination: "owner@example.com"}
	fallback := MailAlias{Source: "*@example.com", Destination: "Owner+inbox@outside.test"}
	aliases := []MailAlias{exact, fallback}
	check := func(want string) {
		t.Helper()
		got, err := postfixAliasMap(domains, boxes, aliases)
		if err != nil || got != want {
			t.Fatalf("Postfix aliases = %q, %v, want %q", got, err, want)
		}
	}
	const domainRoute = "@example.com Owner+inbox@outside.test\n"
	const mailbox = "owner@example.com owner@example.com\n"
	const forward = "sales@example.com owner@example.com\n"
	check(domainRoute + mailbox + forward)
	if aliases[0] != exact || aliases[1] != fallback {
		t.Fatal("compiling aliases modified the stored forwards")
	}
	boxes = append(boxes, Mailbox{Address: "new@example.com", Domain: "example.com"})
	check(domainRoute + "new@example.com new@example.com\n" + mailbox + forward)
	boxes = boxes[:2]
	check(domainRoute + mailbox + forward)
	aliases = aliases[:1]
	check(forward)
	aliases = append(aliases, MailAlias{Source: "info@example.com", Destination: "info*tag@outside.test"})
	check("info@example.com info*tag@outside.test\n" + forward)
}

func TestMailCatchAllRouteSafety(t *testing.T) {
	domains := []MailDomain{{Domain: "one.test"}, {Domain: "two.test"}}
	first := MailAlias{Source: "*@one.test", Destination: "sales@two.test"}
	second := MailAlias{Source: "*@two.test", Destination: "nobody@ONE.test"}
	exact := MailAlias{Source: "sales@two.test", Destination: "person@outside.test"}
	if _, err := postfixAliasMap(domains, nil, []MailAlias{first, second, exact}); err != nil {
		t.Fatalf("exact forward should take precedence over the second catch-all: %v", err)
	}
	for _, aliases := range [][]MailAlias{
		{first, second},
		{first, {Source: "sales@two.test", Destination: "missing@one.test"}},
		{first, {Source: "sales@two.test", Destination: "unassigned@two.test"}, second},
	} {
		if _, err := postfixAliasMap(domains, nil, aliases); !errors.Is(err, errCatchAllLoop) {
			t.Errorf("expected a loop error for %v, got %v", aliases, err)
		}
	}
	if _, err := postfixAliasMap(domains[:1], nil, []MailAlias{second}); err == nil {
		t.Fatal("unhosted catch-all source was accepted")
	}
	if _, err := postfixAliasMap(domains, nil, []MailAlias{first, first}); err == nil {
		t.Fatal("duplicate catch-all accepted")
	}
}

// Compile only temporary tables. No changes to the running mail service.
func TestMailCatchAllPostmap(t *testing.T) {
	if _, err := exec.LookPath("postmap"); err != nil {
		t.Skip("Postfix postmap unavailable")
	}
	backends, err := exec.Command("postconf", "-m").Output()
	if err != nil {
		t.Fatal(err)
	}
	content, err := postfixAliasMap([]MailDomain{{Domain: "example.com"}},
		[]Mailbox{{Domain: "example.com", Address: "inbox@example.com"}, {Domain: "example.com", Address: "sales@example.com"}},
		[]MailAlias{
			{Source: "*@example.com", Destination: "owner@outside.test"},
			{Source: "help@example.com", Destination: "inbox@example.com"},
			{Source: "sales@example.com", Destination: "copy@outside.test", KeepCopy: true},
		})
	if err != nil {
		t.Fatal(err)
	}
	for _, backend := range strings.Fields(string(backends)) {
		if backend != "hash" && backend != "lmdb" {
			continue
		}
		t.Run(backend, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "aliases")
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			table := backend + ":" + path
			if out, err := exec.Command("postmap", table).CombinedOutput(); err != nil {
				t.Fatalf("compile: %v: %s", err, out)
			}
			for key, want := range map[string]string{
				"@example.com":      "owner@outside.test",
				"help@example.com":  "inbox@example.com",
				"inbox@example.com": "inbox@example.com",
				"sales@example.com": "sales@example.com, copy@outside.test",
			} {
				got, err := exec.Command("postmap", "-q", key, table).Output()
				if err != nil || strings.TrimSpace(string(got)) != want {
					t.Errorf("lookup %q: got %q, %v, want %q", key, got, err, want)
				}
			}
		})
	}
}
