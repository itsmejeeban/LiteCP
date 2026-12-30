package main

import (
	"crypto/sha256"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"
)

type alertCategory struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	subject     string // Email fallback for generic failures and older saved alerts.
}

const adminLoginAlertCategory = "admin-login"

var operationsAlertCategories = []alertCategory{
	{adminLoginAlertCategory, "Administrator sign-ins", "Email when an administrator successfully signs in to the LiteCP panel.", "Administrator sign-in"},
	{"backup", "Backup failures", "Scheduled or manual backup creation and remote upload failures.", "Backup operation failed"},
	{"restore", "Restore failures", "Website and folder imports that fail or require review.", "Restore operation failed"},
	{"backup-verification", "Backup integrity", "Retained backups that fail integrity verification.", "Backup verification failed"},
	{"snapshot", "System snapshot failures", "Snapshot creation, upload or restoration failures.", "System snapshot operation failed"},
	{"migration", "Migration failures", "Failed, interrupted or incomplete server migrations.", "Migration failed"},
	{"resource-limit", "Website resource limits", "CPU, memory, disk or process limits reached by a website.", "Website resource limit reached"},
	{"resource-enforcement", "Resource enforcement failures", "Website resource isolation or recovery needs attention.", "Resource enforcement failed"},
	{"server-cpu", "High server CPU", "Server CPU usage reaches 95%.", "High server CPU usage"},
	{"server-memory", "High server memory", "Server RAM usage reaches 90%.", "High server memory usage"},
	{"server-disk", "Low server disk space", "Server disk usage reaches 90%.", "Low server disk space"},
	{"service-health", "Service failures", "An expected hosting service is unavailable or an action fails.", "Service operation failed"},
	{"ssl", "SSL certificates", "Certificate installation failures, invalid certificates and expiry within 14 days.", "SSL certificate operation failed"},
	{"panel-update", "LiteCP update failures", "Panel update or rollback needs attention.", "Panel update failed"},
	{"system-update", "System update failures", "Operating system updates fail.", "System update failed"},
	{"mail", "Mail configuration failures", "Mailbox, delivery, webmail or mail configuration actions fail.", "Mail configuration failed"},
	{"dns", "DNS failures", "DNS zone, resolver or DNS service configuration fails.", "DNS configuration failed"},
	{"ftp", "FTP account failures", "FTP account or configuration actions fail.", "FTP account operation failed"},
	{"cron", "Cron management failures", "Website cron configuration, scheduling or a manual test fails.", "Cron job operation failed"},
	{"application", "Application runtime failures", "PHP, Node.js, Python, Ruby or Redis management fails.", "Application runtime operation failed"},
	{"database", "Database failures", "Database creation, import, credential or management actions fail.", "Database operation failed"},
	{"files", "File management failures", "Website or server file management actions fail.", "File operation failed"},
	{"security", "Security configuration failures", "Firewall, WAF, CAPTCHA, SELinux or protection configuration fails.", "Security configuration failed"},
	{"malware-scan", "Malware scan failures", "A website or server malware scan fails.", "Malware scan failed"},
	{"malware-detected", "Malware detections", "A scan reports potentially infected files.", "Potential malware detected"},
	{"file-integrity", "File integrity", "A monitored baseline changes or an integrity check fails.", "File integrity check needs attention"},
	{"panel-operation", "Other panel failures", "Other authenticated administrative operations fail on the server.", "Panel operation failed"},
}

func lookupAlertCategory(id string) (alertCategory, bool) {
	for _, c := range operationsAlertCategories {
		if c.ID == id {
			return c, true
		}
	}
	return alertCategory{}, false
}

func legacyOperationsCategory(id string) string {
	switch {
	case id == "cpu":
		return "server-cpu"
	case id == "memory":
		return "server-memory"
	case id == "disk":
		return "server-disk"
	case strings.HasPrefix(id, "service-"):
		return "service-health"
	case strings.HasPrefix(id, "ssl-"):
		return "ssl"
	case strings.HasPrefix(id, "backup-"):
		return "backup"
	case strings.HasPrefix(id, "verification-"):
		return "backup-verification"
	case strings.HasPrefix(id, "migration-"):
		return "migration"
	case strings.HasPrefix(id, "resource-"):
		return "resource-limit"
	default:
		return "panel-operation"
	}
}

