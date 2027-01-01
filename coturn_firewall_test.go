package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func coturnFirewallFixture() coturnConfig {
	return coturnConfig{ListenIP: "192.0.2.40", FirewallZone: "public", Port: 3478, TLSPort: 5349, RelayMin: 55000, RelayMax: 55100}
}

type coturnFirewalld map[string]bool

func (rules coturnFirewalld) run(ctx context.Context, args ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cmd := args[len(args)-1]
	verb, value, _ := strings.Cut(cmd, "-rich-rule=")
	key := strings.Join(args[:len(args)-1], " ") + " " + value
	switch verb {
	case "--query":
		if rules[key] {
			return "yes", nil
		}
		return "no", errors.New("exit status 1")
	case "--add":
		if rules[key] {
			return "ALREADY_ENABLED", nil
		}
		rules[key] = true
	case "--remove":
		if !rules[key] {
			return "NOT_ENABLED", nil
		}
		delete(rules, key)
	default:
		return "", errors.New("unexpected command")
	}
	return "success", nil
}

func TestCoturnFirewallScopeAndLifecycle(t *testing.T) {
	cfg := coturnFirewallFixture()
	const unrelated = "--zone=public rule port port=\"3478\" protocol=\"udp\" accept"
	rules := coturnFirewalld{unrelated: true}
	ctx := context.Background()
	if _, err := changeCoturnFirewall(ctx, nil, &cfg, rules.run); err != nil {
		t.Fatal(err)
	}
	if len(rules) != 9 || !rules[unrelated] {
		t.Fatalf("unexpected rules: %v", rules)
	}
	for _, scope := range []string{"--zone=public", "--permanent --zone=public"} {
		for _, p := range []string{`port="3478" protocol="udp"`, `port="3478" protocol="tcp"`, `port="5349" protocol="tcp"`, `port="55000-55100" protocol="udp"`} {
			key := scope + ` rule family="ipv4" priority="23478" destination address="192.0.2.40" port ` + p + " accept"
			if !rules[key] {
				t.Errorf("missing %s", key)
			}
		}
	}
	// A fresh install may not adopt an existing exact match.
	if _, err := changeCoturnFirewall(ctx, nil, &cfg, rules.run); err == nil || len(rules) != 9 {
		t.Fatal("adopted existing rules")
	}
	next := cfg
	next.Port = 3800
	undo, err := changeCoturnFirewall(ctx, &cfg, &next, rules.run)
	if err != nil {
		t.Fatal(err)
	}
	for key := range rules {
		if key != unrelated && strings.Contains(key, `port="3478"`) {
			t.Fatal("old rule retained", key)
		}
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	next.FirewallZone = "external"
	next.ListenIP = "192.0.2.80"
	if _, err := changeCoturnFirewall(ctx, &cfg, &next, rules.run); err != nil {
		t.Fatal(err)
	}
	if len(rules) != 9 || !rules[unrelated] {
		t.Fatalf("zone change altered unrelated rules: %v", rules)
	}
	if _, err := changeCoturnFirewall(ctx, &next, nil, rules.run); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rules, coturnFirewalld{unrelated: true}) {
		t.Fatal("incorrect uninstall", rules)
	}
}

func TestCoturnFirewallRollback(t *testing.T) {
	cfg := coturnFirewallFixture()
	for _, cancelClient := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		rules := coturnFirewalld{}
		if _, err := changeCoturnFirewall(ctx, nil, &cfg, rules.run); err != nil {
			t.Fatal(err)
		}
		next := cfg
		next.Port = 3400
		writes := 0
		_, err := changeCoturnFirewall(ctx, &cfg, &next, func(ctx context.Context, args ...string) (string, error) {
			if !strings.Contains(args[len(args)-1], "--query") {
				writes++
				if writes == 6 {
					if cancelClient {
						cancel()
					} else {
						return "", errors.New("firewall failure")
					}
				}
			}
			return rules.run(ctx, args...)
		})
		cancel()
		if err == nil || writes < 6 {
			t.Fatal("did not exercise rollback")
		}
		original := coturnFirewalld{}
		if _, err := changeCoturnFirewall(context.Background(), nil, &cfg, original.run); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(rules, original) {
			t.Fatal("rollback did not restore previous rules", rules)
		}
	}
}

