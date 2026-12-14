package main

import "fmt"

type hostingTechnologyEntry struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Report the website's configured stack without inspecting application files
// or sending host inventory, database credentials, or other websites' data.
func (s *System) hostingTechnologyStack(site Site, databaseCount int) []hostingTechnologyEntry {
	stack := []hostingTechnologyEntry{{"Web server", "Nginx"}}
	if site.AppType == "regular" {
		stack = append(stack, hostingTechnologyEntry{"Website type", applicationName(site.AppType)})
	} else if site.AppType == "wordpress" || site.AppType == "whmcs" {
		application := applicationName(site.AppType)
		if site.AppVersion != "" {
			application += " " + site.AppVersion
		}
		stack = append(stack, hostingTechnologyEntry{"Website application", application})
	}

	stack = append(stack, hostingTechnologyEntry{"Runtime", hostingTechnologyRuntime(site)})
	databaseValue := "None linked"
	if databaseCount > 0 {
		databaseLabel := "databases"
		if databaseCount == 1 {
			databaseLabel = "database"
		}
		databaseValue = fmt.Sprintf("%s · %d %s", s.hostingTechnologyDatabaseEngine(), databaseCount, databaseLabel)
	}
	stack = append(stack, hostingTechnologyEntry{"Database", databaseValue})

	cacheValue := "Disabled"
	if redisEnabled(site) {
		cacheValue = fmt.Sprintf("Enabled · %d MiB limit", site.Redis.MemoryMiB)
	}
	stack = append(stack, hostingTechnologyEntry{"Redis cache", cacheValue})

	dnsValue := "No managed zone"
	if site.DNSZone != nil && site.DNSZone.Domain == site.Domain {
		records := len(site.DNSZone.Records)
		recordLabel := "records"
		if records == 1 {
			recordLabel = "record"
		}
		dnsValue = fmt.Sprintf("Managed zone · %d %s", records, recordLabel)
	}
	stack = append(stack, hostingTechnologyEntry{"DNS", dnsValue})

	httpsValue := "No certificate configured"
	if site.SSL {
		httpsValue = "Certificate configured"
	}
	stack = append(stack, hostingTechnologyEntry{"HTTPS", httpsValue})

	switch site.WAFMode {
	case "detect":
		stack = append(stack, hostingTechnologyEntry{"Web application firewall", "Detection"})
	case "block":
		stack = append(stack, hostingTechnologyEntry{"Web application firewall", "Blocking"})
	}
	if site.Captcha != nil {
		switch site.Captcha.Mode {
		case "monitor":
			stack = append(stack, hostingTechnologyEntry{"CAPTCHA", "Monitoring"})
		case "challenge":
			stack = append(stack, hostingTechnologyEntry{"CAPTCHA", "Challenge"})
		case "auto":
			stack = append(stack, hostingTechnologyEntry{"CAPTCHA", "Automatic"})
		}
	}
	return stack
}

func hostingTechnologyRuntime(site Site) string {
	if site.Application == nil {
		if site.PHPVersion == "" {
			return "Not configured"
		}
		return "PHP " + site.PHPVersion
	}
	app := site.Application
	runtime := "Application"
	switch app.Language {
	case "node":
		runtime = "Node.js"
	case "python":
		runtime = "Python"
	case "ruby":
		runtime = "Ruby"
	}
	if app.Version != "" {
		runtime += " " + app.Version
	}
	if !app.Enabled {
		return runtime + " · Disabled"
	}
	if app.Stopped {
		return runtime + " · Stopped"
	}
	return runtime + " · Enabled"
}

func (s *System) hostingTechnologyDatabaseEngine() string {
	switch {
	case s.demo:
		return "MySQL"
	case unitFileExists("mariadb"):
		return "MariaDB"
	case unitFileExists("mysql"), unitFileExists("mysqld"):
		return "MySQL"
	default:
		return "MySQL-compatible"
	}
}
