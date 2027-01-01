package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"net"
	"time"
)

// Test a pair of authenticated UDP allocations, not just STUN reachability.
// Only an address returned by the local server in a signed Allocate response
// and matching the configured public IP and relay range can become a peer.
func checkCoturnRelay(ctx context.Context, cfg coturnConfig, username, password string, checks coturnReport) (failure error) {
	stage := checkAuthentication
	defer func() {
		if failure != nil {
			checks.fail(stage, failure.Error())
		}
	}()
	ip := net.ParseIP(cfg.ListenIP).To4()
	public := net.ParseIP(cfg.PublicIP).To4()
	if ip == nil || ip.IsUnspecified() || public == nil || username == "" || password == "" || cfg.Realm == "" {
		return errors.New("Check the Coturn addresses, realm and authentication settings.")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var pair [2]turnProbeClient
	for i := range pair {
		stage = checkAuthentication
		c := &pair[i]
		conn, err := net.DialUDP("udp4", &net.UDPAddr{IP: ip}, &net.UDPAddr{IP: ip, Port: cfg.Port})
		if err != nil {
			return errors.New("Could not open the local TURN UDP listener for testing.")
		}
		c.conn = conn
		defer conn.Close()
		go func() {
			<-ctx.Done()
			conn.Close()
		}()
		if err := c.allocate(cfg.Realm, username, password); err != nil {
			var code turnAuthenticatedError
			if errors.As(err, &code) {
				checks.pass(checkAuthentication, "Coturn required credentials and authenticated the request.")
				stage = checkAllocation
			}
			return err
		}
		checks.pass(checkAuthentication, "Anonymous allocation was denied and the signed response verified.")
		stage = checkAllocation
		defer c.send(turnRefresh, turnAttr{turnLifetime, []byte{0, 0, 0, 0}})
		addr := c.relay
		if len(addr) != 8 || addr[0] != 0 || addr[1] != 1 ||
			binary.BigEndian.Uint32(addr[4:])^turnCookie != binary.BigEndian.Uint32(public) {
			return errors.New("The relay did not advertise the configured public IPv4 address.")
		}
		port := int(binary.BigEndian.Uint16(addr[2:]) ^ (turnCookie >> 16))
		if port < cfg.RelayMin || port > cfg.RelayMax {
			return errors.New("The allocated relay port was outside the configured range.")
		}
	}
	if bytes.Equal(pair[0].relay, pair[1].relay) {
		return errors.New("Coturn did not allocate two distinct relay addresses.")
	}
	checks.pass(checkAllocation, "Both UDP allocations advertised distinct ports on the configured public IPv4 address.")
	stage = checkPermissions
	for i := range pair {
		if _, err := pair[i].request(turnPermission, turnAttr{turnPeer, pair[1-i].relay}); err != nil {
			return errors.New("Coturn did not permit traffic between the two test allocations. Check the relay peer policy for a conflicting address range and verify that the panel upgrade completed.")
		}
	}
	checks.pass(checkPermissions, "Both authenticated allocations granted permission to the other relay.")
	stage = checkRelay
	for i := range pair {
		from, to := &pair[i], &pair[1-i]
		token := make([]byte, 32)
		if _, err := rand.Read(token); err != nil {
			return errors.New("Could not generate the test payload.")
		}
		if _, err := from.send(turnSend, turnAttr{turnPeer, to.relay}, turnAttr{turnData, token}); err != nil {
			return errors.New("Could not send the TURN test packet.")
		}
		data, err := to.receive(turnIndication, nil, nil)
		if err != nil || !bytes.Equal(data[turnPeer], from.relay) || !bytes.Equal(data[turnData], token) {
			return errors.New("Relay traffic did not return as expected. Check UDP relay ports and NAT hairpin routing if behind a router.")
		}
	}
	checks.pass(checkRelay, "Both allocations received the expected data from the other relay.")
	return nil
}

// Wire values for the limited STUN/TURN subset used here (RFC 8489, RFC 8656).
const (
	turnCookie     = 0x2112a442
	turnBinding    = 0x0001
	turnMapped     = 0x0020
	turnAllocate   = 0x0003
	turnRefresh    = 0x0004
	turnPermission = 0x0008
	turnSend       = 0x0016
	turnIndication = 0x0017
	turnUser       = 0x0006
	turnIntegrity  = 0x0008
	turnError      = 0x0009
	turnLifetime   = 0x000d
	turnPeer       = 0x0012
	turnData       = 0x0013
	turnRealm      = 0x0014
	turnNonce      = 0x0015
	turnRelay      = 0x0016
	turnTransport  = 0x0019
)

type turnAttr struct {
	kind  uint16
	value []byte
}

type turnProbeClient struct {
	conn       *net.UDPConn
	auth       []turnAttr
	key, relay []byte
}

// A verified quota or capacity error means authentication succeeded
// even though Coturn could not allocate the relay.
type turnAuthenticatedError int

func (code turnAuthenticatedError) Error() string {
	if code == 486 {
		return "The TURN allocation quota was reached. Check concurrent users and active allocations."
	}
	return "Coturn has insufficient capacity. Check the relay port range and available sockets."
}

func (c *turnProbeClient) allocate(realm, username, password string) error {
	udp := turnAttr{turnTransport, []byte{17, 0, 0, 0}}
	ttl := turnAttr{turnLifetime, []byte{0, 0, 0, 60}}
	tx, err := c.send(turnAllocate, udp, ttl)
	if err != nil {
		return errors.New("Could not contact the local TURN UDP listener.")
	}
	challenge, err := c.receive(turnAllocate|0x0110, tx, nil)
	code := challenge[turnError]
	if err != nil || len(code) < 4 || code[2] != 4 || code[3] != 1 || len(challenge[turnNonce]) == 0 || string(challenge[turnRealm]) != realm {
		return errors.New("Expected a TURN authentication challenge. Check the UDP listener, realm and anonymous relay policy.")
	}
	// RFC 8489 9.2.2 long-term credentials. The TURN REST password is
	// short-lived, supplied by LiteCP, and never sent on the wire.
	key := md5.New()
	if _, err := key.Write([]byte(username + ":" + realm + ":" + password)); err != nil {
		return errors.New("This host policy does not support TURN long-term credential verification.")
	}
	c.key = key.Sum(nil)
	c.auth = []turnAttr{{turnUser, []byte(username)}, {turnRealm, []byte(realm)}, {turnNonce, challenge[turnNonce]}}
	response, err := c.request(turnAllocate, udp, ttl)
	if err != nil {
		var code turnAuthenticatedError
		if errors.As(err, &code) {
			return err
		}
		return errors.New("Authenticated TURN allocation failed. Check the shared secret, realm and server clock.")
	}
	c.relay = response[turnRelay]
	return nil
}

func (c *turnProbeClient) request(kind uint16, attrs ...turnAttr) (map[uint16][]byte, error) {
	tx, err := c.send(kind, attrs...)
	if err != nil {
		return nil, err
	}
	return c.receive(kind|0x0100, tx, c.key)
}

func (c *turnProbeClient) send(kind uint16, attrs ...turnAttr) ([]byte, error) {
	tx := make([]byte, 12)
	if _, err := rand.Read(tx); err != nil {
		return nil, err
	}
	key := c.key
	if kind == turnSend {
		key = nil // TURN indications carry neither credentials nor integrity attributes.
	} else {
		attrs = append(attrs, c.auth...)
	}
	packet := turnPacket(kind, tx, attrs, key)
	if err := c.conn.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		return nil, err
	}
	_, err := c.conn.Write(packet)
	return tx, err
}

