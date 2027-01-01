//go:build linux

package main

import (
	"context"
	"encoding/binary"
	"net"
	"os"
	"testing"
	"time"
)

// Run only on a dedicated LiteCP-managed fixture with the service already
// started. The test never starts a service, opens ports or modifies settings.
func TestLiveManagedCoturn(t *testing.T) {
	if os.Getenv("LITECP_TEST_LIVE_COTURN") != "1" {
		t.Skip("set LITECP_TEST_LIVE_COTURN=1 on a dedicated managed Coturn host")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cfg, err := readCoturnConfig(coturnRoot)
	if err != nil || cfg == nil || !coturnLocalAddress(cfg.ListenIP) {
		t.Fatal("no verified local LiteCP Coturn configuration")
	}
	udp, tcp, secure := coturnListeners(ctx, *cfg)
	if !udp || !tcp || !secure {
		t.Fatal("expected all three listeners to be owned by the managed daemon")
	}
	secret, err := readCoturnSecret(coturnRoot, *cfg)
	if err != nil {
		t.Fatal(err)
	}
	user, pass, err := coturnCredentials(secret, time.Now().Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range runCoturnDiagnostics(ctx, *cfg, user, pass, udp, tcp, secure, nil) {
		if check.Status != "passed" {
			t.Errorf("%s %s: %s", check.ID, check.Status, check.Message)
		}
	}

	// Request permission only. Never send any payload to restricted addresses.
	ip := net.ParseIP(cfg.ListenIP).To4()
	conn, err := net.DialUDP("udp4", &net.UDPAddr{IP: ip}, &net.UDPAddr{IP: ip, Port: cfg.Port})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := turnProbeClient{conn: conn}
	if err := client.allocate(cfg.Realm, user, pass); err != nil {
		t.Fatal(err)
	}
	defer client.send(turnRefresh, turnAttr{turnLifetime, []byte{0, 0, 0, 0}})
	for _, peer := range []string{"10.1.2.3", "172.16.1.1", "192.168.1.1", "127.0.0.1", "169.254.1.1", "100.64.1.1", "224.0.0.1"} {
		attr := []byte{0, 1, 0, 0, 0, 0, 0, 0}
		binary.BigEndian.PutUint16(attr[2:], 49160^(turnCookie>>16))
		binary.BigEndian.PutUint32(attr[4:], binary.BigEndian.Uint32(net.ParseIP(peer).To4())^turnCookie)
		tx, err := client.send(turnPermission, turnAttr{turnPeer, attr})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := client.receive(turnPermission|0x0110, tx, client.key)
		if code := reply[turnError]; err != nil || len(code) < 4 || code[2] != 4 || code[3] != 3 {
			t.Errorf("expected an authenticated 403 permission denial for %s", peer)
		}
	}
}
