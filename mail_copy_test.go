package main

import (
	"errors"
	"testing"
)

func TestMailboxForwardLocalAndRemoteRecipients(t *testing.T) {
	domains := []MailDomain{{Domain: "example.com"}, {Domain: "other.test"}}
	boxes := []Mailbox{
		{Address: "sales@example.com", Domain: "example.com"},
		{Address: "billing@example.com", Domain: "example.com"},
		{Address: "sales@other.test", Domain: "other.test"},
	}
	copyRule := MailAlias{Source: "sales@example.com", Destination: "Owner+sales@outside.test", KeepCopy: true}
	catchAll := MailAlias{Source: "*@example.com", Destination: "unmatched@outside.test"}
	ordinary := MailAlias{Source: "help@example.com", Destination: "billing@example.com"}
	const sales = "sales@example.com sales@example.com, Owner+sales@outside.test\n"
	const fallback = "@example.com unmatched@outside.test\n"
	const billing = "billing@example.com billing@example.com\n"
	const help = "help@example.com billing@example.com\n"

	for _, test := range []struct {
		name    string
		aliases []MailAlias
		want    string
	}{
		{"standalone", []MailAlias{copyRule}, sales},
		{"with catch-all", []MailAlias{copyRule, catchAll, ordinary}, fallback + billing + help + sales},
		{"removed with catch-all", []MailAlias{ordinary, catchAll}, fallback + billing + help + "sales@example.com sales@example.com\n"},
		{"removed without catch-all", nil, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := postfixAliasMap(domains, boxes, test.aliases)
			if err != nil || got != test.want {
				t.Fatalf("got %q, %v, want %q", got, err, test.want)
			}
		})
	}
}

func TestMailboxForwardRouteSafety(t *testing.T) {
	domains := []MailDomain{{Domain: "example.com"}, {Domain: "other.test"}}
	boxes := []Mailbox{
		{Address: "sales@example.com", Domain: "example.com"},
		{Address: "info@other.test", Domain: "other.test"},
	}
	sales := MailAlias{Source: "sales@example.com", Destination: "info@other.test", KeepCopy: true}
	info := MailAlias{Source: "info@other.test", Destination: "owner@external.test", KeepCopy: true}
	if _, err := postfixAliasMap(domains, boxes, []MailAlias{sales, info}); err != nil {
		t.Fatalf("rejected valid copy chain: %v", err)
	}
	info.Destination = "SALES@example.com"
	if _, err := postfixAliasMap(domains, boxes, []MailAlias{sales, info}); !errors.Is(err, errMailboxCopyLoop) {
		t.Fatalf("expected cross-domain forwarding loop, got %v", err)
	}
	sales.Destination = "unknown@example.com"
	fallback := MailAlias{Source: "*@example.com", Destination: "sales@example.com"}
	if _, err := postfixAliasMap(domains, boxes, []MailAlias{sales, fallback}); !errors.Is(err, errCatchAllLoop) {
		t.Fatalf("expected catch-all loop, got %v", err)
	}
	if _, err := postfixAliasMap(domains, nil, []MailAlias{sales}); !errors.Is(err, errMailboxCopySource) {
		t.Fatalf("accepted a copy rule after losing its source mailbox: %v", err)
	}
	if _, err := postfixAliasMap(domains[1:], boxes, []MailAlias{sales}); !errors.Is(err, errMailboxCopySource) {
		t.Fatalf("accepted a copy rule on an unhosted domain: %v", err)
	}
}
