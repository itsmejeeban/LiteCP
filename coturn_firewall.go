package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"
)

// The caller holds firewallMu and supplies only previously managed state
// and a newly approved configuration. Remember the zone so a later IP or
// interface change never redirects removal to another zone.
func applyCoturnFirewall(ctx context.Context, old, next *coturnConfig) (func() error, error) {
	const ufw = "ufw"
	command := "firewall-cmd"
	if detectOS().ID == "ubuntu" {
		command = ufw
	}
	if old != nil && (old.FirewallZone == ufw) != (command == ufw) {
		return nil, errors.New("The saved Coturn firewall backend does not match this system.")
	}
	run := func(ctx context.Context, args ...string) (string, error) {
		return runFirewallCommand(ctx, 20*time.Second, command, args...)
	}
	if next != nil && command == ufw {
		next.FirewallZone = ufw
	} else if next != nil {
		zone, err := coturnFirewallZone(next.ListenIP, func(args ...string) (string, error) {
			return run(ctx, args...)
		})
		if err != nil {
			return nil, err
		}
		next.FirewallZone = zone
	}
	return changeCoturnFirewall(ctx, old, next, run)
}

var coturnZoneName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,32}$`)

func coturnFirewallZone(address string, run func(...string) (string, error)) (string, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return "", errors.New("Cannot detect the Coturn network interface.")
	}
	for _, iface := range interfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil || ip.String() != address {
				continue
			}
			zone, err := run("--get-zone-of-interface=" + iface.Name)
			if zone == "no zone" || (err == nil && zone == "") {
				zone, err = run("--get-default-zone")
			}
			if err != nil || !coturnZoneName.MatchString(zone) || zone == "ufw" {
				return "", errors.New("Cannot identify the Coturn firewall zone. Check that firewalld is running.")
			}
			return zone, nil
		}
	}
	return "", errors.New("The Coturn listening address is not assigned to a local interface.")
}

type coturnFirewallEntry struct {
	zone, address, number, protocol string
	permanent                       bool
}

const coturnUFWComment = "litecp-coturn"

func (e coturnFirewallEntry) args(verb string) []string {
	if e.zone == "ufw" {
		args := []string{"allow", "in", "to", e.address, "port", e.number, "proto", e.protocol, "comment", coturnUFWComment}
		switch verb {
		case "query":
			return append([]string{"--dry-run", "prepend"}, args...)
		case "remove":
			return append([]string{"--force", "delete"}, args...)
		}
		return args
	}
	rule := fmt.Sprintf(`rule family="ipv4" priority="23478" destination address="%s" port port="%s" protocol="%s" accept`, e.address, e.number, e.protocol)
	args := []string{"--zone=" + e.zone, "--" + verb + "-rich-rule=" + rule}
	if e.permanent {
		return append([]string{"--permanent"}, args...)
	}
	return args
}

// Dedicated positive priority keeps existing ordinary deny rules effective
// and distinguishes our rules from LiteCP's other profiles. Change both
// layers explicitly so no firewalld reload discards runtime-only rules.
func coturnFirewallEntries(c *coturnConfig) ([]coturnFirewallEntry, error) {
	if c == nil {
		return nil, nil
	}
	ip := coturnIP(c.ListenIP)
	if !coturnZoneName.MatchString(c.FirewallZone) || ip == nil {
		return nil, errors.New("Invalid Coturn firewall zone or listening address.")
	}
	var entries []coturnFirewallEntry
	for _, port := range []string{
		fmt.Sprintf("%d/udp", c.Port), fmt.Sprintf("%d/tcp", c.Port),
		fmt.Sprintf("%d/tcp", c.TLSPort), fmt.Sprintf("%d-%d/udp", c.RelayMin, c.RelayMax),
	} {
		if validateProfilePort(port) != nil {
			return nil, errors.New("Invalid Coturn firewall port or relay range.")
		}
		number, protocol, _ := strings.Cut(port, "/")
		e := coturnFirewallEntry{zone: c.FirewallZone, address: ip.String(), number: number, protocol: protocol}
		if e.zone == "ufw" {
			e.number = strings.ReplaceAll(number, "-", ":")
		} else {
			e.permanent = true
			entries = append(entries, e)
			e.permanent = false
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// Verify the exact address, selector, direction and ownership marker before
// deleting a UFW rule, even if the selector is in the saved configuration.
func (e coturnFirewallEntry) ufwOwned(status string) bool {
	prefix := e.address + " " + e.number + "/" + e.protocol + " ALLOW "
	for _, row := range strings.Split(status, "\n") {
		fields := strings.Join(strings.Fields(row), " ")
		if fields == prefix+"Anywhere # "+coturnUFWComment || fields == prefix+"IN Anywhere # "+coturnUFWComment {
			return true
		}
	}
	return false
}

func changeCoturnFirewall(ctx context.Context, old, next *coturnConfig, run func(context.Context, ...string) (string, error)) (func() error, error) {
	before, err := coturnFirewallEntries(old)
	if err != nil {
		return nil, err
	}
	after, err := coturnFirewallEntries(next)
	if err != nil {
		return nil, err
	}
	owned, wanted := map[coturnFirewallEntry]bool{}, map[coturnFirewallEntry]bool{}
	for _, e := range before {
		owned[e] = true
	}
	for _, e := range after {
		wanted[e] = true
	}
	var changes []coturnFirewallEntry
	seen := map[coturnFirewallEntry]bool{}
	var ufwStatus string
	for _, e := range append(after, before...) {
		if seen[e] {
			continue
		}
		seen[e] = true
		var present bool
		if e.zone == "ufw" {
			if ufwStatus == "" {
				ufwStatus, err = run(ctx, "status")
				if err != nil || !strings.HasPrefix(ufwStatus, "Status: active") {
					return nil, errors.New("Coturn firewall management requires active UFW. Check UFW or manage the firewall manually.")
				}
			}
			present = e.ufwOwned(ufwStatus)
			if !present && wanted[e] {
				// UFW's ordinary add can replace the comment or action of
				// an existing rule. A dry-run prepend detects conflicts.
				out, err := run(ctx, e.args("query")...)
				if err != nil || ufwFirewallRuleExists(out) {
					return nil, errors.New("Cannot safely add the Coturn access rule. Check UFW for an existing rule.")
				}
			}
		} else {
			out, err := run(ctx, e.args("query")...)
			present = out == "yes" && err == nil
			if !present && out != "no" {
				return nil, fmt.Errorf("Cannot verify Coturn rules in zone %s. Check firewalld.", e.zone)
			}
		}
		if present && !owned[e] {
			return nil, fmt.Errorf("A matching Coturn rule already exists in zone %s. Existing rules were preserved.", e.zone)
		}
		if present != wanted[e] {
			changes = append(changes, e)
		}
	}
	var inverse [][]string
	undo := func() error {
		recovery, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var failure error
		for i := len(inverse) - 1; i >= 0; i-- {
			if _, err := run(recovery, inverse[i]...); err != nil {
				failure = errors.New("Coturn firewall rollback was incomplete. Review the server firewall.")
			}
		}
		inverse = nil
		return failure
	}
	for _, e := range changes {
		if err := ctx.Err(); err != nil {
			return nil, errors.Join(err, undo())
		}
		verb, reverse := "add", "remove"
		if !wanted[e] {
			verb, reverse = reverse, verb
		}
		// Each write has its own command timeout. A client disconnect must
		// not interrupt a firewall write before we know whether it succeeded.
		out, err := run(context.Background(), e.args(verb)...)
		if err != nil || strings.Contains(out, "ALREADY_ENABLED") || strings.Contains(out, "NOT_ENABLED") || ufwFirewallRuleExists(out) {
			return nil, errors.Join(fmt.Errorf("Cannot %s Coturn firewall rule in %s. Review the server firewall.", verb, e.zone), undo())
		}
		inverse = append(inverse, e.args(reverse))
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, undo())
	}
	return undo, nil
}
