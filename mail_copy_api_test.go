package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestMailCopyAPI(t *testing.T) {
	app := apiTestApp(t)
	box := Mailbox{ID: "inbox", Domain: "example.com", Address: "sales@example.com", QuotaMB: 300, PasswordHash: lockedMailboxPasswordHash}
	app.store.cfg.MailDomains = []MailDomain{{ID: "domain", Domain: box.Domain}}
	app.store.cfg.Mailboxes = []Mailbox{box}
	handler := app.routes()
	request := func(method, path, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "https://panel.example.com"+path, strings.NewReader(body))
		req.Header.Set("Origin", "https://panel.example.com")
		req.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s %s returned %d, want %d: %s", method, path, body, w.Code, want, w.Body)
		}
		return w.Body.Bytes()
	}
	const aliases = "/api/mail/aliases"
	const mailbox = "/api/mail/mailboxes/inbox"
	request("POST", aliases, `{"source":"sales@example.com","destination":"owner@example.net"}`, 409)
	request("POST", aliases, `{"source":"missing@example.com","destination":"owner@example.net","keepCopy":true}`, 400)
	request("POST", aliases, `{"source":"*@example.com","destination":"owner@example.net","keepCopy":true}`, 400)
	request("POST", aliases, `{"source":"sales@example.com","destination":"Sales@example.com","keepCopy":true}`, 400)
	request("POST", aliases, `{"source":"orders@example.com","destination":"sales@example.com"}`, 201)

	const create = `{"source":"Sales@example.com","destination":"owner@example.net","keepCopy":true}`
	var forward MailAlias
	if err := json.Unmarshal(request("POST", aliases, create, 201), &forward); err != nil {
		t.Fatal(err)
	}
	if forward.ID == "" || !forward.KeepCopy || forward.Source != box.Address || forward.Destination != "owner@example.net" {
		t.Fatalf("unexpected mailbox forward: %+v", forward)
	}
	request("POST", aliases, create, 409)
	path := aliases + "/" + forward.ID
	request("PUT", path, `{"source":"sales@example.com","destination":"new@example.net","keepCopy":true}`, 200)
	request("PUT", path, `{"source":"sales@example.com","destination":"new@example.net","keepCopy":false}`, 409)
	request("PUT", path, `{"source":"sales@example.com","destination":"orders@example.com","keepCopy":true}`, 400)
	request("DELETE", mailbox, "", 409)

	reopened, err := OpenStore(filepath.Dir(app.store.path))
	if err != nil {
		t.Fatal(err)
	}
	saved := reopened.MailAliasByID(forward.ID)
	if saved == nil || !saved.KeepCopy || saved.Source != box.Address || saved.Destination != "new@example.net" {
		t.Fatal("rejected changes must preserve the last saved copy rule")
	}
	request("DELETE", path, "", 200)
	if got := app.store.MailboxByID(box.ID); got == nil || *got != box {
		t.Fatal("deleting a copy rule must leave the mailbox unchanged")
	}
	if got := app.store.PublicState().MailAliases; len(got) != 1 || got[0].KeepCopy || got[0].Source != "orders@example.com" {
		t.Fatal("only the independent exact forward should remain")
	}
	request("DELETE", mailbox, "", 200)
}
