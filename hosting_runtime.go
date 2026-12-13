package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const hostingAccountNginxGuard = "    disable_symlinks on;\n"

var hostingSiteIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func hostingAccountHostGuard(site Site) string {
	return "    if ($host != " + strings.ToLower(site.Domain) + ") { return 421; }\n"
}

// Delegated applications share the standard managed website's unprivileged
// runtime identity and storage boundary.
func hostingRuntimeEligible(site Site) bool {
	return hostingSiteIDPattern.MatchString(site.ID) &&
		domainPattern.MatchString(site.Domain) && site.Root == defaultSiteRoot(site.Domain) &&
		site.RuntimeUID >= 100000 && site.RuntimeUID <= 2147483647 &&
		site.RuntimeGID >= 100000 && site.RuntimeGID <= 2147483647 &&
		!resourceEnabled(site)
}

func (s *System) hostingBoundaryPath(site Site) string {
	return filepath.Join(s.dataDir, "hosting-boundaries", site.ID+".identity")
}

func hostingBoundaryIdentity(site Site) string {
	return fmt.Sprintf("%s\n%s\n%d\n%d\n%s\n", site.Domain, site.Root, site.RuntimeUID, site.RuntimeGID, site.PHPVersion)
}

func (s *System) hasHostingBoundary(site Site) bool {
	if s.dataDir == "" || !hostingSiteIDPattern.MatchString(site.ID) {
		return false
	}
	info, err := os.Lstat(s.hostingBoundaryPath(site))
	return err == nil && info.Mode().IsRegular() && (s.demo || info.Mode().Perm() == 0600 && updateCredentialRootOwned(info))
}

func (s *System) hostingAccountRuntimeReady(site Site) bool {
	return s.hostingAccountRuntimeIssue(site) == ""
}

func (s *System) hostingAccountRuntimeIssue(site Site) string {
	if !hostingRuntimeEligible(site) {
		return "website is no longer eligible for hosting account access"
	}
	if !s.hasHostingBoundary(site) {
		return "hosting identity file is missing or unsafe"
	}
	if site.Application != nil && validateApplicationHosting(site, *site.Application) != nil {
		return "website application configuration is invalid"
	}
	identity, err := os.ReadFile(s.hostingBoundaryPath(site))
	if err != nil || string(identity) != hostingBoundaryIdentity(site) {
		return "hosting identity does not match the current domain, root, runtime user or PHP version"
	}
	if s.demo {
		return ""
	}
	_, config, err := s.readHostingNginx(site)
	if err != nil {
		return "managed Nginx configuration is missing or unsafe"
	}
	protected, err := protectHostingNginx(string(config), site, s.sitePHPSocket(site))
	if err != nil {
		return "Nginx hosting isolation check failed: " + err.Error()
	}
	if protected != string(config) {
		return "managed Nginx configuration is missing hosting isolation directives"
	}
	if !hostingHardlinksProtected() {
		return "Linux hardlink protection is unavailable"
	}
	if site.Application == nil {
		pool, err := os.ReadFile(s.phpPoolConfigPath(site))
		if err != nil || string(pool) != s.phpPoolConfigWithTuning(site, string(pool)) {
			return "PHP pool does not match the managed hosting runtime"
		}
	}
	return ""
}

func (s *System) prepareHostingAccount(ctx context.Context, site Site, sites []Site) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if !hostingRuntimeEligible(site) {
		return errors.New("hosting accounts require a standard managed PHP website with an isolated runtime under /home/litecp")
	}
	if !hostingRuntimeExclusive(site, sites) {
		return errors.New("website shares a storage or runtime identity with another website")
	}
	if site.Application != nil && site.Application.Enabled && !s.hasHostingBoundary(site) {
		return errors.New("disable the website runtime before enabling hosting account access")
	}
	if site.Application != nil {
		if err := validateApplicationHosting(site, *site.Application); err != nil {
			return err
		}
	}
	if !s.demo {
		if s.usesPHP73Container(site.PHPVersion) {
			return errors.New("hosting account isolation is unavailable for the shared PHP 7.3 container")
		}
		_, err := user.LookupId(strconv.Itoa(site.RuntimeUID))
		var unknownUser user.UnknownUserIdError
		if !errors.As(err, &unknownUser) {
			return errors.New("website runtime UID is assigned to a host user or could not be verified")
		}
		_, err = user.LookupGroupId(strconv.Itoa(site.RuntimeGID))
		var unknownGroup user.UnknownGroupIdError
		if !errors.As(err, &unknownGroup) {
			return errors.New("website runtime GID is assigned to a host group or could not be verified")
		}
		resolved, err := filepath.EvalSymlinks(site.Root)
		if err != nil || resolved != site.Root {
			return errors.New("website document root must be a canonical directory without symlinks")
		}
		if err = checkHostingFilesystem(ctx, site); err != nil {
			return err
		}
		configPath, config, err := s.readHostingNginx(site)
		if err != nil {
			return err
		}
		protected, err := protectHostingNginx(string(config), site, s.sitePHPSocket(site))
		if err != nil {
			return err
		}
		if site.Application == nil {
			if err = s.ensureSitePHPPool(ctx, site); err != nil {
				return fmt.Errorf("verify isolated website PHP runtime: %w", err)
			}
		}
		// Also reload an already protected file in case it was edited while
		// an older configuration was still active in the workers.
		if err = writeApplicationRoutingFile(ctx, configPath, []byte(protected)); err != nil {
			return fmt.Errorf("make website Nginx symlink protection active: %w", err)
		}
	}
	marker := s.hostingBoundaryPath(site)
	if err := os.MkdirAll(filepath.Dir(marker), 0700); err != nil {
		return err
	}
	return writeAtomic(marker, []byte(hostingBoundaryIdentity(site)), 0600)
}

