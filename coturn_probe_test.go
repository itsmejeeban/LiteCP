package main

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

// RFC 5769 section 2.4 verifies framing, padding and a known long-term MAC
// independently of the local TURN fixture.
func TestCoturnProbeIntegrity(t *testing.T) {
	tx, _ := hex.DecodeString("78ad3433c6ad72c029da412e")
	user := []byte("\u30de\u30c8\u30ea\u30c3\u30af\u30b9")
	key := md5.Sum([]byte(string(user) + ":example.org:TheMatrIX"))
	attrs := []turnAttr{{turnUser, user}, {turnNonce, []byte("f//499k954d6OL34oL9FSTvy64sA")}, {turnRealm, []byte("example.org")}}
	wire := turnPacket(1, tx, attrs, key[:])
	if got := hex.EncodeToString(wire[len(wire)-20:]); got != "f67024656dd64a3e02b8e0712e85c9a28ca89666" {
		t.Fatal("Bad STUN MAC", got)
	}
	trailing := append(wire, 0, turnRelay, 0, 4, 0, 0, 0, 1)
	binary.BigEndian.PutUint16(trailing[2:], uint16(len(trailing)-20))
	m, err := readTurnPacket(trailing, 1, tx, key[:])
	if err != nil || m[turnRelay] != nil || !bytes.Equal(m[turnUser], user) {
		t.Fatal("Did not limit trust to authenticated attributes", err)
	}
	wire[25] ^= 1
	if _, err = readTurnPacket(wire, 1, tx, key[:]); err == nil {
		t.Fatal("Accepted altered response")
	}
	if _, err = readTurnPacket(turnPacket(1, tx, attrs, nil), 1, tx, key[:]); err == nil {
		t.Fatal("Accepted unsigned response")
	}
}

func TestCoturnProbe(t *testing.T) {
	for _, scenario := range []struct{ mode, want string }{
		{"success", ""},
		{"anonymous", "authentication challenge"},
		{"unauthorized", "allocation failed"},
		{"wrong-address", "public IPv4"},
		{"wrong-port", "range"},
		{"forbidden-peer", "peer policy"},
		{"bad-data", "did not return"},
	} {
		t.Run(scenario.mode, func(t *testing.T) {
			socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer socket.Close()
			cfg := coturnConfig{ListenIP: "127.0.0.1", PublicIP: "127.0.0.1", Port: socket.LocalAddr().(*net.UDPAddr).Port, Realm: "example.test", RelayMin: 49160, RelayMax: 49161}
			if scenario.mode == "wrong-address" {
				cfg.PublicIP = "192.0.2.1"
			}
			if scenario.mode == "wrong-port" {
				cfg.RelayMin = 49161
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- serveTurnFixture(socket, scenario.mode) }()
			err = checkCoturnRelay(ctx, cfg, "operator", "fixture-password", newCoturnReport())
			socket.Close()
			if fixtureErr := <-done; fixtureErr != nil {
				t.Fatal(fixtureErr)
			}
			if scenario.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), scenario.want) || strings.Contains(err.Error(), "fixture-password") {
				t.Fatalf("unexpected result %v", err)
			}
		})
	}
}

func TestCoturnProbeCancellation(t *testing.T) {
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	cfg := coturnConfig{ListenIP: "127.0.0.1", PublicIP: "127.0.0.1", Port: socket.LocalAddr().(*net.UDPAddr).Port, Realm: "example.test"}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	if checkCoturnRelay(ctx, cfg, "operator", "fixture-password", newCoturnReport()) == nil || time.Since(started) > time.Second {
		t.Fatal("silent server did not stop on cancellation")
	}
}

// Two real UDP clients authenticate to this loopback-only fixture. It relays
// only between those clients after both have created permissions.
func serveTurnFixture(socket *net.UDPConn, mode string) error {
	key := md5.Sum([]byte("operator:example.test:fixture-password"))
	nonce := []byte("localnonce")
	peers := map[string]*net.UDPAddr{}
	relays := map[string][]byte{}
	challenged := map[string]bool{}
	permissions := map[string]bool{}
	var buf [4096]byte
	for {
		n, from, err := socket.ReadFromUDP(buf[:])
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		if n < 20 || bytes.Contains(buf[:n], []byte("fixture-password")) {
			return errors.New("invalid test request")
		}
		addr := from.String()
		kind := binary.BigEndian.Uint16(buf[:])
		tx := buf[8:20]
		var response []byte
		switch {
		case kind == turnBinding:
			response = bindingFixture(tx, from.IP, from.Port)
			if mode == "wrong-binding" {
				response[8] ^= 1
			}
		case kind == turnAllocate && !challenged[addr]:
			challenged[addr] = true
			response = turnPacket(0x0113, tx, []turnAttr{{turnError, []byte{0, 0, 4, 1}}, {turnNonce, nonce}, {turnRealm, []byte("example.test")}}, nil)
			if mode == "anonymous" {
				response = turnPacket(0x0103, tx, nil, nil)
			}
		case kind == turnSend:
			data, err := readTurnPacket(buf[:n], kind, tx, nil)
			target := peers[string(data[turnPeer])]
			if err != nil || target == nil || from.String() == target.String() || !permissions[addr] || !permissions[target.String()] {
				return errors.New("unexpected relay peer or missing permission")
			}
			if mode == "bad-data" {
				data[turnData] = []byte("other-payload")
			}
			response = turnPacket(turnIndication, tx, []turnAttr{{turnPeer, relays[addr]}, {turnData, data[turnData]}}, nil)
			from = target
		default:
			attrs, err := readTurnPacket(buf[:n], kind, tx, key[:])
			if err != nil || string(attrs[turnUser]) != "operator" || string(attrs[turnRealm]) != "example.test" || !bytes.Equal(attrs[turnNonce], nonce) {
				return errors.New("missing client authentication")
			}
			switch kind {
			case turnAllocate:
				if !bytes.Equal(attrs[turnTransport], []byte{17, 0, 0, 0}) {
					return errors.New("expected UDP relay")
				}
				relay := []byte{0, 1, 0, 0, 0x5e, 0x12, 0xa4, 0x43}
				binary.BigEndian.PutUint16(relay[2:], uint16(49160+len(peers))^0x2112)
				if mode == "public" {
					binary.BigEndian.PutUint32(relay[4:], 0x08080808^turnCookie)
				}
				relays[addr], peers[string(relay)] = relay, from
				response = turnPacket(0x0103, tx, []turnAttr{{turnRelay, relay}}, key[:])
				if mode == "quota" {
					response = turnPacket(0x0113, tx, []turnAttr{{turnError, []byte{0, 0, 4, 86}}}, key[:])
				}
				if mode == "unauthorized" {
					response = turnPacket(0x0113, tx, nil, nil)
				}
			case turnPermission:
				if peers[string(attrs[turnPeer])] == nil {
					return errors.New("peer outside fixture")
				}
				permissions[addr] = true
				response = turnPacket(0x0108, tx, nil, key[:])
				if mode == "forbidden-peer" {
					response = turnPacket(0x0118, tx, nil, key[:])
				}
			case turnRefresh:
				if !bytes.Equal(attrs[turnLifetime], []byte{0, 0, 0, 0}) {
					return errors.New("expected allocation release")
				}
				continue
			default:
				return errors.New("unexpected request")
			}
		}
		if _, err := socket.WriteToUDP(response, from); err != nil {
			return err
		}
	}
}
