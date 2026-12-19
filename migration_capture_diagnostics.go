package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"unicode"
)

const liveExportResultPrefix = "LITECP_EXPORT_RESULT "
const liveExportStagePrefix = "LITECP_EXPORT_STAGE "

var liveExportStages = map[string]string{
	"inspect":  "checking the source website files",
	"database": "dumping the source database",
	"archive":  "creating the source archive",
	"verify":   "checksumming the source archive",
}

func parseLiveExportResult(stdout string) (liveExportResult, error) {
	var result liveExportResult
	// Login scripts can print banners before or after the exporter. Read the
	// complete marked record without mistaking other output for a response.
	var record string
	for _, line := range strings.Split(stdout, "\n") {
		if body, ok := strings.CutPrefix(strings.TrimSpace(line), liveExportResultPrefix); ok {
			if record != "" {
				return result, errors.New("multiple source export result records")
			}
			record = body
		}
	}
	if record == "" {
		record = stdout
	}
	record = strings.TrimSpace(record)
	if !strings.HasPrefix(record, "{") {
		return result, errors.New("missing source export result")
	}
	err := json.Unmarshal([]byte(record), &result)
	return result, err
}

func liveExportOutcome(contextErr, commandErr error, exitCode int, stdout, stderr, authMethod, mode, jobID string) (liveExportResult, error) {
	result, parseErr := parseLiveExportResult(stdout)
	if errors.Is(contextErr, context.Canceled) {
		return result, context.Canceled
	}
	if contextErr == nil && parseErr == nil && result.Error != "" {
		return result, errors.New(liveExportErrorText(result.Error))
	}
	if contextErr == nil && commandErr == nil && parseErr == nil {
		return result, nil
	}
	detail := liveExportCommandFailure(contextErr, commandErr, exitCode, stderr, authMethod)
	if mode == "capture" {
		var stage string
		for _, line := range strings.Split(stderr, "\n") {
			if value, ok := strings.CutPrefix(strings.TrimSpace(line), liveExportStagePrefix); ok && liveExportStages[value] != "" {
				stage = liveExportStages[value]
			}
		}
		if stage != "" && liveJobIDPattern.MatchString(jobID) {
			detail += fmt.Sprintf(" Last source step was %s. Check /root/litecp-export-%s/export.log on the source.", stage, jobID)
		}
	}
	return result, errors.New(detail)
}

func liveExportErrorText(value string) string {
	// The exporter returns a dedicated error field. Bound it and remove control
	// characters. Never display raw SSH stderr or unrelated stdout in the panel.
	value = strings.Join(strings.FieldsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
	const maxRunes = 500
	runes := []rune(value)
	if len(runes) > maxRunes {
		value = string(runes[:maxRunes]) + "…"
	}
	if value == "" {
		return "The source exporter reported an error without details."
	}
	return value
}

func liveExportCommandFailure(contextErr, commandErr error, exitCode int, stderr, authMethod string) string {
	if errors.Is(contextErr, context.DeadlineExceeded) {
		return "The source export timed out."
	}
	if errors.Is(commandErr, exec.ErrNotFound) {
		if authMethod == "password" {
			return "LiteCP could not start sshpass on the destination server."
		}
		return "LiteCP could not start the SSH client on the destination server."
	}
	diagnostic := strings.ToLower(stderr)
	has := func(fragments ...string) bool {
		for _, fragment := range fragments {
			if strings.Contains(diagnostic, fragment) {
				return true
			}
		}
		return false
	}
	switch {
	case has("remote host identification has changed", "host key verification failed", "no host key is known"):
		return "SSH could not verify the source host key against the migration's pinned key."
	case has("permission denied (", "authentication failed", "too many authentication failures"):
		return "The source SSH server rejected the migration credential."
	case strings.Contains(diagnostic, "could not resolve hostname"):
		return "The destination could not resolve the source SSH hostname."
	case strings.Contains(diagnostic, "connection refused"):
		return "The source refused the SSH connection. Check the selected SSH port."
	case has("connection timed out", "operation timed out", "timeout, server"):
		return "The SSH connection to the source timed out."
	case has("no route to host", "network is unreachable"):
		return "The destination has no network route to the source SSH server."
	case has("connection reset", "connection closed", "broken pipe"):
		return "The SSH connection closed before the source exporter returned a result."
	case has("python3: command not found", "python3: not found"):
		return "The source could not start the exporter because python3 was not found."
	case strings.Contains(diagnostic, "no module named"):
		return "Python could not load a module needed by the source exporter. Check the source Python installation."
	case strings.Contains(diagnostic, "syntaxerror:"):
		return "Python reported a syntax error before the source exporter could return a result. Check the source Python version."
	case has("no space left on device", "disk quota exceeded"):
		return "The source export ran out of disk space or hit a storage quota."
	}
	if authMethod == "password" {
		switch exitCode {
		case 5:
			return "The source SSH server rejected the stored password."
		case 6, 7:
			return "SSH could not verify the source host key against the migration's pinned key."
		}
	}
	if exitCode == 137 || exitCode == 143 {
		return fmt.Sprintf("The source exporter was terminated before returning a result (exit %d). Check the source system journal.", exitCode)
	}
	if exitCode > 0 {
		return fmt.Sprintf("The source export command exited with status %d without returning a usable result.", exitCode)
	}
	return "The source exporter did not return a usable result."
}
