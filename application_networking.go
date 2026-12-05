package main

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// RPM epochs affect package ordering, but do not change the upstream ABI major.
func containerPackageMajor(version string) int {
	version = strings.TrimSpace(version)
	if parts := strings.SplitN(version, ":", 2); len(parts) == 2 {
		version = parts[1]
	}
	match := regexp.MustCompile("^[0-9]+").FindString(version)
	major, _ := strconv.Atoi(match)
	return major
}

func containerNetworkCompatibility(podman, netavark, aardvark string) error {
	p, n, a := containerPackageMajor(podman), containerPackageMajor(netavark), containerPackageMajor(aardvark)
	if p == 0 {
		return fmt.Errorf("Cannot determine Podman version (%s)", podman)
	}
	// Older distributions can use Podman's CNI backend without netavark.
	if p < 4 {
		return nil
	}
	if p >= 6 && (n < 2 || a < 2) || p < 6 && (n >= 2 || a >= 2) || n > 0 && a > 0 && n != a {
		return fmt.Errorf("Incompatible container networking: podman=%s, netavark=%s, aardvark-dns=%s. Podman 6 requires netavark and aardvark-dns 2.x; Podman 4/5 uses the distribution's 1.x stack. Run scripts/install-application-hosting.sh to repair using supported distribution repositories, then retry Start", podman, netavark, aardvark)
	}
	return nil
}

func (s *System) checkApplicationNetworking(ctx context.Context) error {
	output, err := s.applicationHostCommand(ctx, 15*time.Second, "podman", "--version")
	if err != nil {
		return fmt.Errorf("Cannot inspect Podman: %w", err)
	}
	podman := strings.TrimSpace(strings.TrimPrefix(output, "podman version "))
	rpm, err := s.applicationHostCommand(ctx, 15*time.Second, "rpm", "-q", "--qf", "%{NAME} %{EPOCHNUM}:%{VERSION}-%{RELEASE}\n", "podman", "netavark", "aardvark-dns")
	if err != nil && !strings.Contains(rpm, "podman ") {
		debian, queryErr := s.applicationHostCommand(ctx, 15*time.Second, "dpkg-query", "-W", "-f=${Package} ${Version}\n", "podman", "netavark", "aardvark-dns")
		if queryErr != nil && !strings.Contains(debian, "podman ") {
			return fmt.Errorf("Cannot inspect container networking package versions; review RPM/APT installation before starting")
		}
		rpm = debian
	}
	versions := map[string]string{}
	for _, line := range strings.Split(rpm, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 {
			versions[fields[0]] = fields[1]
		}
	}
	if versions["podman"] != "" {
		podman = versions["podman"]
	}
	return containerNetworkCompatibility(podman, versions["netavark"], versions["aardvark-dns"])
}

func applicationStartupDiagnostic(output string, err error, app ApplicationHosting) string {
	text := output
	if text == "" {
		text = err.Error()
	}
	for _, secret := range []string{app.Command, app.SetupCommand} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[command redacted]")
		}
	}
	text = regexp.MustCompile("(?i)([a-z_][a-z0-9_]*)=([^\\s]+)").ReplaceAllString(text, "$1=[redacted]")
	text = regexp.MustCompile("(://)[^\\s/@]+:[^\\s/@]+@").ReplaceAllString(text, "$1[redacted]@")
	if len(text) > 8192 {
		text = text[:8192]
	}
	return strings.TrimSpace(text)
}
