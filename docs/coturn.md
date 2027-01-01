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
- **Test Connection** creates two authenticated UDP allocations, grants peer permissions and checks data in both directions. A NAT gateway that lacks loopback support can fail this server-side test. A successful local test cannot confirm an external client's network path. Check provider rules and test UDP, TCP and TLS separately from an external client.

See the [Coturn server manual](https://manpages.ubuntu.com/manpages/jammy/man1/turnserver.1.html) and the [TURN specification](https://www.rfc-editor.org/rfc/rfc8656.html) for protocol details.
