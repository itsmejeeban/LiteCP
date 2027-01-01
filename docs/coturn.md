# Coturn TURN/STUN server

Coturn is **off by default**. Installing or upgrading LiteCP leaves Coturn uninstalled unless the panel owner explicitly installs it. LiteCP leaves existing, independently managed installations alone. Hosting accounts and integration API credentials cannot manage the server or retrieve its secret.

## Set up a relay

1. Sign in as the panel owner over HTTPS. Open **Server Environment → Coturn**, or choose **Services → Coturn → Set up**.
2. Point a DNS A record at the public IPv4 address. Use **Settings → Server hostname → Hostname SSL** or **Websites → SSL** to install a trusted certificate for that exact hostname. LiteCP verifies the certificate and key before installation. A Certbot deploy hook restarts a running relay after renewal of its certificate.
3. Enter the hostname and authentication realm. Both fields take a full domain name. They can use the same name.
4. Verify the listening IPv4 address belongs to the server and the public IP is where clients reach it. When the primary address is private, the setup page can query [ipify](https://api.ipify.org) for the outbound address. Correct it if inbound traffic uses another address.
5. Review the ports. Select the firewall checkbox to authorize local firewall changes, or leave it clear to manage access yourself. Click **Install and enable Coturn** and confirm. LiteCP generates a shared secret, starts the service, checks the listeners and TLS certificate, and enables startup after reboot.
6. Click **Test Connection**. Then test a WebRTC call from another network with relay-only ICE to check Internet reachability.

| Default inbound ports | Purpose |
| --- | --- |
| 3478 UDP and TCP | STUN and TURN client connections |
| 5349 TCP | TURN over TLS |
| 49152–49999 UDP | Media relay allocations |

Choose separate listener ports outside the relay range. Ports must be 1024–65535. The range may contain 16–16,384 ports. TCP and TLS clients use UDP relay allocations. This setup uses IPv4.

The installer uses APT with Universe on Ubuntu 22.04 and 24.04, or DNF with EPEL and PowerTools on AlmaLinux 8 or CRB on AlmaLinux 9 and 10. It requires package repository access, systemd, Python 3 and `ss`. See the [Ubuntu package files](https://packages.ubuntu.com/en/noble/amd64/coturn/filelist), [AlmaLinux repository guide](https://wiki.almalinux.org/repos/Extras.html) and [EPEL Coturn package](https://packages.fedoraproject.org/pkgs/coturn/coturn/).

Automatic local firewall management requires an active UFW or firewalld configuration. Approve changes again when changing managed ports or the listening address. Configure any provider firewall and port-preserving NAT forwarding separately. The panel cannot change those controls.

## Connect an application

Copy the URLs from Coturn's application section. **Generate credentials** creates a username and password valid for one hour. Use them with the TURN URLs in your application. The public STUN URL alone cannot authorize a TURN relay.

For production, use **Reveal secret** only on a trusted administrator device. Store that secret on the application backend. Issue short-lived credentials to authenticated users using [Coturn's TURN REST authentication scheme](https://github.com/coturn/coturn/blob/master/examples/etc/turnserver.conf). Never distribute the shared secret in browser or mobile code. Keep application and relay clocks synchronized.

## Manage and troubleshoot

- **Stop** pauses a running relay until it is started again or the server reboots. **Disable** stops it and turns off startup while retaining configuration and firewall rules. **Enable** starts the service and restores automatic startup.
- **Update** upgrades the package. Updating or saving settings keeps a disabled service disabled. Restarting a running service interrupts active calls.
- **Uninstall** removes the package, managed settings, secret, renewal hook, and LiteCP-managed firewall rules. Reinstallation generates a new secret.
- Relay statistics estimate active allocations from UDP sockets. Traffic counters show bytes since startup when systemd IP accounting is available. Refresh to review service state and recent filtered journal entries.

## Upgrading from 9.0.23

Schedule a maintenance window for active calls. During a panel upgrade, LiteCP compares the saved private configuration with the complete managed template. It replaces the IPv6 wildcard lower bound with `::1` and retains all IPv4 deny ranges. This avoids matching public IPv4 peers under [Coturn's address comparison rules](https://github.com/coturn/coturn/blob/4.19.2/src/client/ns_turn_ioaddr.c#L447-L537). The existing secret, certificate files, firewall rules, addresses, realm and ports stay in place. No uninstall or manual save is required.

LiteCP checks the installed binary's advertised options. Older builds require explicit disabling of the CLI and DTLS. Newer builds make the [CLI](https://github.com/coturn/coturn/releases/tag/4.10.0) and [DTLS listeners](https://github.com/coturn/coturn/releases/tag/4.17.0) opt-in. LiteCP leaves both off.

Only a changed, running relay restarts. LiteCP verifies the daemon owns the configured sockets and presents a trusted certificate for the hostname. On failure it restores the previous file, attempts to restart the previous service and reports the upgrade failure. If recovery itself fails, consult the update journal immediately for the root-only temporary recovery path. Its contents expire at reboot. The updater refuses to overwrite unexpected edits. Review such edits privately before retrying.

## Reading Test Connection results

Open **Server Environment → Coturn → Test Connection**. The panel shows green for a pass, red for a failure and gray for a skipped check. Testing does not change settings, open ports or start the service.

| Check | What to review if it fails |
| --- | --- |
| Coturn service | Confirm the service is running and owns its local listeners. |
| STUN over UDP | Check the listening address and UDP port for a valid Binding response. |
| TURN authentication | Anonymous allocation must be denied. Check the realm, server clock and shared secret if authenticated requests fail. |
| UDP relay allocation | Check quotas, available ports and the advertised public IP. The test needs two distinct allocations. |
| Peer permissions | Check that the panel upgrade finished and no conflicting deny range covers the public relay IP. Keep private-network restrictions in place. |
| Bidirectional relay traffic | Check the relay port range and NAT loopback. Each allocation must receive the other allocation's test data. |
| TCP connectivity | Confirm the TCP listener answers a STUN Binding request. |
| TLS connectivity | Check TLS negotiation and the Binding response over TLS. |
| SSL certificate | Verify the hostname, chain, validity period and system clock. |

A successful server-side test cannot establish Internet reachability. Use the [live verification checklist](coturn-verification.md) for a relay-only call over Wi-Fi and mobile data.

See the [Coturn server manual](https://manpages.ubuntu.com/manpages/jammy/man1/turnserver.1.html) and the [TURN specification](https://www.rfc-editor.org/rfc/rfc8656.html) for protocol details.
