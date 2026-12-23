//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstalledHostingPHPMyAdmin(t *testing.T) {
	if os.Getenv("LITECP_TEST_INSTALLED_PMA") != "1" {
		t.Skip("requires the installed phpMyAdmin and a disposable Linux server")
	}
	if os.Geteuid() != 0 {
		t.Fatal("the installed phpMyAdmin fixture requires Linux root")
	}

	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	suffix := hex.EncodeToString(random[:])
	app := apiTestApp(t)
	app.system = NewSystem(t.TempDir())
	site := Site{
		ID: "pma-site-" + suffix, Domain: "litecp-pma-" + suffix + ".test",
		AppType: "regular", PHPVersion: "8.3",
	}
	site.Root = defaultSiteRoot(site.Domain)
	site.RuntimeUID = siteRuntimeID(site.ID)
	site.RuntimeGID = site.RuntimeUID
	otherSite := Site{ID: "pma-other-site-" + suffix, Domain: "litecp-pma-other-" + suffix + ".test"}
	otherSite.Root = defaultSiteRoot(otherSite.Domain)
	otherSite.RuntimeUID = siteRuntimeID(otherSite.ID)
	otherSite.RuntimeGID = otherSite.RuntimeUID
	app.store.cfg.Sites = []Site{site, otherSite}

	createFile := func(name, content string, mode os.FileMode) {
		t.Helper()
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Remove(name); err != nil {
				t.Error(err)
			}
		})
		if _, err := io.WriteString(f, content); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	boundary := app.system.hostingBoundaryPath(site)
	if err := os.MkdirAll(filepath.Dir(boundary), 0700); err != nil {
		t.Fatal(err)
	}
	createFile(boundary, hostingBoundaryIdentity(site), 0600)
	config, enabled := app.system.nginxPaths(site.Domain)
	createFile(config, app.system.nginxConfig(site), 0644)
	if enabled != "" {
		if err := os.Symlink(config, enabled); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Remove(enabled); err != nil {
				t.Error(err)
			}
		})
	}
	createFile(app.system.phpPoolConfigPath(site), app.system.phpPoolConfig(site), 0640)
	if issue := app.hostingAccountAccessIssue(&HostingAccount{SiteID: site.ID}); issue != "" {
		t.Fatalf("installed hosting fixture did not meet runtime checks: %s", issue)
	}

	account := HostingAccount{ID: "pma-account-" + suffix, SiteID: site.ID, Enabled: true, Revision: "initial"}
	app.store.cfg.HostingAccounts = []HostingAccount{account}
	panelToken := hostingSessionPrefix + suffix
	app.sessions[panelToken] = session{Expires: time.Now().Add(time.Hour), HostingAccountID: account.ID, HostingRevision: account.Revision}

	// The foreign schema differs by one character from a literal underscore in
	// the owned schema. This also validates the grants on the real SQL server.
	prefix := "lpma" + suffix
	own := ManagedDatabase{ID: "pma-owned-" + suffix, Name: prefix + "_site", Username: prefix + "_app", SiteID: site.ID}
	foreign := ManagedDatabase{ID: "pma-foreign-" + suffix, Name: prefix + "xsite", Username: prefix + "_other", SiteID: otherSite.ID}
	app.store.cfg.Databases = []ManagedDatabase{own, foreign}
	sqlClient := firstAvailableCommand("mysql", "mariadb")
	sqlArgs := []string{"--protocol=socket", "--user=root", "--batch", "--skip-column-names"}
	runSQL := func(query string) error {
		_, err := runCommandInput(context.Background(), 10*time.Second, query, sqlClient, sqlArgs...)
		return err
	}
	createSQL := func(query, cleanup string) {
		t.Helper()
		if err := runSQL(query); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := runSQL(cleanup); err != nil {
				t.Error(err)
			}
		})
	}
	createSQL("CREATE DATABASE "+own.Name, "DROP DATABASE "+own.Name)
	createSQL("CREATE DATABASE "+foreign.Name, "DROP DATABASE "+foreign.Name)
	const marker = "hosting_pma_fixture_visible"
	if err := runSQL("CREATE TABLE " + own.Name + "." + marker + " (id INT); CREATE TABLE " + foreign.Name + ".hosting_pma_foreign_marker (id INT);"); err != nil {
		t.Fatal(err)
	}
	applicationPassword, err := randomToken(24)
	if err != nil {
		t.Fatal(err)
	}
	user := "'" + own.Username + "'@'localhost'"
	createSQL("CREATE USER "+user+" "+app.system.databaseUserIdentification(applicationPassword, false), "DROP USER "+user)
	pattern, err := managedDatabaseGrantPattern(context.Background(), sqlClient, own.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := runSQL(fmt.Sprintf("GRANT ALL PRIVILEGES ON `%s`.* TO %s", pattern, user)); err != nil {
		t.Fatal(err)
	}
	helperIdentity := sha256.Sum256([]byte(own.ID + ":" + own.Name + ":hosting"))
	helperUser := "lpma_" + hex.EncodeToString(helperIdentity[:])[:24]
	t.Cleanup(func() {
		if err := runSQL("DROP USER IF EXISTS '" + helperUser + "'@'localhost'"); err != nil {
			t.Error(err)
		}
	})

	// Use the installed PHP sign-on script and its real loopback callback.
	// The TLS front end and callback both cross the broker route transport.
	t.Setenv("LITECP_BIND", "127.0.0.1:9090")
	mux := app.routeMux()
	socket := filepath.Join(t.TempDir(), "broker.sock")
	broker, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()
	go func() {
		for {
			conn, err := broker.Accept()
			if err != nil {
				return
			}
			go serveBrokerRequest(conn, app, mux, 0)
		}
	}()
	frontend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwardBrokerRequest(w, r, mux, socket)
	})
	callbackListener, err := net.Listen("tcp", "127.0.0.1:9090")
	if err != nil {
		t.Fatal(err)
	}
	callback := &http.Server{Handler: frontend, ReadHeaderTimeout: 5 * time.Second}
	defer callback.Close()
	go func() { _ = callback.Serve(callbackListener) }()
	panel := httptest.NewTLSServer(frontend)
	defer panel.Close()
	client := panel.Client()
	client.Timeout = 45 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	browserRequest := func(method, path, id string, status int) (http.Header, string) {
		t.Helper()
		req, err := http.NewRequest(method, panel.URL+path, strings.NewReader(url.Values{"id": {id}}.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		if method == http.MethodPost {
			req.Header.Set("Origin", panel.URL)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		req.AddCookie(&http.Cookie{Name: "litecp_session", Value: panelToken})
		req.AddCookie(&http.Cookie{Name: "LiteCPSignon", Value: "stale-browser-cookie"})
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != status {
			t.Fatalf("%s %s returned HTTP %d (expected %d)", method, req.URL.Path, resp.StatusCode, status)
		}
		for _, cookie := range resp.Cookies() {
			if pmaCookie(cookie.Name) {
				t.Fatalf("%s %s leaked an upstream phpMyAdmin cookie", method, req.URL.Path)
			}
		}
		return resp.Header, string(body)
	}

	browserRequest(http.MethodGet, pmaPath+"index.php", "", http.StatusForbidden)
	browserRequest(http.MethodPost, pmaSignonPath, foreign.ID, http.StatusNotFound)
	headers, _ := browserRequest(http.MethodPost, pmaSignonPath, own.ID, http.StatusSeeOther)
	destination, err := url.Parse(headers.Get("Location"))
	if err != nil || destination.Host != "" || destination.Path != pmaPath+"index.php" || destination.Query().Get("db") != own.Name {
		t.Fatal("phpMyAdmin did not redirect to the selected database")
	}
	_, body := browserRequest(http.MethodGet, destination.String(), "", http.StatusOK)
	if !strings.Contains(body, marker) || strings.Contains(body, "hosting_pma_foreign_marker") {
		t.Fatal("the installed phpMyAdmin did not display the owned database table")
	}

	credentials, err := app.system.pmaCredentials(context.Background(), own, true)
	if err != nil {
		t.Fatal("could not check the installed hosting helper's grants")
	}
	query := func(schema, table string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, sqlClient, "--protocol=socket", "--user="+credentials.Username, "--batch", "--skip-column-names")
		command.Env = append(os.Environ(), "MYSQL_PWD="+credentials.Password)
		command.Stdin = strings.NewReader("SELECT COUNT(*) FROM " + schema + "." + table + ";")
		output, err := command.Output()
		return strings.TrimSpace(string(output)), err
	}
	if value, err := query(own.Name, marker); err != nil || value != "0" {
		t.Fatal("the scoped phpMyAdmin helper could not read its own database")
	}
	if _, err := query(foreign.Name, "hosting_pma_foreign_marker"); err == nil {
		t.Fatal("the scoped phpMyAdmin helper could read a different database")
	}

	app.store.mu.Lock()
	app.store.cfg.Databases[0].SiteID = ""
	app.store.mu.Unlock()
	browserRequest(http.MethodGet, destination.String(), "", http.StatusForbidden)
	app.store.mu.Lock()
	app.store.cfg.Databases[0].SiteID = site.ID
	app.store.mu.Unlock()
	browserRequest(http.MethodPost, "/api/logout", "", http.StatusOK)
	browserRequest(http.MethodGet, destination.String(), "", http.StatusUnauthorized)
}
