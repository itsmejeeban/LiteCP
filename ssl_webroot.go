package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var sslServerStart = regexp.MustCompile(`(?m)^\s*server\s*\{`)

const websiteACMEPath = "/.well-known/acme-challenge/"

func hostingACMEWebroot(site Site) string {
	return filepath.ToSlash(filepath.Join("/var/www/litecp/.acme", site.Domain))
}

func websiteACMELocation(root string) string {
	rootDirective := ""
	if root != "" {
		rootDirective = " root " + root + ";"
	}
	return "location ^~ " + websiteACMEPath + " {" + rootDirective + " auth_basic off; allow all; try_files $uri =404; }"
}

func websiteCertificatePaths(domain string) (cert, key string) {
	certDir := filepath.Join("/etc/letsencrypt/live", domain)
	return filepath.ToSlash(filepath.Join(certDir, "fullchain.pem")), filepath.ToSlash(filepath.Join(certDir, "privkey.pem"))
}

func sslServerInsertion(content string, start int, site Site) int {
	// Delegated hosts must reject other hostnames before any HTTP redirect.
	host := strings.TrimSpace(hostingAccountHostGuard(site))
	symlinks := strings.TrimSpace(hostingAccountNginxGuard)
	rest := content[start:]
	for {
		trimmed := strings.TrimLeft(rest, " \t\r\n")
		switch {
		case strings.HasPrefix(trimmed, host):
			rest = trimmed[len(host):]
		case strings.HasPrefix(trimmed, symlinks):
			rest = trimmed[len(symlinks):]
		default:
			return len(content) - len(rest)
		}
	}
}

func webrootSSLConfig(content string, site Site, activate bool, protectedRoot ...string) (string, error) {
	guard := ""
	if index := strings.Index(content, suspensionTLSMarker); index >= 0 {
		guard = content[index:]
		content = content[:index]
	}
	starts := sslServerStart.FindAllStringIndex(content, -1)
	if len(starts) == 0 || (len(starts) != 1 && !strings.Contains(content, "ssl_certificate ")) {
		return "", errors.New("SSL setup requires one managed server block; review existing Nginx configuration before retrying")
	}
	if len(protectedRoot) > 0 {
		if len(starts) != 1 {
			return "", errors.New("hosting account SSL requires a single managed Nginx server block")
		}
		location := websiteACMELocation(protectedRoot[0])
		if !strings.Contains(content, location) {
			switch {
			case strings.Contains(content, websiteACMELocation("")):
				content = strings.Replace(content, websiteACMELocation(""), location, 1)
			case strings.Contains(content, suspensionACME):
				content = strings.Replace(content, suspensionACME, "    "+location+"\n", 1)
			case suspensionACMELocation.MatchString(content):
				return "", errors.New("review the custom ACME challenge location before managing website SSL")
			default:
				at := sslServerInsertion(content, starts[0][1], site)
				content = content[:at] + "\n    " + location + "\n" + content[at:]
			}
		}
	} else if !strings.Contains(content, websiteACMEPath) {
		at := starts[0][1]
		content = content[:at] + "\n    " + websiteACMELocation("") + "\n" + content[at:]
	}
	if !activate {
		return content + guard, nil
	}
	cert, key := websiteCertificatePaths(site.Domain)
	if strings.Contains(content, "ssl_certificate ") {
		// Keep existing TLS routing and renew only this domain's certificate.
		if !strings.Contains(content, cert) || !strings.Contains(content, key) {
			return "", errors.New("existing TLS configuration uses different certificate paths; review before replacing")
		}
		return content, nil
	}
	at := sslServerInsertion(content, sslServerStart.FindStringIndex(content)[1], site)
	tls := fmt.Sprintf("\n    listen 443 ssl;\n    listen [::]:443 ssl;\n    ssl_certificate %s;\n    ssl_certificate_key %s;\n    set $litecp_ssl_route \"$scheme:$uri\";\n    if ($litecp_ssl_route ~ ^http:(?!/[.]well-known/acme-challenge/)) { return 301 https://$host$request_uri; }\n", cert, key)
	return content[:at] + tls + content[at:], nil
}

