//go:build linux

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPHPHealthTemplateApprovalAndArtifactBinding(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("executable approval requires Linux root")
	}
	if err := os.Mkdir(siteStorageBase, 0755); err == nil {
		t.Cleanup(func() { _ = os.Remove(siteStorageBase) })
	} else if !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	asset := filepath.Join(".litecp-health", "bin", "health-fixture")
	testSite := func(id string, uid int) (Site, string) {
		t.Helper()
		home, err := os.MkdirTemp(siteStorageBase, "litecp-health-*.test")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(home) })
		executable := filepath.Join(home, asset)
		if err := os.MkdirAll(filepath.Dir(executable), 0755); err != nil {
			t.Fatal(err)
		}
		return phpHealthTemplateTestSite(id, filepath.Base(home), uid), executable
	}
	source, sourceExecutable := testSite("health-source", 100071)
	destination, destinationExecutable := testSite("health-destination", 100072)
	other, otherExecutable := testSite("health-other", 100073)
	app := newPHPHealthTemplateTestApp(t, source, destination, other)
	approvedContents := []byte("root-managed executable fixture")
	writeAsset := func(path string, content []byte) {
		t.Helper()
		if err := os.WriteFile(path, content, 0755); err != nil {
			t.Fatal(err)
		}
	}
	writeAsset(sourceExecutable, approvedContents)
	writeAsset(otherExecutable, approvedContents)
	response := "fixed response fixture"
	args := []string{"fixed argument fixture", "second argument fixture"}
	input := "fixed stdin fixture"
	spec := phpHealthSpec{Executable: sourceExecutable, TimeoutSeconds: 7, Arguments: args, Input: input, ExpectedExitCode: 3, ExpectedResponse: &response}
	local := http.HandlerFunc(app.phpHealthSettings)
	catalog := http.HandlerFunc(app.phpHealthTemplates)
	registration := http.HandlerFunc(app.phpHealthTemplateRegistration)
	sourceChecks := "/api/sites/php-health?siteId=" + source.ID
	approvalBody, err := json.Marshal(map[string]any{"name": "Source check", "spec": spec})
	if err != nil {
		t.Fatal(err)
	}
	phpHealthTemplateRequest(t, local, http.MethodPut, sourceChecks, "owner", string(approvalBody), http.StatusOK)
	sourceRecords, _, err := app.system.loadPHPHealth(source.ID)
	if err != nil || len(sourceRecords) != 1 {
		t.Fatalf("source check did not persist: %v, %v", len(sourceRecords), err)
	}
	templateBody, err := json.Marshal(map[string]string{"id": sourceRecords[0].ID, "name": "Reusable approval"})
	if err != nil {
		t.Fatal(err)
	}
	phpHealthTemplateRequest(t, catalog, http.MethodPut, phpHealthTemplatesRoute+"?siteId="+source.ID, "owner", string(templateBody), http.StatusOK)
	templates, storage, err := app.system.loadPHPHealthTemplates()
	if err != nil || len(templates) != 1 {
		t.Fatalf("approved template did not persist: %v, %v", len(templates), err)
	}
	raw, err := os.ReadFile(storage)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{asset, input, args[0], response, sourceExecutable} {
		if strings.Contains(string(raw), value) {
			t.Fatal("the approved invocation is visible outside its sealed configuration")
		}
	}
	unsealed, err := app.system.DecryptSecret(templates[0].Sealed)
	if err != nil {
		t.Fatal(err)
	}
	var fixed phpHealthSpec
	if err := json.Unmarshal([]byte(unsealed), &fixed); err != nil {
		t.Fatal(err)
	}
	artifactHash := sha256.Sum256(approvedContents)
	responseHash := sha256.Sum256([]byte(response))
	if fixed.Executable != asset || fixed.Home != "" || fixed.ExecutableHash != hex.EncodeToString(artifactHash[:]) ||
		!reflect.DeepEqual(fixed.Arguments, args) || fixed.Input != input || fixed.ExpectedHash != hex.EncodeToString(responseHash[:]) ||
		fixed.TimeoutSeconds != 7 || fixed.ExpectedExitCode != 3 || fixed.ExpectedResponse != nil {
		t.Fatal("the approved template did not preserve the reviewed invocation independently of the source website")
	}

	enrollmentBody, err := json.Marshal(map[string]string{"id": templates[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	enroll := func(site Site, status int) {
		t.Helper()
		phpHealthTemplateRequest(t, registration, http.MethodPost, phpHealthRegisterRoute+"?siteId="+site.ID, site.ID, string(enrollmentBody), status)
	}
	enroll(destination, http.StatusBadRequest)
	writeAsset(destinationExecutable, []byte("different bytes"))
	enroll(destination, http.StatusBadRequest)
	if err := os.Remove(destinationExecutable); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sourceExecutable, destinationExecutable); err != nil {
		t.Fatal(err)
	}
	enroll(destination, http.StatusBadRequest)
	if err := os.Remove(destinationExecutable); err != nil {
		t.Fatal(err)
	}
	writeAsset(destinationExecutable, approvedContents)
	enroll(destination, http.StatusOK)
	enroll(other, http.StatusOK)
	enroll(destination, http.StatusConflict)
	for _, site := range []Site{destination, other} {
		records, _, err := app.system.loadPHPHealth(site.ID)
		if err != nil || len(records) != 1 || records[0].TemplateID != templates[0].ID || records[0].Sealed != "" {
			t.Fatalf("registration for %s did not retain only its approved template reference", site.ID)
		}
		writer := httptest.NewRecorder()
		payload, ok := app.phpHealthRunSpec(writer, site, records[0])
		if !ok {
			t.Fatalf("approved check for %s was not prepared for its worker: %d %s", site.ID, writer.Code, writer.Body)
		}
		var bound phpHealthSpec
		if err := json.Unmarshal(payload, &bound); err != nil {
			t.Fatal(err)
		}
		if bound.Home != siteHome(site) || bound.Executable != filepath.Join(siteHome(site), asset) ||
			bound.ExecutableHash != fixed.ExecutableHash || bound.TimeoutSeconds != fixed.TimeoutSeconds ||
			!reflect.DeepEqual(bound.Arguments, fixed.Arguments) || bound.Input != fixed.Input ||
			bound.ExpectedHash != fixed.ExpectedHash || bound.ExpectedExitCode != fixed.ExpectedExitCode {
			t.Fatalf("worker payload for %s did not bind the reviewed invocation to its own site", site.ID)
		}
	}
	writeAsset(destinationExecutable, []byte("changed after registration"))
	bound, err := app.system.phpHealthTemplateSpec(destination, templates[0])
	if err != nil || bound.ExecutableHash != fixed.ExecutableHash {
		t.Fatal("the worker would no longer receive the original approved hash after executable replacement")
	}
}
