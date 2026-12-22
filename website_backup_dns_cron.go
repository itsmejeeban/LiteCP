package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	websiteBackupDNSPart         = "dns.json"
	websiteBackupCronPart        = "cron.json"
	websiteBackupDefinitionLimit = 3 << 20
)

type websiteBackupDNSDefinition struct {
	SiteID string         `json:"siteId"`
	Domain string         `json:"domain"`
	Zone   WebsiteDNSZone `json:"zone"`
}

type websiteBackupCronDefinition struct {
	SiteID  string                        `json:"siteId"`
	Domain  string                        `json:"domain"`
	Jobs    []WebsiteCronJob              `json:"jobs"`
	BuiltIn *websiteBackupApplicationCron `json:"builtIn,omitempty"`
}

type websiteBackupApplicationCron struct {
	AppType string `json:"appType"`
	Enabled bool   `json:"enabled"`
}

// Collect managed definitions rather than generated system configuration.
// The caller decides whether a hosting user is allowed to export the site's DNS zone.
func (s *System) exportWebsiteBackupServiceDefinitions(ctx context.Context, site Site, includeDNS bool) (map[string][]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !websiteCronID.MatchString(site.ID) || !domainPattern.MatchString(site.Domain) {
		return nil, errors.New("invalid website identity for service backup")
	}
	parts := make(map[string][]byte)
	if includeDNS && site.DNSZone != nil {
		zone := *site.DNSZone
		dns := websiteBackupDNSDefinition{SiteID: site.ID, Domain: site.Domain, Zone: zone}
		if err := validateWebsiteBackupDNS(dns); err != nil {
			return nil, fmt.Errorf("capture website DNS: %w", err)
		}
		data, err := marshalWebsiteBackupDefinition(dns)
		if err != nil {
			return nil, fmt.Errorf("capture website DNS: %w", err)
		}
		parts[websiteBackupDNSPart] = data
	}
	jobs, err := s.websiteCronJobs(site.ID)
	if err != nil {
		return nil, fmt.Errorf("read website cron definitions: %w", err)
	}
	cron := websiteBackupCronDefinition{SiteID: site.ID, Domain: site.Domain, Jobs: jobs}
	if applicationCronTarget(site) != "" {
		cron.BuiltIn = &websiteBackupApplicationCron{AppType: site.AppType, Enabled: site.Cron}
	}
	if len(cron.Jobs) > 0 || cron.BuiltIn != nil {
		data, err := marshalWebsiteBackupDefinition(cron)
		if err != nil {
			return nil, fmt.Errorf("capture website cron: %w", err)
		}
		parts[websiteBackupCronPart] = data
	}
	return parts, nil
}

func marshalWebsiteBackupDefinition(definition any) ([]byte, error) {
	data, err := json.Marshal(definition)
	if err != nil {
		return nil, err
	}
	if len(data) > websiteBackupDefinitionLimit {
		return nil, errors.New("website backup service definition is too large")
	}
	return data, nil
}

func decodeWebsiteBackupDefinition(data []byte, destination any) error {
	if len(data) == 0 || len(data) > websiteBackupDefinitionLimit {
		return errors.New("invalid website backup service definition size")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return errors.New("invalid website backup service definition")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("unexpected data in website backup service definition")
	}
	return nil
}

func validateWebsiteBackupDNS(dns websiteBackupDNSDefinition) error {
	if !websiteCronID.MatchString(dns.SiteID) || !domainPattern.MatchString(dns.Domain) ||
		!strings.EqualFold(dns.Domain, dns.Zone.Domain) {
		return errors.New("DNS definition belongs to a different website")
	}
	return validateWebsiteDNS(strings.ToLower(dns.Domain), dns.Zone.Records)
}

func decodeWebsiteBackupDNS(data []byte) (websiteBackupDNSDefinition, error) {
	var dns websiteBackupDNSDefinition
	if err := decodeWebsiteBackupDefinition(data, &dns); err != nil {
		return dns, err
	}
	return dns, validateWebsiteBackupDNS(dns)
}

func decodeWebsiteBackupCron(data []byte) (websiteBackupCronDefinition, error) {
	var cron websiteBackupCronDefinition
	if err := decodeWebsiteBackupDefinition(data, &cron); err != nil {
		return cron, err
	}
	if !websiteCronID.MatchString(cron.SiteID) || !domainPattern.MatchString(cron.Domain) ||
		len(cron.Jobs) > 100 || len(cron.Jobs) == 0 && cron.BuiltIn == nil {
		return cron, errors.New("invalid website cron backup")
	}
	if cron.BuiltIn != nil && applicationCronTarget(Site{AppType: cron.BuiltIn.AppType}) == "" {
		return cron, errors.New("invalid built-in cron application")
	}
	seen := make(map[string]bool, len(cron.Jobs))
	for _, job := range cron.Jobs {
		if job.SiteID != cron.SiteID || !websiteCronID.MatchString(job.ID) || seen[job.ID] {
			return cron, errors.New("invalid or duplicate cron job in website backup")
		}
		if err := validateWebsiteCronJob(job); err != nil {
			return cron, fmt.Errorf("invalid cron job in website backup: %w", err)
		}
		seen[job.ID] = true
	}
	return cron, nil
}