func TestCoturnFirewallInvalidScope(t *testing.T) {
	for _, mutate := range []func(*coturnConfig){
		func(c *coturnConfig) { c.ListenIP = "0.0.0.0" },
		func(c *coturnConfig) { c.ListenIP = "bad address" },
		func(c *coturnConfig) { c.FirewallZone = "public --reload" },
		func(c *coturnConfig) { c.RelayMax = 65536 },
		func(c *coturnConfig) { c.RelayMax = c.RelayMin - 1 },
	} {
		cfg := coturnFirewallFixture()
		mutate(&cfg)
		if _, err := changeCoturnFirewall(context.Background(), nil, &cfg, nil); err == nil {
			t.Fatal("accepted invalid rule")
		}
	}
}

func TestCoturnFirewallZone(t *testing.T) {
	// The loopback device lets us exercise zone resolution without depending
	// on a particular NIC name or contacting the host firewall.
	for _, direct := range []bool{true, false} {
		zone, err := coturnFirewallZone("127.0.0.1", func(args ...string) (string, error) {
			if strings.HasPrefix(args[0], "--get-zone-of-interface=") {
				if direct {
					return "external", nil
				}
				return "no zone", errors.New("exit status 1")
			}
			if args[0] != "--get-default-zone" || direct {
				t.Fatalf("unexpected zone query: %q", args)
			}
			return "external", nil
		})
		if err != nil || zone != "external" {
			t.Fatal("failed to resolve firewalld zone", zone, err)
		}
	}
}

func TestCoturnFirewallUFW(t *testing.T) {
	cfg := coturnFirewallFixture()
	cfg.FirewallZone = "ufw"
	ctx := context.Background()
	status := "Status: active\n"
	var writes []string
	run := func(ctx context.Context, args ...string) (string, error) {
		if args[0] == "status" {
			return status, nil
		}
		cmd := strings.Join(args, " ")
		if strings.HasPrefix(cmd, "--dry-run prepend allow ") {
			return "Rules updated", nil
		}
		if !strings.HasPrefix(cmd, "--force delete allow in to 192.0.2.40 port ") && !strings.HasPrefix(cmd, "allow in to 192.0.2.40 port ") {
			t.Fatal("unexpected UFW command", cmd)
		}
		if !strings.HasSuffix(cmd, " comment litecp-coturn") {
			t.Fatal("missing ownership marker")
		}
		writes = append(writes, cmd)
		return "Rule updated", nil
	}
	undo, err := changeCoturnFirewall(ctx, nil, &cfg, run)
	if err != nil || len(writes) != 4 || !strings.Contains(writes[3], "55000:55100 proto udp") {
		t.Fatal("UFW setup", err, writes)
	}
	if err := undo(); err != nil || len(writes) != 8 {
		t.Fatal("UFW rollback", err, writes)
	}
	for i := 0; i < 4; i++ {
		if writes[7-i] != "--force delete "+writes[i] {
			t.Fatal("bad rollback", writes)
		}
	}
	writes = nil
	status += `192.0.2.40 3478/tcp            ALLOW       Anywhere             # litecp-coturn
192.0.2.40 3478/udp              ALLOW       Anywhere             # third-party
192.0.2.40 5349/tcp              ALLOW       192.0.2.23           # litecp-coturn
192.0.2.40 55000:55100/udp       ALLOW IN    Anywhere             # litecp-coturn`
	if _, err := changeCoturnFirewall(ctx, &cfg, nil, run); err != nil || len(writes) != 2 ||
		!strings.Contains(writes[0], "3478 proto tcp") || !strings.Contains(writes[1], "55000:55100 proto udp") {
		t.Fatal("uninstall must remove only exact owned entries", err, writes)
	}
	writes = nil
	status = "Status: inactive"
	if _, err := changeCoturnFirewall(ctx, nil, &cfg, run); err == nil || len(writes) != 0 {
		t.Fatal("inactive UFW must be left alone")
	}
	status = "Status: active"
	if _, err := changeCoturnFirewall(ctx, nil, &cfg, func(ctx context.Context, args ...string) (string, error) {
		if args[0] == "--dry-run" && strings.Contains(strings.Join(args, " "), "proto tcp") {
			return "Skipping inserting existing rule", nil
		}
		return run(ctx, args...)
	}); err == nil || len(writes) != 0 {
		t.Fatal("conflicting UFW rules must not be taken over")
	}
}
