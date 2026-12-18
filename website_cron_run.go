package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const cronTestSeconds = 30

type cronTestOutput struct {
	sync.Mutex
	data      []byte
	truncated bool
}

func (o *cronTestOutput) Write(p []byte) (int, error) {
	o.Lock()
	defer o.Unlock()
	n := len(p)
	remaining := 64*1024 - len(o.data)
	if len(p) > remaining {
		o.truncated = true
		p = p[:remaining]
	}
	o.data = append(o.data, p...)
	return n, nil
}

func (a *App) runWebsiteCron(w http.ResponseWriter, r *http.Request) {
	site := a.hostingSiteForRequest(r, r.URL.Query().Get("siteId"))
	if site == nil {
		writeError(w, 404, "Website not found")
		return
	}
	var body struct {
		ID          string `json:"id"`
		Application bool   `json:"application"`
	}
	if decodeJSONWithLimit(r, &body, 1024) != nil || body.Application && body.ID != "" {
		writeError(w, 400, "Invalid cron job request")
		return
	}
	s := a.system
	var selected []WebsiteCronJob
	var target string
	jobID := body.ID
	if body.Application {
		target = applicationCronTarget(*site)
		if target == "" {
			writeError(w, 404, "This website has no default cron job")
			return
		}
		jobID = "application"
	} else {
		jobs, err := s.websiteCronJobs(site.ID)
		if err != nil {
			writeError(w, 500, "Cannot read cron jobs")
			return
		}
		for i := range jobs {
			if jobs[i].ID == body.ID {
				selected = jobs[i : i+1]
				break
			}
		}
		if len(selected) == 0 {
			writeError(w, 404, "Cron job not found for this website")
			return
		}
	}
	if s.demo {
		writeError(w, 400, "Cron testing requires the installed Linux server")
		return
	}
	if _, err := s.renderWebsiteCron(*site, selected); err != nil {
		writeError(w, 400, "This website does not have a valid isolated runtime")
		return
	}
	hosted := s.hasHostingBoundary(*site)
	resourceLimited := resourceEnabled(*site)
	if site.Suspended && (body.Application || hosted || resourceLimited) {
		writeError(w, 409, "Cron runs are unavailable while this website is suspended")
		return
	}
	if resourceLimited {
		var st resourceRuntimeStatus
		if body.Application {
			st = resourceStatusForSite(*site)
		} else {
			st = resourceRuntimeRead(site.ID)
		}
		if st.State != "Active" || !st.Enforced {
			writeError(w, 409, "Website workloads are blocked by resource limits")
			return
		}
	}
	args := cronTestArguments(*site)
	if hosted {
		args = hostingCronArguments(*site, cronTestSeconds, "/bin/sh")
	}
	var script []byte
	if body.Application {
		legacyContainer := s.usesPHP73Container(site.PHPVersion)
		if hosted && (!hostingRuntimeEligible(*site) || legacyContainer) || resourceLimited && legacyContainer {
			writeError(w, 409, "The website's PHP runtime is incompatible with its current isolation settings")
			return
		}
		if info, err := os.Stat(target); err != nil || !info.Mode().IsRegular() {
			writeError(w, 409, "The default cron script is missing from the website document root")
			return
		}
		if err := validatePHPVersionSwitch(site.PHPVersion); err != nil {
			writeError(w, 409, "The default cron requires a supported PHP version")
			return
		}
		if legacyContainer {
			args = php73ApplicationCronRunArguments(*site, target)
		} else {
			php := s.phpBinary(site.PHPVersion)
			if info, err := os.Stat(php); err != nil || !info.Mode().IsRegular() {
				writeError(w, 409, "The website's PHP CLI is unavailable")
				return
			}
			script = nativeApplicationCronRunScript(*site, php, target)
		}
	} else {
		var err error
		_, script, err = s.websiteCronScript(*site, selected[0])
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	started := time.Now()
	output, err := captureCronTestOutput(ctx, "/run/litecp", script, func(stdio []string, capture io.Writer) error {
		command := exec.CommandContext(ctx, "systemd-run", append(stdio, args...)...)
		command.Stdout, command.Stderr = capture, capture
		return command.Run()
	})
	message := "Completed successfully"
	activity := "Cron job tested"
	runLabel := "cron test"
	if body.Application {
		activity = applicationName(site.AppType) + " default cron run"
		runLabel = "cron run"
	}
	if err != nil {
		message = fmt.Sprintf("Command failed or reached the %d-second limit", cronTestSeconds)
		if output == "" {
			output = err.Error()
		}
		key := site.ID + ":" + jobID + ":" + started.UTC().Format("2006-01-02T15")
		a.recordOperationsEvent("cron", key, "Website "+runLabel+" failed",
			site.Domain+": review the "+runLabel+" result in Website Tools.", "warning", "website-cron")
	}
	a.store.AddActivity(activity, site.Domain+": "+message, "info")
	writeJSON(w, 200, map[string]any{"success": err == nil, "message": message, "output": output, "durationMs": time.Since(started).Milliseconds()})
}

func nativeApplicationCronRunScript(site Site, php, target string) []byte {
	return websiteCronShellScript(site, "exec "+cronShellQuote(php)+" -q "+cronShellQuote(target))
}

func php73ApplicationCronRunArguments(site Site, target string) []string {
	// The wrapper uses the shared web user. Podman must instead run the fixed
	// application command as this website's identity, with a timeout inside the container.
	return append(cronTestServiceArguments(cronTestSeconds), "--", "/usr/bin/podman", "exec",
		"--user", fmt.Sprintf("%d:%d", site.RuntimeUID, site.RuntimeGID),
		"--workdir", strings.ReplaceAll(site.Root, "$", "$$"), "litecp-php73", "/usr/bin/timeout", "-k", "2s",
		fmt.Sprintf("%ds", cronTestSeconds-3), "/usr/local/bin/php", "-q", strings.ReplaceAll(target, "$", "$$"))
}

func captureCronTestOutput(ctx context.Context, runtimeDir string, script []byte, launch func([]string, io.Writer) error) (string, error) {
	dir, err := os.MkdirTemp(runtimeDir, "cron-test-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	input := filepath.Join(dir, "script")
	if err := os.WriteFile(input, script, 0600); err != nil {
		return "", err
	}
	socket := filepath.Join(dir, "output.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return "", err
	}
	defer listener.Close()
	stopAccept := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stopAccept()

	output := &cronTestOutput{}
	drained := make(chan error, 1)
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			drained <- err
			return
		}
		defer conn.Close()
		stopRead := context.AfterFunc(ctx, func() { _ = conn.Close() })
		defer stopRead()
		_, err = io.Copy(output, conn)
		drained <- err
	}()

	// PID 1 opens both streams. The broker never passes pipe descriptors across domains.
	err = launch([]string{
		"--property=StandardInput=file:" + input,
		"--property=StandardOutput=file:" + socket,
		"--property=StandardError=inherit",
	}, output)
	// Unblock Accept if systemd failed before opening stdout. A queued service
	// connection comes before this one, including when a fast job already exited.
	wake, wakeErr := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if wakeErr == nil {
		_ = wake.Close()
	} else {
		_ = listener.Close()
	}
	if readErr := <-drained; err == nil && readErr != nil {
		err = fmt.Errorf("read cron test output: %w", readErr)
	}
	text := strings.TrimSpace(string(output.data))
	if output.truncated {
		text += "\n[Output truncated at 64 KiB]"
	}
	return text, err
}