func (s *System) readHostingNginx(site Site) (string, []byte, error) {
	configPath, enabledPath := s.nginxPaths(site.Domain)
	if enabledPath != "" {
		enabled, err := filepath.EvalSymlinks(enabledPath)
		if err != nil || enabled != configPath {
			return "", nil, errors.New("website routing is not enabled through its managed Nginx configuration")
		}
	}
	info, err := os.Lstat(configPath)
	if err != nil || !info.Mode().IsRegular() || !updateCredentialRootOwned(info) || info.Mode().Perm()&0022 != 0 || info.Size() > 1<<20 {
		return "", nil, errors.New("website Nginx configuration must be a root-owned regular file under 1 MiB")
	}
	config, err := os.ReadFile(configPath)
	if err != nil {
		return "", nil, fmt.Errorf("read website Nginx configuration: %w", err)
	}
	return configPath, config, nil
}

func hostingRuntimeExclusive(site Site, sites []Site) bool {
	for _, other := range sites {
		if other.ID != site.ID && (other.RuntimeUID == site.RuntimeUID || other.RuntimeGID == site.RuntimeGID ||
			(other.Root != "" && (pathWithinRoot(site.Root, other.Root) || pathWithinRoot(other.Root, site.Root))) ||
			safeSiteID(other.ID) == safeSiteID(site.ID)) {
			return false
		}
	}
	return true
}