func (c *turnProbeClient) receive(kind uint16, tx, key []byte) (map[uint16][]byte, error) {
	if err := c.conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return nil, err
	}
	var buf [4096]byte
	n, err := c.conn.Read(buf[:])
	if err != nil {
		return nil, err
	}
	if kind == turnAllocate|0x0100 && len(key) > 0 && n >= 20 && binary.BigEndian.Uint16(buf[:]) == turnAllocate|0x0110 {
		verified, err := readTurnPacket(buf[:n], turnAllocate|0x0110, tx, key)
		if code := verified[turnError]; err == nil && len(code) >= 4 {
			if code[2] == 4 && code[3] == 86 {
				return nil, turnAuthenticatedError(486)
			}
			if code[2] == 5 && code[3] == 8 {
				return nil, turnAuthenticatedError(508)
			}
		}
		return nil, errors.New("TURN authentication failed")
	}
	return readTurnPacket(buf[:n], kind, tx, key)
}

func turnPacket(kind uint16, tx []byte, attrs []turnAttr, key []byte) []byte {
	b := make([]byte, 20)
	binary.BigEndian.PutUint16(b, kind)
	binary.BigEndian.PutUint32(b[4:], turnCookie)
	copy(b[8:], tx)
	for _, a := range attrs {
		off := len(b)
		b = append(b, make([]byte, 4+(len(a.value)+3)&^3)...)
		binary.BigEndian.PutUint16(b[off:], a.kind)
		binary.BigEndian.PutUint16(b[off+2:], uint16(len(a.value)))
		copy(b[off+4:], a.value)
	}
	if len(key) > 0 {
		sig := turnIntegrityMAC(b, key)
		b = append(b, 0, turnIntegrity, 0, sha1.Size)
		b = append(b, sig...)
	}
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)-20))
	return b
}

func turnIntegrityMAC(prefix, key []byte) []byte {
	// RFC 8489 14.5: include the integrity attribute in the declared length
	// but authenticate only the preceding bytes. A fingerprint can follow it.
	binary.BigEndian.PutUint16(prefix[2:], uint16(len(prefix)-20+4+sha1.Size))
	mac := hmac.New(sha1.New, key)
	mac.Write(prefix)
	return mac.Sum(nil)
}

func readTurnPacket(b []byte, kind uint16, tx, key []byte) (map[uint16][]byte, error) {
	invalid := errors.New("Unexpected TURN response.")
	if len(b) < 20 || binary.BigEndian.Uint16(b) != kind || int(binary.BigEndian.Uint16(b[2:])) != len(b)-20 ||
		binary.BigEndian.Uint32(b[4:]) != turnCookie || (tx != nil && !bytes.Equal(tx, b[8:20])) {
		return nil, invalid
	}
	attrs := map[uint16][]byte{}
	for off := 20; off < len(b); {
		if off+4 > len(b) {
			return nil, invalid
		}
		tag := binary.BigEndian.Uint16(b[off:])
		size := int(binary.BigEndian.Uint16(b[off+2:]))
		next := off + 4 + ((size + 3) &^ 3)
		if next > len(b) {
			return nil, invalid
		}
		val := b[off+4 : off+4+size]
		if tag == turnIntegrity {
			if len(key) == 0 || !hmac.Equal(val, turnIntegrityMAC(b[:off], key)) {
				return nil, invalid
			}
			return attrs, nil // Never use unsigned attributes after MESSAGE-INTEGRITY.
		}
		if _, exists := attrs[tag]; !exists {
			attrs[tag] = val
		}
		off = next
	}
	if len(key) > 0 {
		return nil, invalid
	}
	return attrs, nil
}
