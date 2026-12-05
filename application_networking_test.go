package main

import (
	"errors"
	"strings"
	"testing"
)

func TestContainerNetworkCompatibility(t *testing.T) {
	for _, row := range []struct {
		p, n, a string
		bad     bool
	}{
		{"6.1.4-1.el10_3.alma.1", "1.17.2-1.el10", "1.17.1-1.el10_2", true},
		{"5:6.1.4-1.el10", "0:2.1.0-1.el10", "0:2.1.0-1.el10", false},
		{"5.4.2", "1.17.2", "1.17.1", false},
		{"3.4.4", "", "", false},
		{"5.4.2", "2.1.0", "2.1.0", true},
		{"6.1.4", "", "", true},
	} {
		if bad := containerNetworkCompatibility(row.p, row.n, row.a) != nil; bad != row.bad {
			t.Fatalf("%+v: incompatible=%v", row, bad)
		}
	}
}
func TestApplicationStartupDiagnostic(t *testing.T) {
	app := ApplicationHosting{Command: "node app.js --password=hidden"}
	message := applicationStartupDiagnostic("netavark: invalid type: sequence, expected a map TOKEN=private https://user:pass@example.test", errors.New("failed"), app)
	if !strings.Contains(message, "netavark") || strings.Contains(message, "private") || strings.Contains(message, "user:pass") {
		t.Fatal(message)
	}
	if message := applicationStartupDiagnostic("", errors.New("start failed"), app); message != "start failed" {
		t.Fatal(message)
	}
}