func (s operationsSettings) alertRecipients() []string {
	values := s.EmailRecipients
	if values == nil && s.EmailTo != "" {
		values = []string{s.EmailTo}
	}
	result := []string{}
	seen := map[string]bool{}
	for _, address := range values {
		address = strings.TrimSpace(address)
		key := strings.ToLower(address)
		if !seen[key] {
			seen[key] = true
			result = append(result, address)
		}
	}
	return result
}

func validateAlertDelivery(s operationsSettings) error {
	// Validate every supplied value before normalization so malformed legacy
	// values cannot be hidden by an overriding recipient list.
	addresses := append([]string{}, s.EmailRecipients...)
	if s.EmailTo != "" {
		addresses = append(addresses, s.EmailTo)
	}
	if s.EmailFrom != "" {
		addresses = append(addresses, s.EmailFrom)
	}
	if len(s.EmailRecipients) > 20 {
		return fmt.Errorf("Add at most 20 email recipients")
	}
	for _, address := range addresses {
		parsed, err := mail.ParseAddress(address)
		if err != nil || parsed.Address != address || strings.ContainsAny(address, "\r\n") {
			return fmt.Errorf("Enter plain email addresses without display names or line breaks")
		}
	}
	if s.EmailEnabled && (len(s.alertRecipients()) == 0 || s.EmailFrom == "") {
		return fmt.Errorf("Email alerts require a sender and at least one recipient")
	}
	for category := range s.AlertRules {
		if _, ok := lookupAlertCategory(category); !ok {
			return fmt.Errorf("Unknown alert category %q", category)
		}
	}
	return nil
}

func (v operationsAlert) categoryID() string {
	if v.Category != "" {
		return v.Category
	}
	return legacyOperationsCategory(v.ID)
}

func (s operationsSettings) alertEmailEnabled(v operationsAlert) bool {
	if !s.EmailEnabled {
		return false
	}
	enabled, configured := s.AlertRules[v.categoryID()]
	return !configured || enabled
}

func (v operationsAlert) emailTitle() string {
	// Only short, printable event titles belong in the header. Details can
	// contain account names, IP addresses and diagnostics.
	title := strings.TrimSpace(v.Title)
	if v.Category != adminLoginAlertCategory && title != "" && title != "Administrative operation failed" &&
		len(title) <= 80 && strings.IndexFunc(title, unicode.IsControl) < 0 && !strings.Contains(title, "=?") {
		return title
	}
	if category, ok := lookupAlertCategory(v.categoryID()); ok {
		return category.subject
	}
	return "Panel notification"
}

type alertServer struct {
	Hostname string
	IP       string
}

func (s alertServer) String() string {
	return s.Hostname + " (" + s.IP + ")"
}

var alertHostnamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,253}$`)

func alertServerIdentity(hostname, address string) alertServer {
	if !alertHostnamePattern.MatchString(hostname) {
		hostname = "Unknown host"
	}
	ip := net.ParseIP(address)
	if ip == nil || !ip.IsGlobalUnicast() {
		return alertServer{hostname, "IP unavailable"}
	}
	return alertServer{hostname, ip.String()}
}

func operationsEmailSummary(alerts []operationsAlert) string {
	// Keep the existing delivery batch. Show each issue once, with a count
	// for repeated events and an overflow count for a long list of issues.
	counts := make(map[string]int)
	var titles []string
	for _, alert := range alerts {
		title := alert.emailTitle()
		if counts[title] == 0 {
			// Keep a sign-in visible even when many incidents are queued.
			if alert.Category == adminLoginAlertCategory {
				titles = append([]string{title}, titles...)
			} else {
				titles = append(titles, title)
			}
		}
		counts[title]++
	}
	if len(titles) == 0 {
		return "[LiteCP] Notification"
	}
	subject := "[LiteCP] "
	remaining := len(alerts)
	for i, title := range titles {
		count := counts[title]
		if count > 1 {
			title += fmt.Sprintf(" (%d)", count)
		}
		if i == 3 || len(subject)+len(title) > 108 {
			subject += fmt.Sprintf(" +%d more", remaining)
			break
		}
		if i > 0 {
			subject += " / "
		}
		subject += title
		remaining -= count
	}
	return subject
}

func operationsEmailCandidates(s operationsState, now time.Time) []operationsAlert {
	items := []operationsAlert{}
	for _, v := range s.Alerts {
		if v.Category == adminLoginAlertCategory && !v.LastEmail.IsZero() && v.EmailError == "" {
			continue
		}
		cooldown := 24 * time.Hour
		if v.EmailError != "" {
			cooldown = 5 * time.Minute
		}
		if v.ResolvedAt == nil && !v.Acknowledged && s.Settings.alertEmailEnabled(v) &&
			(v.LastEmail.IsZero() || now.Sub(v.LastEmail) >= cooldown) {
			items = append(items, v)
			if len(items) == 20 {
				break
			}
		}
	}
	return items
}

func (a *App) recordAdminLogin(token string, r *http.Request, method string) {
	address := "Unavailable"
	if ip := net.ParseIP(clientIP(r)); ip != nil {
		address = ip.String()
	}
	detail := fmt.Sprintf("Administrator signed in to LiteCP via %s at %s (UTC). Source IP: %s.",
		method, time.Now().UTC().Format("2006-01-02 15:04:05"), address)
	a.recordOperationsEvent(adminLoginAlertCategory, token, "Administrator signed in", detail, "info", "activities")
}

// Persist failures immediately so short-lived jobs are still notified by the
// browser-independent monitor after a panel restart. Keys identify a job or
// incident. Callers provide fixed summaries, never raw command output.
func (a *App) recordOperationsEvent(category, key, title, detail, severity, route string) {
	definition, known := lookupAlertCategory(category)
	if a.system == nil || a.system.dataDir == "" || !known {
		return
	}
	if title == "" {
		title = definition.subject
	}
	sum := sha256.Sum256([]byte(category + ":" + key))
	id := fmt.Sprintf("event-%x", sum[:16])
	now := time.Now().UTC()
	operationsMu.Lock()
	defer operationsMu.Unlock()
	s, err := a.readOperations()
	if err != nil {
		log.Print("LiteCP could not record an administrator alert")
		return
	}
	event := operationsAlert{
		ID: id, Category: category, Event: true, Title: title, Detail: detail,
		Severity: severity, Route: route, FirstSeen: now, LastSeen: now,
	}
	if category == adminLoginAlertCategory {
		retained := s.Alerts[:0]
		for _, alert := range s.Alerts {
			if alert.Category != category || now.Sub(alert.LastSeen) < 7*24*time.Hour {
				retained = append(retained, alert)
			}
		}
		s.Alerts = retained
		// Record every sign-in, but never queue an email for a sign-in that
		// happened while these notifications were disabled.
		if !s.Settings.alertEmailEnabled(event) {
			s.recordAlertOpened(event)
			if err := a.saveOperations(s); err != nil {
				log.Print("LiteCP could not persist an administrator sign-in alert")
			}
			return
		}
	}
	for i := range s.Alerts {
		if s.Alerts[i].ID == id {
			if s.Alerts[i].ResolvedAt != nil {
				s.Alerts[i] = event
				s.recordAlertOpened(event)
			}
			s.Alerts[i].LastSeen = now
			s.Alerts[i].ResolvedAt = nil
			if err := a.saveOperations(s); err != nil {
				log.Print("LiteCP could not persist an administrator alert")
			}
			return
		}
	}
	if len(s.Alerts) >= 10000 {
		log.Print("LiteCP administrator alert history is full")
		return
	}
	s.Alerts = append(s.Alerts, event)
	s.recordAlertOpened(event)
	if err := a.saveOperations(s); err != nil {
		log.Print("LiteCP could not persist an administrator alert")
	}
}

func operationsFailureCategory(path string) (string, string) {
	switch {
	case strings.Contains(path, "snapshot"):
		return "snapshot", "backups/system-snapshot"
	case strings.HasPrefix(path, "/api/system/hostname/ssl"):
		return "ssl", "settings/hostname"
	case strings.Contains(path, "ssl"):
		return "ssl", "website-ssl"
	case strings.HasPrefix(path, "/api/website-backups/restore"), strings.HasPrefix(path, "/api/backups/restore"):
		return "restore", "backups/restore"
	case strings.HasPrefix(path, "/api/backup-destinations"), strings.HasPrefix(path, "/api/backup-schedules"):
		return "backup", "backups/settings"
	case strings.HasPrefix(path, "/api/website-backups"), strings.HasPrefix(path, "/api/backups"):
		return "backup", "backups/history"
	case strings.HasPrefix(path, "/api/live-migrations"):
		return "migration", "migrations/pending"
	case strings.HasPrefix(path, "/api/migration"):
		return "restore", "migrations/pending"
	case strings.Contains(path, "resource"):
		return "resource-enforcement", "website-resource-limits"
	case strings.HasPrefix(path, "/api/system-update"):
		return "system-update", "system-updates"
	case strings.HasPrefix(path, "/api/update"):
		return "panel-update", "settings/update"
	case strings.Contains(path, "integrity"):
		return "file-integrity", "file-integrity"
	case strings.Contains(path, "scan") || strings.Contains(path, "malware"):
		return "malware-scan", "security"
	case strings.Contains(path, "database"):
		return "database", "databases"
	case strings.Contains(path, "file"):
		return "files", "file-manager"
	case strings.Contains(path, "dns") || strings.Contains(path, "resolvers"):
		return "dns", "website-dns"
	case strings.Contains(path, "ftp"):
		return "ftp", "website-ftp"
	case strings.Contains(path, "cron"):
		return "cron", "website-cron"
	case strings.Contains(path, "mail"):
		return "mail", "email/delivery"
	case strings.HasPrefix(path, "/api/services"):
		return "service-health", "services"
	case strings.Contains(path, "waf"), strings.Contains(path, "firewall"), strings.Contains(path, "security"), strings.Contains(path, "captcha"), strings.Contains(path, "brute-force"):
		return "security", "security-dashboard"
	case strings.Contains(path, "application"), strings.Contains(path, "php"), strings.Contains(path, "redis"):
		return "application", "applications"
	default:
		return "panel-operation", "operations"
	}
}

// Use fixed names for known actions. Never put the request path, parameters
// or response in mail.
var operationFailureTitles = map[string]string{
	"/api/access":                   "API access settings failed",
	"/api/activity-policy":          "Activity policy update failed",
	"/api/backup-destinations/test": "Backup destination test failed",
	"/api/developer-mode":           "Developer mode change failed",
	"/api/files/archive":            "File compression failed",
	"/api/files/extract":            "Archive extraction failed",
	"/api/files/upload":             "File upload failed",
	"/api/files/upload-url":         "File upload from URL failed",
	"/api/firewall/profiles":        "Firewall profile operation failed",
	"/api/hosting-accounts":         "Hosting account operation failed",
	"/api/operators":                "Operator account operation failed",
	"/api/panel-repair":             "Panel repair failed",
	"/api/password":                 "Administrator password change failed",
	"/api/settings":                 "Panel settings update failed",
	"/api/sites":                    "Website creation failed",
	"/api/sites/convert-whmcs":      "WHMCS conversion failed",
	"/api/sites/domain":             "Website domain change failed",
	"/api/sites/php":                "Website PHP version change failed",
	"/api/sites/php-health/run":     "PHP health check request failed",
	"/api/sites/php-settings":       "Website PHP settings update failed",
	"/api/sites/ssl":                "Website SSL installation failed",
	"/api/sites/suspension":         "Website suspension change failed",
	"/api/sites/wordpress/setup":    "WordPress setup failed",
	"/api/system/hostname":          "Hostname change failed",
	"/api/system/hostname/address":  "Hostname address update failed",
	"/api/system/hostname/postfix":  "Postfix hostname update failed",
	"/api/system/hostname/ssl":      "Hostname SSL operation failed",
	"/api/system/reboot":            "Server reboot request failed",
	"/api/website-backups/upload":   "Website backup upload failed",
	"/api/website-cron/run":         "Website cron run failed",
}

func (a *App) alertFailedOperation(r *http.Request, status int) {
	if status < 400 || status == 401 || status == 403 || status == 404 || status == 405 || status == 429 || strings.HasPrefix(r.URL.Path, "/api/operations") {
		return
	}
	category, route := operationsFailureCategory(r.URL.Path)
	// One incident per category/hour bounds repeated failures and excludes
	// request bodies, query strings, passwords and command diagnostics.
	key := category + time.Now().UTC().Format("2006-01-02T15")
	title := operationFailureTitles[r.URL.Path]
	if title == "" && r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/sites/") && category == "panel-operation" {
		title = "Website removal failed"
	}
	a.recordOperationsEvent(category, key, title,
		fmt.Sprintf("A %s request failed with HTTP %d. Review Recent Activities and the relevant panel section.", r.Method, status),
		"warning", route)
}
