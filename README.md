<p align="center">
  <a href="https://github.com/gigabytegrove/adguard-cluster-manager"><img src="web/src/icon.svg" alt="AdGuard Cluster Manager" width="104"></a>
</p>

<h1 align="center">AdGuard Cluster Manager</h1>

[Service networks, VLANs, Docker installation and qualification](docs/SERVICE-NETWORKS.md)

<p align="center"><strong>One DNS cluster. Independent DNS policies. Floating addresses.</strong><br>
Manage independent AdGuard Home servers as one high-availability DNS service, without a centralized runtime dependency.</p>

<!-- GIGABYTE GROVE REPOSITORY BADGES START -->
<p align="center">
  <a href="https://github.com/gigabytegrove/adguard-cluster-manager"><img alt="GitHub repository" src="https://img.shields.io/badge/GitHub-Repository-181717?logo=github&logoColor=white"></a>
  <a href="https://github.com/gigabytegrove/adguard-cluster-manager/stargazers"><img alt="GitHub stars" src="https://img.shields.io/github/stars/gigabytegrove/adguard-cluster-manager?style=flat&label=Stars&logo=github"></a>
  <a href="https://github.com/gigabytegrove/adguard-cluster-manager/issues"><img alt="Issues" src="https://img.shields.io/badge/Issues-View-555555?logo=github"></a>
  <a href="https://github.com/gigabytegrove/adguard-cluster-manager/releases"><img alt="Releases" src="https://img.shields.io/badge/Releases-View-555555?logo=github"></a>
  <a href="https://paypal.me/gigabytegrove"><img alt="Donate via PayPal" src="https://img.shields.io/badge/Donate-PayPal-0070BA?logo=paypal&logoColor=white"></a>
</p>
<p align="center">
  <a href="https://github.com/gigabytegrove/adguard-cluster-manager">Repository</a> · <a href="https://github.com/gigabytegrove/adguard-cluster-manager/stargazers">Stars</a> · <a href="https://github.com/gigabytegrove/adguard-cluster-manager/issues">Issues</a> · <a href="https://github.com/gigabytegrove/adguard-cluster-manager/releases">Releases</a> · <a href="https://paypal.me/gigabytegrove">Donate via PayPal</a>
</p>
<!-- GIGABYTE GROVE REPOSITORY BADGES END -->

<p align="center">
  <a href="#quick-start">Install</a> ·
  <a href="#features">Features</a> ·
  <a href="#system-requirements">Requirements</a> ·
  <a href="#documentation">Documentation</a> ·
  <a href="https://www.gigabytegrove.com/projects">Gigabyte Grove</a>
</p>

## Current release

The v1.1.8 release includes explicit cluster and policy enrollment, interrupted-enrollment recovery and staged migration. Install the [latest published stable release](https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest) from GitHub. Releases include prebuilt Linux packages, Windows installers, checksums and release notes. The development branch can contain features not yet published in a stable release.

**You do not need Docker, Git, a compiler, a separate database server or a cloud account to install or run this software.** The native installer downloads the appropriate prebuilt package, verifies its SHA-256 checksum, and starts setup. Setup downloads AdGuard Home and installs supported operating-system services as needed.

## Quick start

### Migrating from another synchronization tool

Before installing AGCM or adopting an existing AdGuard Home instance,
disable and remove any other AdGuard synchronization deployment, including
`adguardhome-sync` and `adguard-sync`.

Stopped synchronization containers and disabled synchronization services
must also be removed. Do not remove AdGuard Home itself or its configuration.

AGCM must be the sole configuration synchronization authority.
Linux and Windows installation and setup check for known local synchronization
deployments and block when a conflict is detected.

Synchronization services running on another host, inside an inaccessible
container runtime, or under an unrecognized name may not be detectable.
Administrators must remove those deployments before migration as well.

For container deployments, perform the synchronization inventory on the
Docker or Podman host before creating the AGCM container. Container
isolation prevents AGCM from inspecting every host service and sibling
container. AGCM does not require mounting the Docker socket or granting
additional host privileges for synchronization detection.




