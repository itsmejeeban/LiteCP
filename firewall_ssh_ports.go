package main

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
)

// LiteCP launches sshd with -p, which can override the port returned by a
// standalone sshd -T. Only drop a configured port from protection when the
// managed sshd listener is verified and no TCP listener uses that port.
func firewallSSHPorts(dataDir string, run securityProbe) ([]string, error) {
	output, err := run("/usr/sbin/sshd", "-T")
	if err != nil {
		return nil, err
	}
	saved := savedFirewallSSHPorts(dataDir)
	ports := slices.Clone(saved)
	found := false
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[0] != "port" {
			continue
		}
		port, err := strconv.Atoi(fields[1])
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("invalid SSH port reported by sshd")
		}
		value := strconv.Itoa(port) + "/tcp"
		if !containsString(ports, value) {
			ports = append(ports, value)
		}
		found = true
	}
	if !found {
		return nil, fmt.Errorf("sshd reported no valid ports")
	}
	if len(saved) == 0 {
		return ports, nil
	}
	output, err = run("ss", "-H", "-ltnp")
	if err != nil {
		return ports, nil
	}
	listeners, ssh := firewallTCPListeners(output)
	if !containsString(ssh, saved[0]) {
		return ports, nil
	}
	for _, port := range ports {
		if containsString(listeners, port) && !containsString(ssh, port) {
			ssh = append(ssh, port)
		}
	}
	return ssh, nil
}

func firewallTCPListeners(output string) (ports, ssh []string) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) < 5 || fields[0] != "LISTEN" {
			return nil, nil
		}
		_, service, err := net.SplitHostPort(fields[3])
		port, parseErr := strconv.Atoi(service)
		if err != nil || parseErr != nil || port < 1 || port > 65535 {
			return nil, nil
		}
		value := strconv.Itoa(port) + "/tcp"
		ports = append(ports, value)
		if strings.Contains(line, `("sshd",pid=`) && !containsString(ssh, value) {
			ssh = append(ssh, value)
		}
	}
	return ports, ssh
}
