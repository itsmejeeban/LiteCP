# Podman networking compatibility repair - release preparation

Status: draft, not released. Live acceptance and Go regression execution pending.

## Root cause

Installers requested Podman alone. A repository transaction could leave Podman 6 with netavark/aardvark 1.x. Netavark 2.0 release notes require updating these components together.
https://github.com/containers/netavark/releases/tag/v2.0.0

Startup discarded captured Podman output and did not retain the failed container identity.

## Changes prepared

- Inspect RPM VERSION separately from epochs and releases before application startup.
- Diagnose Podman 6 with networking packages below major 2 and Podman 4/5 with major 2 networking.
- Install all three packages together using distribution repositories.
- Preserve configuration and package inventories before remediation.
- Refuse repository changes while containers are running.
- Update workflow checks existing installations before changing panel services.
- Retain failed container identity and a redacted startup diagnostic.

## Supported combinations to verify

- Reported AlmaLinux Podman 6.1.4 with AppStream netavark/aardvark 2.1.0.
- Repository Podman 4/5 with netavark/aardvark 1.x.
- Older distribution Podman with CNI must remain usable.

Exact package versions come from enabled supported distribution repositories. No external network binaries or hardcoded RPM versions are installed.

## Rollback

Retain configuration under /var/lib/litecp/container-stack-recovery-*.
Record and review the DNF/APT transaction before applying.
Use the distribution package manager and available repository versions for a reviewed rollback of the three packages together. Do not downgrade only one component.
Do not reset Podman storage, remove networks, or remove containers.
Restore panel code using the existing panel recovery workflow.

## Verification

Whitespace check passed.
Focused compatibility and diagnostic regression cases prepared.
Go toolchain not yet located in this Windows environment.
No package transaction applied on the affected server.
Node.js 24 Start, HTTPS, Stop, subsequent Start, and other hosted-container regressions remain pending.
No stable release should be published before these checks complete.

## Live verification, 2026-12-05

Approved repair applied on htws.hostingtom.org after saving /etc/containers and the RPM inventory in a private container-network-recovery directory.
DNF upgraded netavark and aardvark-dns from 1.17.x to epoch 4, version 2.1.0 from AlmaLinux AppStream (4.2 MB).
Podman remained 6.1.4.
video-editor.htom.work Node.js 24 passed Start, HTTPS sign-in rendering, Stop (exited), and subsequent Start (running) through the existing LiteCP controls.
The pre-existing litecp-php73 host-network container remained running throughout.
This verifies the live package remediation. Fresh installation matrix and the newly added preflight code require separate regression verification.
Release verification: focused Go compatibility and Application Hosting regressions passed. Live approved AlmaLinux package remediation and Node.js Start/HTTPS/Stop/Start passed. Fresh distribution installation matrix remains unverified.
