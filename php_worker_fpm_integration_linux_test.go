//go:build linux

package main

import (
	"bytes"
	"context"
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
	firstValue := token + " first"
	secondValue := token + " second"
	first := Site{ID: "first", Root: dir, PHPVersion: "8.3", RuntimeUID: uid, RuntimeGID: gid,
		PHPSettings: map[string]string{
			phpCustomEnvPrefix + variable: firstValue,
			"env.APP_ENV":                 "litecp-staging",
			"hosting.env.PATH":            "/usr/local/bin:/usr/bin:/bin",
			"hosting.env.APP_ENV":         "hosting-override",
			"hosting.disable_functions":   "proc_open",
			"disable_functions":           "exec",
		}}
	second := Site{ID: "other", Root: dir, PHPVersion: "8.3", RuntimeUID: uid, RuntimeGID: gid, PHPSettings: map[string]string{phpCustomEnvPrefix + variable: secondValue}}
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
	master := exec.Command(fpm, "-n", "-d", "disable_functions=system", "-y", config, "-F")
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
	wantFirst := observation{CustomEnv: firstValue, WorkerEnv: "litecp-staging", WorkerPath: "/usr/local/bin:/usr/bin:/bin"}
	if got := readWorker(firstSocket); got != wantFirst {
		t.Fatalf("first website worker: got %+v, want %+v", got, wantFirst)
	}
	wantSecond := observation{CustomEnv: secondValue, ExecAvailable: true, ProcOpenAvailable: true}
	if got := readWorker(secondSocket); got != wantSecond {
		t.Fatalf("second website worker: got %+v, want %+v", got, wantSecond)
	}
	testPrivateExecutableThroughFPM(t, dir, firstSocket, secondSocket, variable, secondValue)
}

func testPrivateExecutableThroughFPM(t *testing.T, dir, blockedSocket, allowedSocket, name, value string) {
	t.Helper()
	if os.Getenv("LITECP_TEST_PHP_HEALTH") != "1" {
		return
	}
	if _, err := os.Stat("/usr/bin/bwrap"); err != nil {
		t.Fatal("the private check fixture needs bubblewrap")
	}
	dispatch := filepath.Join(dir, ".fixture-dispatch.php")
	if err := os.WriteFile(dispatch, phpWorkerHealthScript, 0644); err != nil {
		t.Fatal(err)
	}
	copyTool := func(tool string) string {
		t.Helper()
		original, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(original)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, tool)
		if err := os.WriteFile(path, data, 0755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	probe := func(socket string, spec phpHealthSpec, expected string) {
		t.Helper()
		if err := validatePHPHealthSpec(&spec); err != nil {
			t.Fatal(err)
		}
		spec.Home = dir
		input, _ := json.Marshal(spec)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		result, err := privateFPMRequest(ctx, socket, dispatch, dir, input)
		if err != nil {
			t.Fatal(err)
		}
		var status map[string]string
		if json.Unmarshal(result, &status) != nil || status["status"] != expected {
			t.Fatalf("check status was %q, expected %s", status["status"], expected)
		}
	}
	response := value + "\n"
	spec := phpHealthSpec{Executable: copyTool("printenv"), Arguments: []string{name}, ExpectedResponse: &response}
	probe(blockedSocket, spec, "policy_denied")
	probe(allowedSocket, spec, "passed")
	missing := filepath.Join(dir, "missing")
	probe(allowedSocket, phpHealthSpec{Executable: missing}, "executable_unavailable")
	file, err := os.CreateTemp("/tmp", "litecp-private-other-site-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file.Name())
	_ = file.Close()
	_ = os.Chmod(file.Name(), 0644)
	probe(allowedSocket, phpHealthSpec{Executable: copyTool("test"), Arguments: []string{"!", "-r", file.Name()}}, "passed")
	probe(allowedSocket, phpHealthSpec{Executable: copyTool("sleep"), Arguments: []string{"15"}}, "timeout")
}
