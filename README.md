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

[![Join the Gigabyte Grove Discord](https://img.shields.io/badge/Discord-Join%20Our%20Community-5865F2?style=for-the-badge&logo=discord&logoColor=white)](https://discord.gg/6Nvbc5cjtj)

**Join the Gigabyte Grove community.** Join our [official Discord community](https://discord.gg/6Nvbc5cjtj) to get faster help, connect with other users and developers, suggest features, test upcoming releases, and contribute to the development and continued support of this project.


<p align="center">
  <a href="#quick-start">Install</a> ·
  <a href="#features">Features</a> ·
  <a href="#system-requirements">Requirements</a> ·
  <a href="#documentation">Documentation</a> ·
  <a href="https://www.gigabytegrove.com/projects">Gigabyte Grove</a>
</p>

## Current release

Install the [latest stable release](https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest).

Published packages include Linux AMD64, ARM64, ARMv5, ARMv6 and ARMv7, Windows AMD64 and ARM64, and a prebuilt AMD64 Docker image archive.

Native installation requires no Docker, compiler, Git, external database or cloud account. The installer selects the appropriate package and verifies its SHA-256 checksum.

See the [changelog](CHANGELOG.md) for release details.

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

Use a supported Linux machine with systemd, curl, internet access and a fixed IP address or DHCP reservation.

Read [adoption](docs/ADOPTION.md) before installing on an existing AdGuard Home server.

#### Install the latest stable release

```sh
(
  set -e
  installer=$(mktemp)
  trap 'rm -f "$installer"' EXIT
  curl -fsSL https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest/download/install.sh -o "$installer"
  sudo sh "$installer"
)
```

#### Install v1.1.7 explicitly

```sh
(
  set -e
  installer=$(mktemp)
  trap 'rm -f "$installer"' EXIT
  curl -fsSL https://github.com/gigabytegrove/adguard-cluster-manager/releases/download/v1.1.7/install.sh -o "$installer"
  sudo sh "$installer" --version 1.1.7
)
```

#### Complete setup

If interactive setup does not start automatically, run:

```sh
sudo agcm setup
```

Alternatively, obtain the local setup code:

```sh
sudo agcm setup-code
```

Open `https://<node-address>:8443` from a trusted network. Verify the node before trusting its initial self-signed certificate.

The installer supports three deployment arrangements:

| Arrangement | Purpose |
| --- | --- |
| Independent cluster | Separate management, configuration and consensus state. |
| Existing cluster and policy | Additional DNS member using an existing policy. |
| Existing cluster and new policy | Independent DNS configuration within the existing management cluster. |

For either join arrangement, generate the appropriate policy-specific enrollment token on an existing member.

Review the destination cluster, policy, configuration differences and proposed port 53 changes before proceeding.

### Windows

Download the matching AMD64 or ARM64 `_setup.exe` installer from the [latest stable release](https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest). Verify its SHA-256 hash against the release's `SHA256SUMS` before running it as Administrator. The Windows installer is not a Linux package and Windows nodes cannot hold managed VRRP virtual addresses. See [installation details](docs/INSTALL.md).

### Docker (AMD64)

Docker is optional. Download and verify the published image archive:

```sh
(
  set -e
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  cd "$work"
  base=https://github.com/gigabytegrove/adguard-cluster-manager/releases/download/v1.1.7
  asset=adguard-cluster-manager-1.1.7-docker-amd64.tar.gz
  curl -fsSL "$base/$asset" -o "$asset"
  curl -fsSL "$base/SHA256SUMS" -o SHA256SUMS
  grep "  $asset$" SHA256SUMS | sha256sum -c -
  sudo docker load -i "$asset"
)
```

Follow the matching release's [container deployment instructions](docs/SERVICE-NETWORKS.md).

Each node requires its own persistent `/state` volume and stable network identity. Never share volumes between replicas. Use supported LAN networking, such as macvlan or ipvlan L2, for floating addresses.

Do not use privileged mode or mount the Docker socket. Container upgrades require image replacement while preserving state and network identity.

### Add cluster members

#### Join an existing DNS policy

1. Open **Nodes → Add node** on an existing member.
2. Select the destination DNS policy.
3. Generate a one-time enrollment token.
4. Install AGCM on the new machine and choose to join an existing cluster.
5. Enter the token and review the destination policy and configuration.
6. Complete enrollment and verify synchronization and DNS health.

#### Adopt a new DNS policy

1. Open **Nodes → Add node**.
2. Select the option to create a new DNS policy and enter its name.
3. Generate the enrollment token.
4. Install AGCM on the new machine and choose to join the existing cluster.
5. Verify that the enrollment preview identifies the new policy.
6. Complete enrollment and configure policy-specific virtual addresses.

New policies do not automatically inherit the Default policy's virtual addresses.

#### CLI enrollment tokens

Generate a token for the Default policy:

```sh
sudo agcm token --policy default --minutes 60
```

Generate a token for a new policy named Family:

```sh
sudo agcm token --new-policy Family --minutes 60
```

For another existing policy, supply its actual policy ID using `--policy`.

Use a fresh token for each node. Treat enrollment tokens as credentials.

A three-voter cluster can accept configuration changes with one voter unavailable. DNS service can continue using its last applied configuration if quorum is lost.

Cluster voting redundancy and DNS policy redundancy are separate. A policy with one DNS member has no redundant DNS service.

### Floating DNS service addresses

Open **Virtual IPs** on Linux and create unused service addresses for the intended DNS policy.

Reserve addresses outside dynamic DHCP pools and assign each VIP its own unused VRRP router ID.

Select the intended DNS policy and service network. Use automatic membership or explicitly select eligible members of that policy.

Members must share the required Layer 2 service network and be able to exchange VRRP traffic.

For redundant DNS service, use at least two healthy eligible members per policy.

Verify that each VIP has exactly one owner and answers DNS over UDP and TCP. Test controlled failover before distributing addresses through DHCP.

See [DNS policies](docs/POLICIES.md), [Cluster and addresses](docs/CLUSTER.md) and [Service networks](docs/SERVICE-NETWORKS.md).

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
- Install the native application or a supported container deployment on each DNS node. Local source builds are not required.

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
