package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type coturnConfig struct {
	Hostname     string `json:"hostname"`
	Realm        string `json:"realm"`
	ListenIP     string `json:"listenIP"`
	PublicIP     string `json:"publicIP"`
	Port         int    `json:"port"`
	TLSPort      int    `json:"tlsPort"`
	RelayMin     int    `json:"relayMin"`
	RelayMax     int    `json:"relayMax"`
	FirewallZone string `json:"firewallZone,omitempty"`
}

func coturnIP(s string) net.IP {
	ip := net.ParseIP(s)
	if ip.To4() == nil || ip.String() != s || !ip.IsGlobalUnicast() {
		return nil
	}
	return ip
}

func defaultCoturnConfig(ctx context.Context) coturnConfig {
	host, _ := os.Hostname()
	host = strings.ToLower(host)
	if !validPanelSSLHostname(host) {
		host = ""
	}
	c := coturnConfig{Hostname: host, Realm: host, ListenIP: primaryIP(), Port: 3478, TLSPort: 5349, RelayMin: 49152, RelayMax: 49999}
	if publicDownloadIP(coturnIP(c.ListenIP)) {
		c.PublicIP = c.ListenIP
		return c
	}
	// A NAT gateway's outbound address is only a suggestion. Never apply it
	// without showing the administrator the address first.
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.ipify.org", nil)
	if err != nil {
		return c
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return c
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		b, err := io.ReadAll(io.LimitReader(resp.Body, 64))
		ip := strings.TrimSpace(string(b))
		if err == nil && publicDownloadIP(coturnIP(ip)) {
			c.PublicIP = ip
		}
	}
	return c
}

func (c coturnConfig) validate() error {
	if !validPanelSSLHostname(c.Hostname) || !validPanelSSLHostname(c.Realm) {
		return errors.New("Enter a fully qualified DNS name for the hostname and realm.")
	}
	if coturnIP(c.ListenIP) == nil || !publicDownloadIP(coturnIP(c.PublicIP)) {
		return errors.New("Enter a local IPv4 address and a publicly routable IPv4 address.")
	}
	if c.Port < 1024 || c.TLSPort < 1024 || c.Port > 65535 || c.TLSPort > 65535 || c.Port == c.TLSPort {
		return errors.New("Use distinct listening ports between 1024 and 65535.")
	}
	if c.RelayMin < 1024 || c.RelayMax < c.RelayMin || c.RelayMax > 65535 || c.RelayMax-c.RelayMin < 15 || c.RelayMax-c.RelayMin >= 16384 {
		return errors.New("Choose a relay range of 16 to 16384 ports between 1024 and 65535.")
	}
	for _, p := range []int{c.Port, c.TLSPort} {
		if p >= c.RelayMin && p <= c.RelayMax {
			return errors.New("Keep listening ports outside the relay range.")
		}
	}
	if c.FirewallZone != "" && !coturnZoneName.MatchString(c.FirewallZone) {
		return errors.New("Invalid managed firewall zone.")
	}
	return nil
}

func (c coturnConfig) urls() []string {
	return []string{
		fmt.Sprintf("stun:%s:%d", c.Hostname, c.Port),
		fmt.Sprintf("turn:%s:%d?transport=udp", c.Hostname, c.Port),
		fmt.Sprintf("turn:%s:%d?transport=tcp", c.Hostname, c.Port),
		fmt.Sprintf("turns:%s:%d?transport=tcp", c.Hostname, c.TLSPort)}
}

// LiteCP gives panel certificates a hashed Certbot lineage. Websites use
// the exact domain. Only accept a matching key and a trusted, current chain.
func coturnCertificate(host string) (string, error) {
	if validPanelSSLHostname(host) {
		for _, lineage := range []string{fmt.Sprintf("litecp-panel-%x", sha256.Sum256([]byte(host))), host} {
			dir := filepath.Join("/etc/letsencrypt/live", lineage)
			pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "fullchain.pem"), filepath.Join(dir, "privkey.pem"))
			if err != nil {
				continue
			}
			leaf, err := x509.ParseCertificate(pair.Certificate[0])
			if err != nil {
				continue
			}
			chain := x509.NewCertPool()
			for _, raw := range pair.Certificate[1:] {
				if crt, e := x509.ParseCertificate(raw); e == nil {
					chain.AddCert(crt)
				}
			}
			if _, err = leaf.Verify(x509.VerifyOptions{DNSName: host, Intermediates: chain}); err == nil {
				return dir, nil
			}
		}
	}
	return "", errors.New("Install a valid certificate for this hostname in Server hostname > Hostname SSL or Websites > SSL, then try again.")
}

var coturnSecretPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{43}$`)

// TURN REST uses an expiry-prefixed username and Base64 HMAC-SHA1.
func coturnCredentials(secret string, expiry time.Time) (string, string, error) {
	id, err := randomToken(12)
	if err != nil || !coturnSecretPattern.MatchString(secret) {
		return "", "", errors.New("Could not generate temporary TURN credentials.")
	}
	user := fmt.Sprintf("%d:%s", expiry.Unix(), id)
	if _, err := sha1.New().Write(nil); err != nil {
		return "", "", errors.New("TURN credentials require HMAC-SHA1 support in the host policy.")
	}
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write([]byte(user))
	return user, base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (c coturnConfig) render(secret string) (string, error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	if !coturnSecretPattern.MatchString(secret) {
		return "", errors.New("Invalid TURN authentication secret.")
	}
	external := c.PublicIP
	if c.ListenIP != c.PublicIP {
		external += "/" + c.ListenIP
	}
	// The worker adds negative CLI/DTLS flags only for older packages.
	// Coturn treats :: as a wildcard across address families. Begin at ::1.
	// TCP/TLS client transports use UDP relay allocations. Disable RFC 6062
	// TCP peers and DTLS. Never allow peers on local infrastructure networks.
	return fmt.Sprintf(`# Managed by LiteCP
listening-ip=%s
relay-ip=%s
external-ip=%s
listening-port=%d
tls-listening-port=%d
min-port=%d
max-port=%d
realm=%s
use-auth-secret
static-auth-secret=%s
fingerprint
stale-nonce=600
total-quota=%d
user-quota=12
no-tcp-relay
no-dynamic-ip-list
no-dynamic-realms
no-multicast-peers
no-software-attribute
denied-peer-ip=0.0.0.0-0.255.255.255
denied-peer-ip=10.0.0.0-10.255.255.255
denied-peer-ip=100.64.0.0-100.127.255.255
denied-peer-ip=127.0.0.0-127.255.255.255
denied-peer-ip=169.254.0.0-169.254.255.255
denied-peer-ip=172.16.0.0-172.31.255.255
denied-peer-ip=192.0.0.0-192.0.0.255
denied-peer-ip=192.168.0.0-192.168.255.255
denied-peer-ip=198.18.0.0-198.19.255.255
denied-peer-ip=224.0.0.0-255.255.255.255
denied-peer-ip=::1-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff
cert=/run/litecp-coturn/fullchain.pem
pkey=/run/litecp-coturn/privkey.pem
pidfile=/tmp/turnserver.pid
log-file=stdout
`, c.ListenIP, c.ListenIP, external, c.Port, c.TLSPort, c.RelayMin, c.RelayMax, c.Realm, secret, c.RelayMax-c.RelayMin+1), nil
}