// Protect only this website's HTTP and HTTPS server blocks, preserving the
// original routing and TLS directives byte-for-byte. Refuse configurations
// that cannot be checked for cross-site routing and symlink overrides.
func protectHostingNginx(content string, site Site, socket string) (string, error) {
	type serverBlock struct {
		start                 int
		domain, symlink, host bool
	}
	var blocks []serverBlock
	var captchaBlocks [][]int
	if captchaEnabled(site) {
		expected := captchaNginxBlock(site)
		for _, bounds := range captchaManagedBlock.FindAllStringIndex(content, -1) {
			if content[bounds[0]:bounds[1]] == expected {
				captchaBlocks = append(captchaBlocks, bounds)
			}
		}
	}
	depth, roots, pools, scripts, proxies := 0, 0, 0, 0, 0
	inACMELocation := false
	hostGuard := hostingAccountHostGuard(site)
	err := walkHostingNginx(content, func(args []string, end byte, offset int) error {
		if end == '}' {
			depth--
			if depth == 1 {
				inACMELocation = false
			}
			if depth < 0 {
				return errors.New("unbalanced Nginx configuration")
			}
			return nil
		}
		if depth == 0 {
			if end != '{' || len(args) != 1 || args[0] != "server" {
				return errors.New("expected managed Nginx server blocks")
			}
			start := offset + 1
			// A host guard must precede every other rewrite or return in
			// this server block, including redirect and default vhosts.
			first := strings.TrimLeft(content[start:], " \t\r\n")
			first = strings.TrimLeft(strings.TrimPrefix(first, strings.TrimSpace(hostingAccountNginxGuard)), " \t\r\n")
			hasHostGuard := strings.HasPrefix(first, strings.TrimSpace(hostGuard))
			blocks = append(blocks, serverBlock{start: start, host: hasHostGuard})
		} else {
			block := &blocks[len(blocks)-1]
			single := func(value string) bool { return len(args) == 2 && args[1] == value }
			switch args[0] {
			case "location":
				if depth == 1 && end == '{' {
					inACMELocation = len(args) == 3 && args[1] == "^~" && args[2] == websiteACMEPath
				}
			case "server_name":
				if depth != 1 || !single(site.Domain) {
					return errors.New("Nginx server names do not match the website domain")
				}
				block.domain = true
			case "root":
				if inACMELocation && depth == 2 && single(hostingACMEWebroot(site)) {
					break
				}
				if !single(filepath.ToSlash(site.Root)) {
					return errors.New("Nginx root differs from the website document root")
				}
				roots++
			case "fastcgi_pass":
				if !single("unix:" + socket) {
					return errors.New("Nginx is not using the website's isolated PHP runtime")
				}
				pools++
			case "fastcgi_param":
				if len(args) >= 2 && args[1] == "SCRIPT_FILENAME" {
					if len(args) != 3 || args[2] != "$document_root$fastcgi_script_name" {
						return errors.New("Nginx uses an unsupported PHP script path")
					}
					scripts++
				}
			case "proxy_pass":
				managedCaptchaProxy := false
				for _, bounds := range captchaBlocks {
					if depth == 2 && offset > bounds[0] && offset < bounds[1] {
						managedCaptchaProxy = true
						break
					}
				}
				if managedCaptchaProxy {
					break
				}
				if site.Application == nil || site.Application.Port < 20000 || site.Application.Port >= 40000 ||
					!single(fmt.Sprintf("http://127.0.0.1:%d", site.Application.Port)) {
					return errors.New("Nginx proxy does not match the website's isolated application")
				}
				proxies++
			case "include":
				if !single("fastcgi_params") && !single("/etc/nginx/fastcgi_params") {
					return errors.New("custom Nginx includes require administrator review")
				}
			case "disable_symlinks":
				if !single("on") {
					return errors.New("Nginx contains a symlink protection override")
				}
				if depth == 1 {
					block.symlink = true
				}
			case "alias":
				return errors.New("custom Nginx aliases require administrator review")
			case "autoindex", "random_index", "dav_methods":
				if !single("off") {
					return errors.New("Nginx enables a module that bypasses symlink checks")
				}
			}
		}
		if end == '{' {
			depth++
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if depth != 0 || len(blocks) == 0 || roots == 0 {
		return "", errors.New("cannot verify the managed Nginx routing for this website")
	}
	if site.Application == nil {
		if pools == 0 || scripts == 0 {
			return "", errors.New("cannot verify the managed PHP routing for this website")
		}
	} else {
		running := site.Application.Enabled && !site.Application.Stopped
		if pools != 0 || scripts != 0 || running && proxies != 1 || !running && proxies != 0 {
			return "", errors.New("cannot verify the managed application routing for this website")
		}
	}
	var output strings.Builder
	last := 0
	for _, block := range blocks {
		if !block.domain {
			return "", errors.New("Nginx server block has no website domain")
		}
		if !block.host || !block.symlink {
			output.WriteString(content[last:block.start])
			output.WriteByte('\n')
			if !block.host {
				output.WriteString(hostGuard)
			}
			if !block.symlink {
				output.WriteString(hostingAccountNginxGuard)
			}
			last = block.start
		}
	}
	output.WriteString(content[last:])
	return output.String(), nil
}

// Nginx tokens can contain quoted braces, escaped whitespace and comments.
// Track directive boundaries without rewriting any original token.
func walkHostingNginx(content string, visit func([]string, byte, int) error) error {
	var args []string
	var token strings.Builder
	var quote byte
	inToken := false
	finish := func() {
		if inToken {
			args = append(args, token.String())
			token.Reset()
			inToken = false
		}
	}
	for i := 0; i < len(content); i++ {
		value := content[i]
		if value == '\\' && i+1 < len(content) {
			inToken = true
			token.WriteByte(value)
			i++
			token.WriteByte(content[i])
			continue
		}
		if quote != 0 {
			if value == quote {
				quote = 0
			} else {
				token.WriteByte(value)
			}
			continue
		}
		switch value {
		case '\'', '"':
			quote, inToken = value, true
		case '#':
			finish()
			for i+1 < len(content) && content[i+1] != '\n' {
				i++
			}
		case ' ', '\t', '\r', '\n':
			finish()
		case '$':
			inToken = true
			token.WriteByte('$')
			if i+1 < len(content) && content[i+1] == '{' {
				end := strings.IndexByte(content[i+2:], '}')
				if end < 0 {
					return errors.New("unterminated Nginx variable")
				}
				end += i + 2
				token.WriteString(content[i+1 : end+1])
				i = end
			}
		case '{', '}', ';':
			finish()
			if (value == '}') != (len(args) == 0) {
				return errors.New("invalid Nginx directive")
			}
			if err := visit(args, value, i); err != nil {
				return err
			}
			args = args[:0]
		default:
			inToken = true
			token.WriteByte(value)
		}
	}
	if quote != 0 || inToken || len(args) != 0 {
		return errors.New("unterminated Nginx directive")
	}
	return nil
}
