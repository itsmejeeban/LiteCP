package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"time"
)

type coturnCheck struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

const (
	checkService = iota
	checkSTUN
	checkAuthentication
	checkAllocation
	checkPermissions
	checkRelay
	checkTCP
	checkTLS
	checkCertificate
)

type coturnReport []coturnCheck

func newCoturnReport() coturnReport {
	checks := coturnReport{
		checkService:        {ID: "service", Label: "Coturn service"},
		checkSTUN:           {ID: "stun", Label: "STUN over UDP"},
		checkAuthentication: {ID: "authentication", Label: "TURN authentication"},
		checkAllocation:     {ID: "allocation", Label: "UDP relay allocation"},
		checkPermissions:    {ID: "permissions", Label: "Peer permissions"},
		checkRelay:          {ID: "relay", Label: "Bidirectional relay traffic"},
		checkTCP:            {ID: "tcp", Label: "TCP connectivity"},
		checkTLS:            {ID: "tls", Label: "TLS connectivity"},
		checkCertificate:    {ID: "certificate", Label: "SSL certificate"},
	}
	for i := range checks {
		checks[i].Status, checks[i].Message = "skipped", "Resolve the preceding failure and retry."
	}
	return checks
}

func (r coturnReport) pass(index int, message string) {
	r[index].Status, r[index].Message = "passed", message
}

func (r coturnReport) fail(index int, message string) {
	r[index].Status, r[index].Message = "failed", message
}

// Probe only the managed server's local IPv4 listener. Neither DNS nor the
// advertised public address selects a target for client credentials.
func runCoturnDiagnostics(ctx context.Context, cfg coturnConfig, username, password string, udp, tcp, secure bool, roots *x509.CertPool) coturnReport {
	checks := newCoturnReport()
	if !udp && !tcp && !secure {
		checks.fail(checkService, "Start the managed Coturn service and verify its local listener.")
		return checks
	}
	ip := net.ParseIP(cfg.ListenIP).To4()
	if ip == nil || ip.IsUnspecified() || !coturnLocalAddress(cfg.ListenIP) {
		checks.fail(checkService, "Select a listening IPv4 address that belongs to this server.")
		return checks
	}
	checks.pass(checkService, "The managed service is active on this server.")
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// Independent transports still run if UDP fails or encounters a blocked peer.
	done := make(chan struct{})
	go func() {
		defer close(done)
		if tcp {
			checkCoturnStream(ctx, checks, ip, cfg.Port, nil)
		} else {
			checks.fail(checkTCP, "Coturn does not own the TCP listener. Check the configured port and restart Coturn.")
		}
		if secure {
			checkCoturnStream(ctx, checks, ip, cfg.TLSPort, &tls.Config{ServerName: cfg.Hostname, RootCAs: roots, MinVersion: tls.VersionTLS12})
		} else {
			checks.fail(checkTLS, "Coturn does not own the TLS listener. Check the TLS port and the service log.")
		}
	}()
	if udp {
		checkCoturnBinding(ctx, checks, ip, cfg.Port)
		checkCoturnRelay(ctx, cfg, username, password, checks)
	} else {
		checks.fail(checkSTUN, "Coturn does not own the UDP listener. Check the configured port and restart Coturn.")
	}
	<-done
	return checks
}

func checkCoturnBinding(ctx context.Context, checks coturnReport, ip net.IP, port int) {
	conn, err := net.DialUDP("udp4", &net.UDPAddr{IP: ip}, &net.UDPAddr{IP: ip, Port: port})
	if err == nil {
		defer conn.Close()
		err = coturnBinding(ctx, conn, false)
	}
	if err != nil {
		checks.fail(checkSTUN, "No valid STUN Binding response. Check the listening address, UDP port and STUN policy.")
		return
	}
	checks.pass(checkSTUN, "The server returned the expected mapped IPv4 address and port.")
}

func checkCoturnStream(ctx context.Context, checks coturnReport, ip net.IP, port int, tlsConfig *tls.Config) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	index := checkTCP
	if tlsConfig != nil {
		index = checkTLS
	}
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: ip}}
	conn, err := dialer.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
	if err != nil {
		checks.fail(index, "Could not connect. Check the configured listener on TCP port "+strconv.Itoa(port)+".")
		return
	}
	defer conn.Close()
	if tlsConfig != nil {
		secure := tls.Client(conn, tlsConfig)
		if err := secure.HandshakeContext(ctx); err != nil {
			var invalid x509.CertificateInvalidError
			var name x509.HostnameError
			var unknown x509.UnknownAuthorityError
			if errors.As(err, &invalid) || errors.As(err, &name) || errors.As(err, &unknown) {
				checks.fail(index, "TLS stopped during certificate verification.")
				checks.fail(checkCertificate, "Check the hostname, certificate chain, expiration and server clock. Renew the certificate if necessary and restart Coturn.")
			} else {
				checks.fail(index, "TLS negotiation failed. Check TLS support, the certificate files and the configured TLS port.")
			}
			return
		}
		checks.pass(checkCertificate, "The certificate is trusted, current and matches the configured hostname.")
		conn = secure
	}
	if coturnBinding(ctx, conn, true) != nil {
		checks.fail(index, "Connected but received no valid STUN Binding response. Verify Coturn owns this port and permits STUN.")
		return
	}
	checks.pass(index, "Connected and received a valid STUN Binding response.")
}

// RFC 8489. Matching the transaction ID plus the observed source endpoint
// distinguishes STUN service from a socket that merely accepts connections.
func coturnBinding(ctx context.Context, conn net.Conn, stream bool) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	go func() { <-ctx.Done(); conn.Close() }()
	tx := make([]byte, 12)
	if _, err := rand.Read(tx); err != nil {
		return err
	}
	if _, err := conn.Write(turnPacket(turnBinding, tx, nil, nil)); err != nil {
		return err
	}
	var buf [4096]byte
	var n int
	var err error
	if stream {
		if _, err := io.ReadFull(conn, buf[:20]); err != nil {
			return err
		}
		n = 20 + int(binary.BigEndian.Uint16(buf[2:]))
		if n > len(buf) {
			return errors.New("oversized STUN message")
		}
		_, err = io.ReadFull(conn, buf[20:n])
	} else {
		n, err = conn.Read(buf[:])
	}
	if err != nil {
		return err
	}
	attrs, err := readTurnPacket(buf[:n], turnBinding|0x0100, tx, nil)
	if err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(conn.LocalAddr().String())
	if err != nil {
		return err
	}
	addr := attrs[turnMapped]
	if len(addr) != 8 || addr[0] != 0 || addr[1] != 1 || strconv.Itoa(int(binary.BigEndian.Uint16(addr[2:])^(turnCookie>>16))) != port ||
		binary.BigEndian.Uint32(addr[4:])^turnCookie != binary.BigEndian.Uint32(net.ParseIP(host).To4()) {
		return errors.New("invalid STUN mapped address")
	}
	return nil
}
