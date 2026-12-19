package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestLiveCaptureAcceptsExporterResultWithShellOutput(t *testing.T) {
	stdout := "Welcome to the source\r\n" + liveExportResultPrefix +
		`{"native":{"path":"/root/litecp-export-test/backup.tar.gz","size":42}}` + "\r\nSession finished\n"
	result, err := liveExportOutcome(nil, nil, 0, stdout, "", "key", "capture", "fixturecapture1234")
	if err != nil || result.Native == nil || result.Native.Size != 42 {
		t.Fatalf("capture result was lost: %+v, %v", result, err)
	}
}

func TestLiveCaptureKeepsSourceErrorAndSourceStage(t *testing.T) {
	const job = "fixturecapture1234"
	commandErr := errors.New("exit status")
	tests := []struct {
		name, stdout, stderr, authMethod, want string
		exitCode                               int
		contextErr                             error
	}{
		{name: "source error", stdout: "banner\n" + liveExportResultPrefix + `{"error":"Unsafe LiteCP website root"}`, exitCode: 1, want: "Unsafe LiteCP website root"},
		{name: "reset during dump", stderr: liveExportStagePrefix + "database\nConnection reset by peer", exitCode: 255, want: "dumping the source database"},
		{name: "killed during archive", stderr: liveExportStagePrefix + "archive\n", exitCode: 137, want: "terminated before returning a result (exit 137)"},
		{name: "password rejected", authMethod: "password", exitCode: 5, want: "rejected the stored password"},
		{name: "host key", stderr: "Host key verification failed.", exitCode: 255, want: "pinned key"},
		{name: "missing Python", stderr: "bash: python3: command not found", exitCode: 127, want: "python3 was not found"},
		{name: "timeout", stderr: liveExportStagePrefix + "archive", exitCode: -1, contextErr: context.DeadlineExceeded, want: "source export timed out"},
		{name: "unrecognized output", stdout: "password=stdout-fixture", stderr: "password=stderr-fixture", exitCode: 9, want: "status 9"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := liveExportOutcome(test.contextErr, commandErr, test.exitCode, test.stdout, test.stderr, test.authMethod, "capture", job)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("wanted %q, got %v", test.want, err)
			}
			if strings.Contains(err.Error(), "password=") {
				t.Fatal("raw command output was exposed")
			}
			if strings.HasPrefix(test.stderr, liveExportStagePrefix) && !strings.Contains(err.Error(), "/root/litecp-export-"+job+"/export.log") {
				t.Fatal("capture omitted the log path")
			}
		})
	}
	_, err := liveExportOutcome(context.Canceled, commandErr, -1, "", "", "key", "capture", job)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled capture was reported as failed: %v", err)
	}
}
