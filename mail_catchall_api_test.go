package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestMailCatchAllAPI(t *testing.T) {
	app := apiTestApp(t)
	app.store.cfg.MailDomains = []MailDomain{{ID: "domain", Domain: "example.com"}}
	app.store.cfg.Mailboxes = []Mailbox{{ID: "inbox", Domain: "example.com", Address: "inbox@example.com", PasswordHash: lockedMailboxPasswordHash}}
	handler := app.routes()
	request := func(method, path, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "https://panel.example.com"+path, strings.NewReader(body))
		req.Header.Set("Origin", "https://panel.example.com")
		req.AddCookie(&http.Cookie{Name: "litecp_session", Value: "test-session"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, want, w.Body)
		}
		return w.Body.Bytes()
	}

	const aliases = "/api/mail/aliases"
	for _, body := range []string{
		`{"source":"*@unhosted.example.com","destination":"inbox@example.com"}`,
		`{"source":"sales*@example.com","destination":"inbox@example.com"}`,
		`{"source":"sales@example.com","destination":"*@example.com"}`,
		`{"source":"*@example.com","destination":"missing@example.com"}`,
	} {
		request("POST", aliases, body, 400)
	}
	request("POST", aliases, `{"source":"sales@example.com","destination":"inbox@example.com"}`, 201)
	const create = `{"source":" *@EXAMPLE.COM ","destination":"owner@external.example.com"}`
	var wildcard MailAlias
	if err := json.Unmarshal(request("POST", aliases, create, 201), &wildcard); err != nil {
		t.Fatal(err)
	}
	if wildcard.ID == "" || wildcard.Source != "*@example.com" || wildcard.Destination != "owner@external.example.com" {
		t.Fatalf("unexpected catch-all response: %+v", wildcard)
	}
	request("POST", aliases, create, 409)
	path := aliases + "/" + wildcard.ID
	request("PUT", path, `{"source":"*@example.com","destination":"inbox@example.com"}`, 200)
	request("PUT", path, `{"source":"*@example.com","destination":"missing@example.com"}`, 400)
	request("DELETE", "/api/mail/mailboxes/inbox", "", 400)

	reopened, err := OpenStore(filepath.Dir(app.store.path))
	if err != nil {
		t.Fatal(err)
	}
	saved := reopened.MailAliasByID(wildcard.ID)
	if saved == nil || saved.Source != "*@example.com" || saved.Destination != "inbox@example.com" || reopened.MailboxByID("inbox") == nil {
		t.Fatal("rejected changes must preserve the saved catch-all and its mailbox")
	}
	if got := reopened.PublicState().MailAliases; len(got) != 2 {
		t.Fatalf("expected only the two configured forwards, got %+v", got)
	}
	request("DELETE", path, "", 200)
	if got := app.store.PublicState().MailAliases; len(got) != 1 || got[0].Source != "sales@example.com" || got[0].Destination != "inbox@example.com" {
		t.Fatalf("removing the catch-all changed exact forwarding: %+v", got)
	}
}
