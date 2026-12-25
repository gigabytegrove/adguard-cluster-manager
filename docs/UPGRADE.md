# Updating

**Updates** shows installed and available versions from the official sources: GitHub for this software, AdGuard for AdGuard Home, NLnet Labs for Unbound on Windows, and your distribution for Linux packages.

**Update nodes one by one** takes each node in turn. It checks that the others can carry DNS and that a voting majority remains, makes a backup, moves virtual addresses and leadership away, installs, tests DNS and the configuration, and returns the node to service. The first failure stops the update, and the remaining nodes stay as they are.

If a component does not work after its update, the previous version is put back:

- **This software:** a separate process watches for the new version for 90 seconds and restores the old program files.
- **AdGuard Home:** the old program and configuration file return together.
- **Linux packages:** the old version is reinstalled if your mirror still has it.

A new major version needs your explicit permission. Weekly automatic updates are off by default and never cross a major version.

## By hand

Run the installer, `apt install ./new.deb` or `dnf install ./new.rpm` on one node at a time. Settings are kept, and DNS is not interrupted. Wait until `agcm status` shows the node as `synced`.

Nodes with different versions work together during an update. Finish it before you use new features.