func cronTestArguments(site Site) []string {
	// Website IDs deliberately have no system login account. Drop credentials
	// before the shell starts, as scheduled cron does, without NSS user lookup.
	args := append(cronTestServiceArguments(cronTestSeconds), "--setenv=PATH=/usr/local/bin:/usr/bin:/bin", "--", "/usr/bin/setpriv", fmt.Sprintf("--reuid=%d", site.RuntimeUID), fmt.Sprintf("--regid=%d", site.RuntimeGID), "--clear-groups", "--no-new-privs", "/bin/sh")
	if resourceEnabled(site) {
		args = append([]string{"--slice=" + resourceSliceName(site.ID), "--property=PrivateTmp=yes", "--property=BindPaths=" + resourceProtectedStorage(site) + "/tmp:/tmp " + resourceProtectedStorage(site) + "/tmp:/var/tmp"}, args...)
	}
	return args
}

func cronTestServiceArguments(seconds int) []string {
	return []string{"--quiet", "--wait", "--collect", "--service-type=exec", fmt.Sprintf("--property=RuntimeMaxSec=%d", seconds),
		"--property=TimeoutStopSec=2", "--property=KillMode=control-group", "--property=NoNewPrivileges=yes", "--property=MemoryMax=256M", "--property=TasksMax=32"}
}

func hostingCronArguments(site Site, seconds int, command ...string) []string {
	writable := site.Root + " " + filepath.Join(siteHome(site), "tmp")
	args := append(cronTestServiceArguments(seconds),
		"--property=ProtectSystem=strict", "--property=ProtectHome=tmpfs",
		"--property=PrivateTmp=yes", "--property=PrivateDevices=yes", "--property=ProtectProc=invisible",
		"--property=IPAddressDeny=localhost", "--property=IPAddressAllow=127.0.0.53/32",
		"--property=RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
		"--property=InaccessiblePaths=-/var/www/litecp", "--property=BindPaths="+writable,
		"--property=ReadWritePaths="+writable,
		"--setenv=PATH=/usr/local/bin:/usr/bin:/bin", "--", "/usr/bin/setpriv",
		fmt.Sprintf("--reuid=%d", site.RuntimeUID), fmt.Sprintf("--regid=%d", site.RuntimeGID),
		"--clear-groups", "--no-new-privs",
	)
	return append(args, command...)
}

func (s *System) hostingCronLauncherPath(site Site) string {
	return filepath.Join(s.dataDir, "website-cron", "launchers", site.ID+".sh")
}

func (s *System) prepareHostingCronLauncher(site Site) error {
	if !hostingRuntimeEligible(site) {
		return errors.New("website needs a valid hosting isolation boundary")
	}
	path := s.hostingCronLauncherPath(site)
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "%\r\n\x00") {
		return errors.New("cron launcher path cannot contain percent signs or line breaks")
	}
	args := append([]string{"--pipe"}, hostingCronArguments(site, 900)...)
	for i, arg := range args {
		args[i] = cronShellQuote(arg)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return writeAtomic(path, []byte("#!/bin/sh\nexec /usr/bin/systemd-run "+strings.Join(args, " ")+" \"$@\"\n"), 0600)
}

func (s *System) hostingCronCommand(site Site, command ...string) string {
	args := append([]string{s.hostingCronLauncherPath(site)}, command...)
	for i, arg := range args {
		args[i] = cronShellQuote(arg)
	}
	return "/bin/sh " + strings.Join(args, " ")
}
