# Default DNS resolver enforcement

Installation and upgrades default to the system resolvers `8.8.8.8` and `8.8.4.4`. To keep a server's existing resolvers, run `sudo LITECP_KEEP_SYSTEM_RESOLVERS=1 bash scripts/install.sh` from the LiteCP checkout. If you use the launcher, run `LITECP_KEEP_SYSTEM_RESOLVERS=1 bash litecp-latest.sh` as root instead. Pass the option on the command that starts the installer so it reaches the script. The installer checks that the server can resolve `github.com` and disables the LiteCP resolver timer if it already exists. Pass the option on future installer runs that should keep the existing resolvers.

On AlmaLinux, LiteCP compares the `nmcli` version with the running NetworkManager version before changing DNS. If they differ, the installer uses the same existing-DNS check and continues if it passes. The installer does not restart NetworkManager. To keep the existing DNS on future installer runs even after the versions match, pass the option above.

`litecp-resolvers.timer` runs its root-only oneshot checker 45 seconds after boot and every five minutes thereafter. The checker compares active resolver addresses and their order. If they differ, it reapplies the Google pair through NetworkManager on AlmaLinux or systemd-resolved on Ubuntu, then verifies the result. It does not bounce the network interface. Failures are recorded by systemd and retried at the next timer interval.

Inspect with `systemctl status litecp-resolvers.timer litecp-resolvers.service` and `journalctl -u litecp-resolvers.service`. The checker is independent of the panel's restricted service. It does not edit the panel configuration file concurrently with the running panel. Settings displays detected active resolvers; manually selecting another resolver is temporary while enforcement is enabled.

Validation: exact-pair comparison tests, installer shell syntax, live AlmaLinux profile application, active resolver readback, and a manually triggered checker run. A real server reboot and Ubuntu boot behavior were not tested during deployment. The current VPS resolver configuration was backed up before applying the change.
