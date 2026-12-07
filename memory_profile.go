package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Linux meminfo kB means KiB. Swap never contributes to this threshold.
//
//go:embed deploy/memory-profile-threshold-kib
var memoryProfileThreshold string

var lowMemoryMaxKiB = func() uint64 {
	n, err := strconv.ParseUint(strings.TrimSpace(memoryProfileThreshold), 10, 64)
	if err != nil || n == 0 {
		panic("invalid embedded memory-profile threshold")
	}
	return n
}()

type MemoryProfile struct {
	Name         string `json:"name"`
	PhysicalKiB  uint64 `json:"physicalKiB"`
	AvailableKiB uint64 `json:"availableKiB"`
	SwapKiB      uint64 `json:"swapKiB"`
	Warning      string `json:"warning,omitempty"`
	PHPTuning    string `json:"phpTuning"`
}

func parseMemoryProfile(content string) (MemoryProfile, error) {
	p := MemoryProfile{Name: "Unknown"}
	seen := map[string]bool{}
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || (fields[0] != "MemTotal:" && fields[0] != "SwapTotal:" && fields[0] != "MemAvailable:") {
			continue
		}
		if seen[fields[0]] || len(fields) != 3 || fields[2] != "kB" {
			return p, fmt.Errorf("invalid %s in /proc/meminfo", fields[0])
		}
		seen[fields[0]] = true
		n, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil || n > 9007199254740991 {
			return p, fmt.Errorf("invalid memory value")
		}
		if fields[0] == "MemTotal:" {
			p.PhysicalKiB = n
		} else if fields[0] == "MemAvailable:" {
			p.AvailableKiB = n
		} else {
			p.SwapKiB = n
		}
	}
	if !seen["MemTotal:"] || p.PhysicalKiB == 0 || !seen["SwapTotal:"] {
		return p, fmt.Errorf("missing physical RAM or swap information")
	}
	p.Name = "Normal"
	if p.PhysicalKiB <= lowMemoryMaxKiB {
		p.Name = "Low Memory"
		p.Warning = "Heavy features and multiple active PHP runtimes may exceed available RAM; monitor peak usage."
		if p.SwapKiB == 0 {
			p.Warning += " No active swap detected. Configure swap explicitly or add RAM before memory-intensive workloads."
		}
	}
	if seen["MemAvailable:"] && p.AvailableKiB < 512*1024 {
		p.Warning += " Less than 512 MiB RAM is currently available; defer heavy work or add capacity."
	}
	return p, nil
}

func detectedMemoryProfile() MemoryProfile {
	data, err := os.ReadFile("/proc/meminfo")
	if err == nil {
		var p MemoryProfile
		p, err = parseMemoryProfile(string(data))
		if err == nil {
			p.PHPTuning = "Existing tuning preserved"
			if marker, e := os.ReadFile("/etc/litecp/memory-profile"); e == nil {
				switch strings.TrimSpace(string(marker)) {
				case "low":
					p.PHPTuning = "Low Memory installation defaults"
				case "normal":
					p.PHPTuning = "Normal installation defaults"
				}
			}
			return p
		}
	}
	return MemoryProfile{Name: "Unknown", Warning: "Cannot determine physical RAM; conservative job admission applies. Existing service tuning is unchanged."}
}

// Admission is shared by existing workers, including scheduled and manual work.
// A busy low-memory server rejects a new heavy operation before changing data.
func acquireMemoryJob(ctx context.Context) (func(), error) {
	return admitMemoryJob(ctx, detectedMemoryProfile(), func() (func(), error) { return lockMemoryJob("/run/litecp/memory-heavy.lock") })
}

func admitMemoryJob(ctx context.Context, profile MemoryProfile, lock func() (func(), error)) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if profile.Name == "Normal" {
		return func() {}, nil
	}
	return lock()
}

type memoryJobContextKey struct{}

func enterMemoryJob(ctx context.Context) (context.Context, func(), error) {
	if ctx.Value(memoryJobContextKey{}) != nil {
		return ctx, func() {}, nil
	}
	release, err := acquireMemoryJob(ctx)
	if err != nil {
		return ctx, nil, err
	}
	return context.WithValue(ctx, memoryJobContextKey{}, true), release, nil
}

// Keep administrator pool/process tuning when regenerating routing or PHP settings.
func preservePoolTuning(existing, desired string) string {
	isTuning := func(key string) bool {
		return key == "pm" || strings.HasPrefix(key, "pm.") || key == "process.max" || key == "request_terminate_timeout"
	}
	values := map[string]string{}
	order := []string{}
	for _, line := range strings.Split(existing, "\n") {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		if !isTuning(key) {
			continue
		}
		if _, ok := values[key]; !ok {
			order = append(order, key)
		}
		values[key] = line
	}
	if len(values) == 0 {
		return desired
	}
	lines := strings.Split(strings.TrimRight(desired, "\n"), "\n")
	for i, line := range lines {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		if value, ok := values[key]; ok {
			lines[i] = value
			delete(values, key)
		}
	}
	for _, key := range order {
		if value, ok := values[key]; ok {
			lines = append(lines, value)
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

func (s *System) newPoolMaxChildren() int {
	marker, err := os.ReadFile("/etc/litecp/memory-profile")
	if err == nil && strings.TrimSpace(string(marker)) == "low" {
		return 1
	}
	return 5
}

func preserveFPMDirective(existing, desired, key string) string {
	var value string
	for _, line := range strings.Split(existing, "\n") {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 && strings.TrimSpace(parts[0]) == key {
			value = line
		}
	}
	if value == "" {
		return desired
	}
	lines := strings.Split(strings.TrimRight(desired, "\n"), "\n")
	found := false
	for i, line := range lines {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 && strings.TrimSpace(parts[0]) == key {
			lines[i] = value
			found = true
		}
	}
	if !found {
		lines = append(lines, value)
	}
	return strings.Join(lines, "\n") + "\n"
}

func fpmSection(content, name string) string {
	active := false
	lines := []string{}
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			active = trimmed == "["+name+"]"
		}
		if active {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
