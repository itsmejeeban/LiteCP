# Coturn 9.0.24 live verification checklist

Use an isolated server and temporary application credentials. Record the LiteCP build, OS, Coturn version, test time and pass or fail for each section. Do not include secrets, application credentials, private keys, configuration contents or unredacted client addresses in test reports.

## Installation and upgrade

- [ ] On an AlmaLinux 10 test server with Coturn 4.19.2, start with a LiteCP 9.0.23 managed relay. Record the hostname, realm, IPs, ports, relay range, certificate fingerprint, firewall rules, active state and start-on-boot setting. Generate one-hour credentials and keep them private for the upgrade test.
- [ ] Schedule the update between calls. Upgrade through the panel. Confirm 9.0.24 is running and that the recorded settings, boot state, certificate and firewall rules match. Verify that credentials issued before the upgrade can still create a new allocation before expiry.
- [ ] Confirm a running relay restarted when its policy changed. Check the new service log for unsupported configuration entries and deprecated CLI options. Verify the IPv6 range starts at `::1`, all ten IPv4 deny ranges are present and no permissive exception was added.
- [ ] Repeat on stopped and disabled fixtures. Confirm no unintended startup, including after a reboot of the disabled fixture. Verify an unchanged repair does not restart the service.
- [ ] Start with a fresh LiteCP installation. Confirm Coturn is absent and no relay ports opened automatically. Follow the [setup guide](coturn.md) to install it with an approved local firewall configuration. Repeat on Ubuntu 22.04 and 24.04 and AlmaLinux 8 and 9 with their distribution packages.
- [ ] On a disposable fixture simulate a failed candidate start. Confirm the previous root-only configuration is restored byte for byte, and a previously running relay returns to service. A failed rollback requires operator review before retrying. The local worker suite also simulates this condition.

## Server-side checks

- [ ] Open **Server Environment → Coturn → Test Connection**. All nine rows should pass. Verify the interface shows failures and skipped dependent checks when the relay is stopped. Testing must leave it stopped.
- [ ] In a dedicated Linux test installation, run the following optional integration test from the matching source tree as root with Go installed. It reads the managed settings and uses short-lived credentials. It checks signed permission denials for restricted peers without sending payloads to them.

```sh
LITECP_TEST_LIVE_COTURN=1 go test -count=1 -run '^TestLiveManagedCoturn$' .
```

## External WebRTC test

- [ ] Connect one device over Wi-Fi and a second device over mobile data with Wi-Fi disabled. Confirm the networks are independent. Use two authorized test accounts in the application.
- [ ] Set `iceTransportPolicy` to `relay` on both peers. Use short-lived credentials and the single TURN URL for UDP. Start a new call. Verify the selected ICE candidate pair on each client uses a local `relay` candidate and both sent and received byte counts increase. Confirm media or data arrives at both ends.
- [ ] Repeat in new sessions with only the TCP URL and then only the TLS URL. Confirm the selected relay transport in WebRTC statistics or the server log. A successful fallback on another transport does not validate the intended one.
- [ ] Repeat with invalid credentials. Confirm neither peer obtains a relay allocation. Restore the application's normal ICE policy afterwards.
- [ ] If external calls fail, check public DNS, upstream firewall rules, NAT port preservation, relay UDP reachability, client clocks and the TLS hostname. A gateway without NAT loopback can also fail the local relay test even when an external call succeeds.
