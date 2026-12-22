package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func websiteBackupMailTestApp(t *testing.T, domains ...string) *App {
	t.Helper()
	data := t.TempDir()
	store, err := OpenStore(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSettings(func(settings *Settings) { settings.EmailHostingEnabled = true }); err != nil {
		t.Fatal(err)
	}
	for _, domain := range domains {
		if err := store.AddMailDomain(MailDomain{ID: migrationServiceID("backup-mail-test", "domain", domain), Domain: domain, DKIMSelector: "default"}); err != nil {
			t.Fatal(err)
		}
	}
	return &App{store: store, system: &System{dataDir: data, demo: true}}
}

func websiteBackupMailTestPut(t *testing.T, root, name, content string) {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestWebsiteBackupMailExactDomainAndRestore(t *testing.T) {
	ctx := context.Background()
	const domain = "example.test"
	const subdomain = "blog.example.test"
	site := Site{ID: "site", Domain: domain}
	source := websiteBackupMailTestApp(t, domain, subdomain)
	for _, item := range []Mailbox{
		{ID: "primary", Domain: domain, Address: "info@example.test", QuotaMB: 640, PasswordHash: "do-not-export"},
		{ID: "empty", Domain: domain, Address: "empty@example.test", QuotaMB: 100, PasswordHash: "do-not-export"},
		{ID: "subdomain", Domain: subdomain, Address: "info@blog.example.test", QuotaMB: 640, PasswordHash: "do-not-export"},
	} {
		if err := source.store.AddMailbox(item); err != nil {
			t.Fatal(err)
		}
	}

	for name, content := range map[string]string{
		"example.test/info/Maildir/cur/message%":         "message",
		"example.test/info/Maildir/.Archive/new/archive": "archive",
		"example.test/info/Maildir/dovecot-keywords":     "0 custom\n",
		"example.test/info/Maildir/dovecot.index":        "internal",
		"example.test/info/Maildir/tmp/upload":           "temporary",
		"example.test/orphan/Maildir/cur/private":        "not registered",
		"blog.example.test/info/Maildir/cur/private":     "subdomain",
	} {
		websiteBackupMailTestPut(t, source.system.migrationMailRoot(), name, content)
	}
	component := filepath.Join(t.TempDir(), "mail")
	created, err := source.captureWebsiteBackupMail(ctx, site, component)
	if !created || err != nil {
		t.Fatalf("capture = %v, %v", created, err)
	}
	metadata, err := os.ReadFile(filepath.Join(component, "mail.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(metadata), "do-not-export") || strings.Contains(string(metadata), subdomain) || strings.Contains(string(metadata), "passwordHash") {
		t.Fatalf("backup contains unrelated or sensitive account metadata: %s", metadata)
	}
	for _, unwanted := range []string{"mailboxes/orphan", "mailboxes/info/dovecot.index", "mailboxes/info/tmp"} {
		if _, err := os.Lstat(filepath.Join(component, filepath.FromSlash(unwanted))); !os.IsNotExist(err) {
			t.Fatalf("unexpected capture path %s: %v", unwanted, err)
		}
	}
	list, err := source.inspectWebsiteBackupMail(ctx, site, component)
	if err != nil || strings.Join(list, ",") != "empty@example.test,info@example.test" {
		t.Fatalf("inspect = %v, %v", list, err)
	}

	target := websiteBackupMailTestApp(t)
	if _, err := target.inspectWebsiteBackupMail(ctx, Site{ID: "another-site", Domain: subdomain}, component); err == nil {
		t.Fatal("a mailbox component was accepted for another domain")
	}
	if err := target.restoreWebsiteBackupMail(ctx, site, component); err != nil {
		t.Fatal(err)
	}
	_, restored, _ := target.store.MailConfig()
	if len(restored) != 2 {
		t.Fatalf("restored mailboxes = %+v", restored)
	}
	for _, mailbox := range restored {
		if mailbox.Domain != domain || mailbox.PasswordHash != lockedMailboxPasswordHash {
			t.Fatal("restored mailbox was not scoped and locked until password reset")
		}
	}
	dir := target.system.migrationMailRoot()
	message := "example.test/info/Maildir/cur/message%"
	for name, expected := range map[string]string{
		message: "message", "example.test/info/Maildir/.Archive/new/archive": "archive",
	} {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || string(data) != expected {
			t.Fatalf("restore %s = %q, %v", name, data, err)
		}
	}
	websiteBackupMailTestPut(t, dir, message, "updated afterwards")
	if err := target.restoreWebsiteBackupMail(ctx, site, component); err != nil {
		t.Fatalf("retry of existing restore: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(message)))
	if err != nil || string(data) != "updated afterwards" {
		t.Fatal("the retry overwrote new live mail")
	}

	conflict := websiteBackupMailTestApp(t, domain)
	websiteBackupMailTestPut(t, conflict.system.migrationMailRoot(), message, "existing mailbox")
	if err := conflict.restoreWebsiteBackupMail(ctx, site, component); err == nil {
		t.Fatal("restore accepted independently existing mailbox storage")
	}
}

func TestWebsiteBackupMailEscapesMaildirFlags(t *testing.T) {
	const flags = "1700000000.message%:2,RS"
	escaped, err := websiteMailBackupName(flags, false)
	if err != nil || escaped != "1700000000.message%25%3A2,RS" {
		t.Fatalf("encoded Maildir flags = %s, %v", escaped, err)
	}
	decoded, err := websiteMailBackupName(escaped, true)
	if err != nil || decoded != flags {
		t.Fatalf("decoded Maildir flags = %s, %v", decoded, err)
	}
	for _, unsafe := range []string{"..", "%2Foutside", "message%3a2,S", "invalid%"} {
		if _, err := websiteMailBackupName(unsafe, true); err == nil {
			t.Errorf("accepted unsafe or noncanonical archive member %s", unsafe)
		}
	}
}

func TestWebsiteBackupMailRejectsLinkedMessages(t *testing.T) {
	const domain = "example.test"
	app := websiteBackupMailTestApp(t, domain)
	if err := app.store.AddMailbox(Mailbox{ID: "mail", Domain: domain, Address: "info@example.test", QuotaMB: 100}); err != nil {
		t.Fatal(err)
	}
	cur := filepath.Join(app.system.migrationMailRoot(), domain, "info", "Maildir", "cur")
	if err := os.MkdirAll(cur, 0700); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	websiteBackupMailTestPut(t, other, "message", "private")
	if err := os.Symlink(filepath.Join(other, "message"), filepath.Join(cur, "message")); err != nil {
		t.Skipf("cannot create symbolic link fixture: %v", err)
	}
	component := filepath.Join(t.TempDir(), "mail")
	if ok, err := app.captureWebsiteBackupMail(context.Background(), Site{ID: "site", Domain: domain}, component); err == nil || ok {
		t.Fatal("backup accepted a message link outside the mailbox")
	}
}
