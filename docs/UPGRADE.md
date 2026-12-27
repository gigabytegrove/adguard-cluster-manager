# Updating

**Updates** shows installed and available versions from the official sources: GitHub for this software, AdGuard for AdGuard Home, NLnet Labs for Unbound on Windows, and your distribution for Linux packages.

**Update nodes one by one** takes each node in turn. It checks that the others can carry DNS and that a voting majority remains, makes a backup, moves virtual addresses and leadership away, installs, tests DNS and the configuration, and returns the node to service. The first failure stops the update, and the remaining nodes stay as they are.

If a component does not work after its update, the previous version is put back:

- **This software:** a separate process watches for the new version for 90 seconds and restores the old program files.
- **AdGuard Home:** the old program and configuration file return together.
- **Linux packages:** the old version is reinstalled if your mirror still has it.

A new major version needs your explicit permission. Weekly automatic updates are off by default and never cross a major version.

## By hand

Run the installer, `apt install ./new.deb` or `dnf install ./new.rpm` on one node at a time. Settings are kept. A manual installation can briefly interrupt that node; prefer the rolling update page. Starting with 1.0.2, an upgraded node automatically proposes a rolling update for older peers if it is running the current published release. Disable propagation in Settings if desired. A failed or cancelled rollout is not automatically retried. Wait until `agcm status` shows the node as `synced`.

Nodes with different versions work together during an update. Finish it before you use new features.

## DNS policies in 1.1.0

Upgrade every member before activating policies. The existing configuration stays in Default. After activation, do not downgrade a node to a version that does not understand policies; a full rollback requires restoring the matching pre-activation cluster state and node configurations. See [DNS policies](POLICIES.md) for the migration and qualification procedure.

## Operating system maintenance

Updates offers OS package updates and operating system restarts on supported Linux systemd nodes. Select either or both to run them across the cluster. APT and DNF refresh the distribution's signed repositories before upgrading packages, without upgrading the distribution release. Package availability is checked during execution, not by the dashboard. Full OS package rollback is not supported. Native package-manager configuration and existing unattended-update policies remain under the operating system administrator's control; disable independent automatic reboot policies to prevent overlapping reboots.

Settings provides independent weekly component-update, OS package-update and restart switches, sharing the selected day and hour in the leader's local time. Default window is Sunday 04:00; OS automation is opt-in. A plan updates and restarts one node at a time, verifies an actual changed boot ID for a restart, then checks DNS and synchronization for 30 seconds. At least two supported DNS nodes must be present, and every enabled VIP must be held and answering on a surviving node before the target is changed. A failed or unreachable node stops the plan; do not clear maintenance until repaired. Containers and Windows do not support managed system reboots. All nodes must be upgraded to 1.0.2 or later before OS maintenance can be started. Review distribution-specific unattended-upgrades settings separately.