### Linux

Use a supported Linux machine with systemd, a fixed address or DHCP reservation, internet access for installation, and `curl`. The installer requires root privileges. On an existing DNS server, read [adoption](docs/ADOPTION.md) before running setup.

```sh
(
  set -e
  installer=$(mktemp)
  trap 'rm -f "$installer"' EXIT
  curl -fsSL https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest/download/install.sh -o "$installer"
  sudo sh "$installer"
)
```

If the installer leaves the service waiting for setup, run `sudo agcm setup`. Alternatively, open `https://<node-address>:8443` on a trusted network. Obtain the local setup code using `sudo agcm setup-code`. The initial certificate is self-signed; verify the node before trusting it.

For the first node, explicitly choose **Create an independent cluster**. For every additional node, choose **Join an existing management cluster**, even when it needs different DNS filtering. Generate a policy-specific token on the destination cluster and verify the cluster ID and policy before joining. A failed or declined join never switches to independent creation. Check whether setup will take over port 53 before accepting any changes.

If you need a particular stable version, use its published release URL and the matching `--version` option, for example:

```sh
(
  set -e
  installer=$(mktemp)
  trap 'rm -f "$installer"' EXIT
  curl -fsSL https://github.com/gigabytegrove/adguard-cluster-manager/releases/download/v1.0.0/install.sh -o "$installer"
  sudo sh "$installer" --version 1.0.0
)
```

### Windows

Download the matching AMD64 or ARM64 `_setup.exe` installer from the [latest stable release](https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest). Verify its SHA-256 hash against the release's `SHA256SUMS` before running it as Administrator. The Windows installer is not a Linux package and Windows nodes cannot hold managed VRRP virtual addresses. See [installation details](docs/INSTALL.md).

### Add cluster members

1. In the destination cluster's web interface, open **Nodes → Add node**, select the existing DNS policy or **Adopt as a new policy**, then generate a one-time enrollment token. On its CLI, use `sudo agcm policies` to list policy IDs and `sudo agcm token --policy POLICY_ID` or `sudo agcm token --new-policy KidSafe`.
2. Install the same release on the next machine using the instructions above.
3. Choose to **Join an existing cluster**, provide the enrollment token and review the configuration before applying it.
4. Confirm the new node is online and synchronized. Create a fresh token for each following node.

A three-voter cluster can accept configuration changes with one voter unavailable. Existing DNS service can continue with the last applied policy even if the configuration quorum is lost.

### Repair setup or migrate a cluster