func prepareHostingACMEWebroot(site Site) (string, error) {
	webroot := hostingACMEWebroot(site)
	for _, dir := range []string{"/var", "/var/www", "/var/www/litecp", filepath.Dir(webroot), webroot,
		filepath.Join(webroot, ".well-known"), filepath.Join(webroot, ".well-known", "acme-challenge")} {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			if err = os.Mkdir(dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
				return "", err
			}
			info, err = os.Lstat(dir)
		}
		if err != nil || !info.IsDir() || !updateCredentialRootOwned(info) || info.Mode().Perm()&0022 != 0 {
			return "", errors.New("ACME challenge directories must be root-owned and protected from website writes")
		}
	}
	return webroot, nil
}

func (s *System) enableWebrootSSL(ctx context.Context, site Site, email string, renew bool) error {
	configPath, _ := s.nginxPaths(site.Domain)
	original, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	var savedPath, savedTLS string
	if resourceEnabled(site) {
		savedPath = filepath.Join(resourceDirectory(site.ID), "previous-nginx.conf")
		saved, readErr := os.ReadFile(savedPath)
		if readErr != nil {
			return fmt.Errorf("read resource recovery routing: %w", readErr)
		}
		savedTLS, err = webrootSSLConfig(string(saved), site, true)
		if err != nil {
			return err
		}
	}
	webroot := site.Root
	var protectedRoot []string
	if s.hasHostingBoundary(site) {
		webroot, err = prepareHostingACMEWebroot(site)
		if err != nil {
			return err
		}
		protectedRoot = []string{webroot}
	}
	challenge, err := webrootSSLConfig(string(original), site, false, protectedRoot...)
	if err != nil {
		return err
	}
	if protectedRoot != nil {
		checked, err := protectHostingNginx(challenge, site, s.sitePHPSocket(site))
		if err != nil || checked != challenge {
			return errors.New("SSL challenge routing would invalidate the hosting account's isolation")
		}
	}
	apply := func(content string) error {
		if err := writeAtomic(configPath, []byte(content), 0644); err != nil {
			return err
		}
		if _, err := runCommand(ctx, 15*time.Second, "nginx", "-t"); err != nil {
			return err
		}
		_, err := runCommand(ctx, 15*time.Second, "systemctl", "reload", "nginx")
		return err
	}
	rollback := func(cause error) error {
		if err := writeAtomic(configPath, original, 0644); err != nil {
			return fmt.Errorf("SSL setup failed: %v; configuration rollback failed: %w", cause, err)
		}
		recovery, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := runCommand(recovery, 10*time.Second, "nginx", "-t"); err != nil {
			return fmt.Errorf("SSL setup failed: %v; rollback validation failed: %w", cause, err)
		}
		if _, err := runCommand(recovery, 15*time.Second, "systemctl", "reload", "nginx"); err != nil {
			return fmt.Errorf("SSL setup failed: %v; rollback reload failed: %w", cause, err)
		}
		return cause
	}
	if err := apply(challenge); err != nil {
		return rollback(err)
	}
	args := []string{"certonly", "--webroot", "--webroot-path", webroot, "--cert-name", site.Domain, "--domain", site.Domain, "--non-interactive", "--agree-tos", "--email", email, "--deploy-hook", "systemctl reload nginx"}
	if renew {
		args = append(args, "--force-renewal")
	}
	if _, err := runCommand(ctx, 180*time.Second, "certbot", args...); err != nil {
		return rollback(err)
	}
	active, err := webrootSSLConfig(challenge, site, true, protectedRoot...)
	if err != nil {
		return rollback(err)
	}
	if protectedRoot != nil {
		checked, err := protectHostingNginx(active, site, s.sitePHPSocket(site))
		if err != nil || checked != active {
			return rollback(errors.New("SSL routing would invalidate the hosting account's isolation"))
		}
	}
	if err := apply(active); err != nil {
		return rollback(err)
	}
	if savedPath != "" {
		if err := writeAtomic(savedPath, []byte(savedTLS), 0600); err != nil {
			return rollback(fmt.Errorf("save TLS in resource recovery routing: %w", err))
		}
	}
	return nil
}
