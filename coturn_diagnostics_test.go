package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func bindingFixture(tx []byte, ip net.IP, port int) []byte {
	mapped := []byte{0, 1, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(mapped[2:], uint16(port)^0x2112)
	binary.BigEndian.PutUint32(mapped[4:], binary.BigEndian.Uint32(ip.To4())^0x2112a442)
	return turnPacket(0x0101, tx, []turnAttr{{0x0020, mapped}}, nil)
}

// Reply once to an RFC 8489 Binding request, optionally wrapped in TLS.
// No application credentials should ever be sent over these transports.
func acceptCoturnBinding(listener net.Listener, config *tls.Config, mode string) {
	conn, err := listener.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if config != nil {
		conn = tls.Server(conn, config)
	}
	var header [20]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil || binary.BigEndian.Uint32(header[:]) != 0x00010000 {
		return
	}
	peer := conn.RemoteAddr().(*net.TCPAddr)
	response := bindingFixture(header[8:], peer.IP, peer.Port)
	if config == nil && mode == "bad-tcp" {
		response[8] ^= 1
	}
	// Deliberately split the header to exercise stream framing.
	_, _ = conn.Write(response[:7])
	_, _ = conn.Write(response[7:])
}

func TestCoturnDiagnostics(t *testing.T) {
	localTLS := httptest.NewTLSServer(nil)
	localTLS.Close()
	roots := x509.NewCertPool()
	roots.AddCert(localTLS.Certificate())
	for _, test := range []struct {
		mode     string
		failures []int
		skipped  []int
	}{
		{"public", nil, nil},
		{"unowned-udp", []int{checkSTUN}, []int{checkAuthentication, checkAllocation, checkPermissions, checkRelay}},
		{"unowned-tcp", []int{checkTCP}, nil},
		{"unowned-tls", []int{checkTLS}, []int{checkCertificate}},
		{"wrong-binding", []int{checkSTUN}, nil},
		{"anonymous", []int{checkAuthentication}, []int{checkAllocation, checkPermissions, checkRelay}},
		{"unauthorized", []int{checkAuthentication}, []int{checkAllocation, checkPermissions, checkRelay}},
		{"quota", []int{checkAllocation}, []int{checkPermissions, checkRelay}},
		{"forbidden-peer", []int{checkPermissions}, []int{checkRelay}},
		{"bad-data", []int{checkRelay}, nil},
		{"bad-tcp", []int{checkTCP}, nil},
		{"wrong-hostname", []int{checkTLS, checkCertificate}, nil},
	} {
		t.Run(test.mode, func(t *testing.T) {
			tcp, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer tcp.Close()
			secure, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer secure.Close()
			cfg := coturnConfig{ListenIP: "127.0.0.1", PublicIP: "127.0.0.1", Hostname: "127.0.0.1", Realm: "example.test", Port: tcp.Addr().(*net.TCPAddr).Port, TLSPort: secure.Addr().(*net.TCPAddr).Port, RelayMin: 49160, RelayMax: 49161}
			if test.mode == "wrong-hostname" {
				cfg.Hostname = "mismatch.invalid"
			}
			if test.mode == "public" {
				cfg.PublicIP = "8.8.8.8"
			} // Advertised address only, never dialed.
			udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: cfg.Port})
			if err != nil {
				t.Fatal(err)
			}
			defer udp.Close()
			done := make(chan error, 1)
			go acceptCoturnBinding(tcp, nil, test.mode)
			go acceptCoturnBinding(secure, &tls.Config{Certificates: localTLS.TLS.Certificates, MinVersion: tls.VersionTLS12}, test.mode)
			go func() { done <- serveTurnFixture(udp, test.mode) }()
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			checks := runCoturnDiagnostics(ctx, cfg, "operator", "fixture-password", test.mode != "unowned-udp", test.mode != "unowned-tcp", test.mode != "unowned-tls", roots)
			udp.Close()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if len(checks) != 9 {
				t.Fatalf("got %d checks", len(checks))
			}
			expected := map[int]string{}
			for _, i := range test.failures {
				expected[i] = "failed"
			}
			for _, i := range test.skipped {
				expected[i] = "skipped"
			}
			for i, check := range checks {
				want := expected[i]
				if want == "" {
					want = "passed"
				}
				if check.Status != want || check.ID == "" || check.Label == "" || check.Message == "" || strings.Contains(check.Message, "fixture-password") || strings.Contains(check.Message, "operator") {
					t.Errorf("check %d expected %s, got %+v", i, want, check)
				}
			}
		})
	}
}

func TestCoturnDiagnosticsOffline(t *testing.T) {
	for _, running := range []bool{false, true} {
		cfg := coturnConfig{ListenIP: "0.0.0.0"}
		if !running {
			cfg.ListenIP = "127.0.0.1"
		}
		checks := runCoturnDiagnostics(context.Background(), cfg, "", "", running, running, running, nil)
		if checks[checkService].Status != "failed" {
			t.Fatal("service check should fail")
		}
		for _, check := range checks[1:] {
			if check.Status != "skipped" {
				t.Fatal("must not contact unverified service", check)
			}
		}
	}
}