On an interrupted installation, run `sudo agcm setup-state`. If it reports recovery, do not delete certificates or start a fresh cluster. If membership is verified and DNS is synchronized, `sudo agcm setup-recover` completes the recorded setup. See [installation and staged migration](docs/INSTALL.md#staged-cluster-migration).

### Floating DNS service addresses

On Linux, open **Virtual IPs** and create two separate, unused addresses on the shared LAN, outside the DHCP allocation pool. Each virtual address requires its own unused VRRP router ID. Enable automatic membership to include eligible cluster nodes; do not assign the virtual addresses permanently to a machine. Members must share the same Layer 2 network and be able to exchange VRRP traffic.

Confirm each address has exactly one owner and answers DNS over UDP and TCP. Test a controlled failover with more than one healthy node before distributing the service addresses through your router's DHCP settings. Never advertise a conflicting or unassigned address. See [Cluster and addresses](docs/CLUSTER.md).

## Features

| Capability | Description |
| --- | --- |
| DNS policies | Independently synchronize supported filtering settings, rules, clients, DNS records and resolver settings for each group of nodes. Virtual addresses fail over only within their assigned policy. |
| Distributed control plane | Raft voting and replicated configuration; there is no permanent primary management server. |
| Floating DNS addresses | Linux Keepalived/VRRP exposes stable DNS service addresses that can move between healthy nodes. |
| Independent DNS service | Each node runs AdGuard Home and can continue using its last applied configuration if the manager is unavailable. |
| Local recursion | Optional Unbound recursive resolver with DNSSEC validation, or administrator-configured upstreams. |
| Existing installations | Adopt a supported existing AdGuard Home installation instead of replacing it. Review existing configuration and join-time differences first. |
| Operations | Node health, synchronization state, backups, diagnostics and coordinated software updates. |

## System requirements

- Linux: systemd, supported distribution/package manager, AMD64, ARM64, ARMv7, ARMv6 or ARMv5. Published package architecture alone does not guarantee compatibility with every distribution or device.
- Windows: AMD64 or ARM64. Windows nodes can participate in the cluster but cannot hold managed VRRP addresses.
- Approximately 600 MB of free disk space; 1 GB RAM is a reasonable starting point. Large blocklists and query retention require additional resources.
- Use statically configured addresses or DHCP reservations for all nodes.
- One node is sufficient for initial setup; use at least three nodes for an operational configuration quorum with failure tolerance.
- Install the native application on each DNS node. Containers and local source builds are not required for normal installation.

### Network ports

| Port or protocol | Purpose |
| --- | --- |
| TCP/UDP 53 | Client DNS queries |
| TCP 8443 | HTTPS management UI |
| TCP 8444 | Node-to-node cluster communication |
| UDP 5353 | Local discovery (optional) |
| IP protocol 112 | Linux VRRP between members of a shared virtual-address group |

Allow these only as appropriate for trusted LANs and cluster peers. Restrict management and cluster communication to authorized networks. Do not expose the DNS resolver or its management interface to the public internet. A recursive resolver also requires outbound DNS connectivity to authoritative servers.

## Updating

Use **Updates** in the management UI to coordinate updates on multiple nodes. Review the release notes, back up configuration and update one member at a time. Wait until the updated node is healthy and synchronized before proceeding. A single-node deployment has no redundant DNS server to cover a service interruption.

For manual Linux updates, use the published installer with `--no-setup` after downloading it, or install the verified matching package. Do not repeat first-time cluster creation on an existing node. See [Updating](docs/UPGRADE.md).

## Documentation

- [Installation](docs/INSTALL.md)
- [Adopting an existing AdGuard Home](docs/ADOPTION.md)
- [DNS policies and isolated failover](docs/POLICIES.md)
- [Cluster and virtual addresses](docs/CLUSTER.md)
- [Updating](docs/UPGRADE.md)
- [Backups and recovery](docs/RECOVERY.md)
- [Troubleshooting](docs/TROUBLESHOOTING.md)
- [Security](docs/SECURITY.md)
- [API](docs/API.md)
- [Architecture](docs/ARCHITECTURE.md)
- [Building for maintainers](docs/BUILDING.md)
- [Uninstalling](docs/UNINSTALL.md)
- [Changelog](CHANGELOG.md)

## Development and support

- [Published releases](https://github.com/gigabytegrove/adguard-cluster-manager/releases) — install prebuilt artifacts; do not compile on deployment machines.
- [Issues](https://github.com/gigabytegrove/adguard-cluster-manager/issues) — bug reports and feature requests.
- [Support Gigabyte Grove](https://paypal.me/gigabytegrove) — donations are optional and never required.
- Maintainer builds run in dedicated disposable Docker containers, separate from production DNS hosts. GitHub Actions are not required.

## Origins, acknowledgment and license

AdGuard Cluster Manager is an independent [Gigabyte Grove](https://github.com/gigabytegrove) project. Original author: Brad Trammell.

The project orchestrates official [AdGuard Home](https://github.com/AdguardTeam/AdGuardHome), [Unbound](https://nlnetlabs.nl/projects/unbound/about/) and [Keepalived](https://www.keepalived.org/) components on supported platforms. It is not affiliated with or endorsed by AdGuard.

AdGuard Cluster Manager is distributed under the [MIT License](LICENSE). See [third-party notices](THIRD_PARTY_NOTICES.md) for dependency licensing and attribution.