// The archive website ID is compared with the manifest. The destination must
// have the same domain, but can have a different ID on another server.
func (a *App) websiteBackupServiceTarget(site Site, sourceSiteID, definitionSiteID, definitionDomain string) (Site, error) {
	if sourceSiteID != definitionSiteID || !websiteCronID.MatchString(sourceSiteID) {
		return Site{}, errors.New("service definition does not match its backup website")
	}
	current := a.store.SiteByID(site.ID)
	if current == nil || !strings.EqualFold(current.Domain, site.Domain) || !strings.EqualFold(current.Domain, definitionDomain) {
		return Site{}, errors.New("service restore requires a website with the exact backed-up domain")
	}
	return *current, nil
}

func (a *App) restoreWebsiteBackupDNS(ctx context.Context, site Site, sourceSiteID string, data []byte) error {
	dns, err := decodeWebsiteBackupDNS(data)
	if err != nil {
		return err
	}
	target, err := a.websiteBackupServiceTarget(site, sourceSiteID, dns.SiteID, dns.Domain)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.saveWebsiteDNS(ctx, target, dns.Zone)
}

func (a *App) restoreWebsiteBackupCron(ctx context.Context, site Site, sourceSiteID string, data []byte) (restoredCustom, keptCustom int, err error) {
	cron, err := decodeWebsiteBackupCron(data)
	if err != nil {
		return 0, 0, err
	}
	target, err := a.websiteBackupServiceTarget(site, sourceSiteID, cron.SiteID, cron.Domain)
	if err != nil {
		return 0, 0, err
	}
	changeBuiltIn := cron.BuiltIn != nil && cron.BuiltIn.Enabled != target.Cron
	if cron.BuiltIn != nil && cron.BuiltIn.AppType != target.AppType {
		return 0, 0, errors.New("built-in cron requires the matching website application")
	}
	if changeBuiltIn && cron.BuiltIn.Enabled && (target.RuntimeUID < 1000 || target.RuntimeGID < 1000 || target.Suspended) {
		return 0, 0, errors.New("enabling built-in cron requires an active website with an isolated runtime")
	}
	current, err := a.system.websiteCronJobs(target.ID)
	if err != nil {
		return 0, 0, err
	}
	jobs, kept := mergeWebsiteBackupCronJobs(target.ID, current, cron.Jobs)
	if len(jobs) > 100 {
		return 0, 0, errors.New("restoring these jobs would exceed the limit of 100 per website")
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	added := len(jobs) - len(current)
	if added > 0 {
		if err := a.system.saveWebsiteCron(target, jobs); err != nil {
			return 0, 0, err
		}
	}
	if changeBuiltIn {
		if err := a.restoreWebsiteBackupApplicationCron(target, cron.BuiltIn.Enabled); err != nil {
			if added > 0 {
				if rollbackErr := a.system.saveWebsiteCron(target, current); rollbackErr != nil {
					return added, kept, fmt.Errorf("restore built-in cron: %v (custom cron rollback failed: %w)", err, rollbackErr)
				}
			}
			return 0, 0, err
		}
	}
	return added, kept, nil
}

func mergeWebsiteBackupCronJobs(siteID string, current, archived []WebsiteCronJob) ([]WebsiteCronJob, int) {
	byID := make(map[string]bool, len(current))
	byCommand := make(map[string]bool, len(current))
	key := func(job WebsiteCronJob) string {
		return strings.Join(strings.Fields(job.Schedule), " ") + "\x00" + strings.TrimSpace(job.Command)
	}
	for _, job := range current {
		byID[job.ID] = true
		byCommand[key(job)] = true
	}
	result := append([]WebsiteCronJob{}, current...)
	kept := 0
	for _, job := range archived {
		if byID[job.ID] || byCommand[key(job)] {
			kept++
			continue
		}
		job.SiteID, job.Enabled = siteID, false
		byID[job.ID] = true
		byCommand[key(job)] = true
		result = append(result, job)
	}
	return result, kept
}

func (a *App) restoreWebsiteBackupApplicationCron(site Site, enabled bool) error {
	if err := a.system.SetCron(site, enabled); err != nil {
		return err
	}
	if err := a.store.UpdateSite(site.ID, func(current *Site) { current.Cron = enabled }); err != nil {
		if rollbackErr := a.system.SetCron(site, site.Cron); rollbackErr != nil {
			return fmt.Errorf("save built-in cron state: %v (rollback failed: %w)", err, rollbackErr)
		}
		return err
	}
	return nil
}
