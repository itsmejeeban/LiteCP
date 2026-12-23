//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestInstalledPHPFPMWorkerSettings(t *testing.T) {
	if os.Getenv("LITECP_TEST_PHP_FPM") != "1" {
		t.Skip("requires PHP 8.3 FPM, cgi-fcgi and a disposable Linux server")
	}
	if os.Geteuid() != 0 {
		t.Fatal("the dedicated PHP-FPM test master requires Linux root")
	}
	fpm, err := exec.LookPath("php-fpm8.3")
	if err != nil {
		t.Fatal(err)
	}
	fcgi, err := exec.LookPath("cgi-fcgi")
	if err != nil {
		t.Fatal(err)
	}
	worker, err := user.Lookup("www-data")
	if err != nil {
		t.Fatal(err)
	}
	uid, err := strconv.Atoi(worker.Uid)
	if err != nil || uid == 0 {
		t.Fatal("www-data must be an unprivileged account")
	}
	gid, err := strconv.Atoi(worker.Gid)
	if err != nil || gid == 0 {
		t.Fatal("www-data must have an unprivileged group")
	}

	// FPM workers are unprivileged and must traverse this disposable root.
	// Use a short filesystem path to stay within the UNIX socket path limit.
	dir, err := os.MkdirTemp("/tmp", "litecp-php-fpm-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	}()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	system := &System{os: OSInfo{ID: "ubuntu"}}
	token, err := randomToken(12)
	if err != nil {
		t.Fatal(err)
	}
	variable := "FIXTURE_" + strings.ReplaceAll(token, "-", "_")
	other, err := user.Lookup("nobody")
	if err != nil {
		t.Fatal(err)
	}
	otherUID, _ := strconv.Atoi(other.Uid)
	otherGID, _ := strconv.Atoi(other.Gid)
	if otherUID == uid || otherGID == gid || otherUID == 0 || otherGID == 0 {
		t.Fatal("fixture identities overlap")
	}
	firstValue := token + " first"
	secondValue := token + " second"
	first := Site{ID: "first", Root: dir, PHPVersion: "8.3", RuntimeUID: uid, RuntimeGID: gid,
		PHPSettings: map[string]string{
			phpCustomEnvPrefix + variable: firstValue,
			"env.APP_ENV":                 "litecp-staging",
			"hosting.env.PATH":            "/usr/local/bin:/usr/bin:/bin",
			"hosting.env.APP_ENV":         "hosting-override",
			"disable_functions":           "exec",
		}}
	second := Site{ID: "other", Root: dir, PHPVersion: "8.3", RuntimeUID: otherUID, RuntimeGID: otherGID, PHPSettings: map[string]string{phpCustomEnvPrefix + variable: secondValue}}
	firstSocket := filepath.Join(dir, "first.sock")
	secondSocket := filepath.Join(dir, "other.sock")
	poolConfig := func(site Site, socket string) string {
		return strings.ReplaceAll(system.phpPoolConfig(site), system.sitePHPSocket(site), socket)
	}
	config := filepath.Join(dir, "fpm.conf")
	logPath := filepath.Join(dir, "fpm.log")
	content := fmt.Sprintf("[global]\ndaemonize = no\nerror_log = %s\n", logPath) +
		poolConfig(first, firstSocket) + poolConfig(second, secondSocket)
	if err := os.WriteFile(config, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(dir, "index.php")
	script := `<?php
	echo json_encode([
		'workerEnv' => getenv('APP_ENV', true) ?: '',
		'workerPath' => getenv('PATH', true) ?: '',
		'customEnv' => getenv('` + variable + `', true) ?: '',
		'inherited' => getenv('LITECP_FPM_TEST_PARENT_MARKER', true) !== false,
		'execAvailable' => function_exists('exec'),
		'procOpenAvailable' => function_exists('proc_open'),
		'systemAvailable' => function_exists('system'),
	]);`
	if err := os.WriteFile(probe, []byte(script), 0644); err != nil {
		t.Fatal(err)
	}
	master := exec.Command(fpm, "-d", "disable_functions=system", "-y", config, "-F")
	master.Env = append(os.Environ(), "LITECP_FPM_TEST_PARENT_MARKER=parent-only")
	master.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var output bytes.Buffer
	master.Stdout = &output
	master.Stderr = &output
	if err := master.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	var masterErr error
	go func() {
		masterErr = master.Wait()
		close(exited)
	}()
	defer func() {
		select {
		case <-exited:
			return
		default:
		}
		_ = master.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
			_ = syscall.Kill(-master.Process.Pid, syscall.SIGKILL)
			<-exited
		}
	}()
	timeout := time.After(8 * time.Second)
	for {
		_, firstErr := os.Stat(firstSocket)
		_, secondErr := os.Stat(secondSocket)
		if firstErr == nil && secondErr == nil {
			break
		}
		select {
		case <-exited:
			log, _ := os.ReadFile(logPath)
			t.Fatalf("isolated PHP-FPM did not start: %v\n%s\n%s", masterErr, &output, log)
		case <-timeout:
			log, _ := os.ReadFile(logPath)
			t.Fatalf("isolated PHP-FPM sockets were not ready: %s", log)
		case <-time.After(50 * time.Millisecond):
		}
	}

	type observation struct {
		WorkerEnv         string
		WorkerPath        string
		CustomEnv         string
		Inherited         bool
		ExecAvailable     bool
		ProcOpenAvailable bool
		SystemAvailable   bool
	}
	readWorker := func(socket string) observation {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		request := exec.CommandContext(ctx, fcgi, "-bind", "-connect", socket)
		request.Env = []string{
			"SCRIPT_FILENAME=" + probe,
			"SCRIPT_NAME=/index.php",
			"REQUEST_METHOD=GET",
			"REDIRECT_STATUS=200",
			"SERVER_PROTOCOL=HTTP/1.1",
		}
		output, err := request.CombinedOutput()
		if err != nil {
			t.Fatalf("FastCGI query failed: %v\n%s", err, output)
		}
		_, body, ok := strings.Cut(string(output), "\r\n\r\n")
		var got observation
		if !ok || json.Unmarshal([]byte(body), &got) != nil {
			t.Fatalf("FastCGI did not return the PHP probe result: %s", output)
		}
		return got
	}
	wantFirst := observation{CustomEnv: firstValue, WorkerEnv: "litecp-staging", WorkerPath: "/usr/local/bin:/usr/bin:/bin", ProcOpenAvailable: true}
	if got := readWorker(firstSocket); got != wantFirst {
		t.Fatalf("first website worker: got %+v, want %+v", got, wantFirst)
	}
	wantSecond := observation{CustomEnv: secondValue, ExecAvailable: true, ProcOpenAvailable: true}
	if got := readWorker(secondSocket); got != wantSecond {
		t.Fatalf("second website worker: got %+v, want %+v", got, wantSecond)
	}
	if os.Getenv("LITECP_TEST_PHP_HEALTH") == "1" {
		testPrivateExecutableThroughFPM(t, dir, firstSocket, secondSocket, variable, firstValue, secondValue, first, second)
	}
	sibling := poolConfig(second, secondSocket)
	first.PHPSettings[phpCustomEnvPrefix+variable] = token + " changed"
	first.PHPSettings["hosting.disable_functions"] = "proc_open"
	updated := fmt.Sprintf("[global]\ndaemonize = no\nerror_log = %s\n", logPath) + poolConfig(first, firstSocket) + sibling
	if err := os.WriteFile(config, []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(fpm, "-t", "-y", config).CombinedOutput(); err != nil {
		t.Fatalf("reload validation: %v %s", err, out)
	}
	if err := master.Process.Signal(syscall.SIGUSR2); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	wantFirst.CustomEnv, wantFirst.ProcOpenAvailable = token+" changed", false
	if got := readWorker(firstSocket); got != wantFirst {
		t.Fatalf("first pool did not reload: %+v", got)
	}
	if got := readWorker(secondSocket); got != wantSecond || poolConfig(second, secondSocket) != sibling {
		t.Fatalf("sibling pool changed: %+v", got)
	}
}

func testPrivateExecutableThroughFPM(t *testing.T, dir, firstSocket, secondSocket, name, firstValue, secondValue string, first, second Site) {
	t.Helper()
	dispatch := filepath.Join(dir, ".fixture-dispatch.php")
	if err := os.WriteFile(dispatch, phpWorkerHealthScript, 0644); err != nil {
		t.Fatal(err)
	}
	tool := func(name string) string {
		bin, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(bin)
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(dir, name)
		if err := os.WriteFile(target, data, 0755); err != nil {
			t.Fatal(err)
		}
		return target
	}
	run := func(socket string, site Site, spec phpHealthSpec) string {
		_ = validatePHPHealthSpec(&spec)
		spec.Home, spec.WorkerUID, spec.WorkerGID, spec.WorkerPHP = dir, site.RuntimeUID, site.RuntimeGID, site.PHPVersion
		if data, err := os.ReadFile(spec.Executable); err == nil && spec.ExecutableHash == "" {
			digest := sha256.Sum256(data)
			spec.ExecutableHash = hex.EncodeToString(digest[:])
		}
		input, _ := json.Marshal(spec)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		result, err := privateFPMRequest(ctx, socket, dispatch, dir, input)
		return phpHealthResult(result, err)
	}
	expect := func(status, want string) {
		t.Helper()
		if status != want {
			t.Fatalf("check status was %q, expected %s", status, want)
		}
	}
	printenv := tool("printenv")
	a, b := firstValue+"\n", secondValue+"\n"
	checkA := phpHealthSpec{Executable: printenv, Arguments: []string{name}, ExpectedResponse: &a}
	checkB := phpHealthSpec{Executable: printenv, Arguments: []string{name}, ExpectedResponse: &b}
	expect(run(firstSocket, first, checkA), "passed")
	expect(run(secondSocket, second, checkB), "passed")
	expect(run(firstSocket, second, checkB), "policy_denied")
	expect(run(firstSocket, first, checkB), "unexpected_response")
	slow := tool("sleep")
	done := make(chan string, 1)
	go func() {
		done <- run(firstSocket, first, phpHealthSpec{Executable: slow, Arguments: []string{"8"}, TimeoutSeconds: 2})
	}()
	time.Sleep(150 * time.Millisecond)
	expect(run(secondSocket, second, checkB), "passed")
	select {
	case status := <-done:
		t.Fatalf("sibling was not responsive during slow check: %s", status)
	default:
	}
	expect(<-done, "timeout")
	expect(run(secondSocket, second, phpHealthSpec{Executable: filepath.Join(dir, "missing")}), "executable_unavailable")
	expect(run(secondSocket, second, phpHealthSpec{Executable: tool("yes")}), "output_limit")
	checkB.ExecutableHash = strings.Repeat("0", 64)
	expect(run(secondSocket, second, checkB), "policy_denied")
}
