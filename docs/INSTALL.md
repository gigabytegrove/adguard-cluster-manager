# Installation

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




## Before you start

- Use at least two machines, and three if configuration changes should survive a failure. One machine works too.
- Give each machine a fixed address, or reserve it in your router.
- Allow these ports: 53 TCP and UDP for DNS, 8443 TCP for the web interface, 8444 TCP between nodes, 5353 UDP for discovery. Virtual addresses also need IP protocol 112 (VRRP) between the nodes.
- Have about 600 MB of free disk space. 1 GB of memory is a starting point; larger filters and query retention may need more.
- Download a published prebuilt release. No Git checkout, Docker installation, or compilation is required on deployment nodes.
- Linux needs systemd and either `apt` or `dnf`.

## Linux

```sh
(
  set -e
  installer=$(mktemp)
  trap 'rm -f "$installer"' EXIT
  curl -fsSL https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest/download/install.sh -o "$installer"
  sudo sh "$installer"
)
```

The script selects the appropriate package for your system and processor, verifies its SHA-256 checksum, installs it and starts setup in an interactive terminal. If the download fails, the shell exits without running the installer. If setup has not started, run `sudo agcm setup`. The log is `/var/log/adguard-cluster-manager-install.log`.

By hand: download the matching `.deb` or `.rpm` and `SHA256SUMS` from the same [published release](https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest). Verify the package against its checksum before running `sudo apt install ./file.deb` or `sudo dnf install ./file.rpm`, then `sudo agcm setup`. On other systemd distributions, unpack the `.tar.gz` and run `sudo ./install.sh` in it. You then need Unbound, and Keepalived for virtual addresses, from your distribution.

## Windows

Run the installer as an administrator. It registers a Windows service that restarts after failures, adds firewall rules for private and domain networks, and opens the setup page. Silent: `setup.exe /S`.

Until your organization signs the installers (see [Building](BUILDING.md)), Windows shows a warning about an unknown publisher. Compare the file with `SHA256SUMS`.

On Windows Server, stop the DNS Server role first. Internet Connection Sharing also uses port 53.

## Setup

Use the terminal (`sudo agcm setup`) or the page at `https://<machine>:8443`; the local code is printed by `sudo agcm setup-code`. The browser warns about the certificate because the machine created it itself; [use your own](SECURITY.md#certificates) to avoid that. Setup:

1. checks the system, ports, memory and disk space;
2. installs Unbound on `127.0.0.1:5335`, from your distribution on Linux and from NLnet Labs on Windows;
3. downloads the current AdGuard Home from AdGuard, verifies its checksum and completes its first-run setup on the loopback interface, or connects to the one you have;
4. installs Keepalived on Linux;
5. creates or joins the cluster, applies the configuration and tests DNS.

Before cluster identity is committed, setup attempts to undo reversible changes. Once membership may have committed, credentials and a recovery journal are retained; an error is not a successful installation. Do not delete cluster credentials or retry as an independent cluster. The log is `setup.log` in `/var/log/adguard-cluster-manager` or `%ProgramData%\AdGuardClusterManager\logs`.

On Ubuntu, `systemd-resolved` occupies port 53. Setup asks before it turns off that local listener, in the way AdGuard Home documents, and restores it if setup fails.

Every new AdGuard Home gets its own random password. Find it on the node's page under **AdGuard Home**.

## Unattended

```sh
printf 'a long password' > /root/pw
sudo agcm setup --unattended --create --cluster-name Home --admin-password-file /root/pw --free-port-53
sudo agcm token > token            # on the first node
sudo agcm setup --unattended --join-file token --free-port-53      # on the next one
```

`agcm setup --help` lists all options. Pass secrets in files, not on the command line.

## Then

For the first node choose to create a cluster. For additional nodes generate a one-time token on **Nodes → Add node** within the existing cluster and select join during setup. Install the same stable release on every node.

Add [virtual addresses](CLUSTER.md#virtual-addresses) if your nodes run Linux. Verify unique ownership, DNS over UDP and TCP, and failover before handing the service addresses out through DHCP. Do not add another provider's DNS server as a "backup": devices use it at any time, not only when yours fail, and then nothing is filtered.

## Staged cluster migration

Upgrade every member of both the source and destination clusters to v1.1.8 or later before enrollment. Create a separate policy-specific token on the **destination** for each node. Select an existing policy, or use **Adopt as a new policy** on the first node whose configuration should seed that policy. On the destination CLI, use `agcm policies` followed by `agcm token --policy POLICY_ID` or `agcm token --new-policy KidSafe`. Enrollment tokens do not authorize changing their assigned policy.

A multi-node source cluster is migrated one node at a time. Back up its configuration before removing any members. Move clients off any source VIPs that will be retired, verify DNS on fixed addresses, and remove the old VIPs and managed service networks. Remove a non-leader member from the source Nodes page, verify that it no longer belongs to the source, then run setup on it using **Keep the AdGuard Home that is already here** and the destination token. Verify its destination membership, policy and DNS before moving another node. Do not remove both voting members together.

On the last source voting member, choose **Nodes → Migrate cluster**, or run `sudo agcm migrate`. This requires a healthy one-member source and no remaining VIPs or managed service networks. The destination token and exact policy are reviewed first. Enter an encrypted backup passphrase and confirm the source cluster ID. The operation writes a verified encrypted backup and retains a protected original identity, state and Raft archive before retiring the source. It does not uninstall DNS.

Once the source is retired, reopen setup and paste the same reviewed destination token. Choose adoption. Independent creation and joining another destination are blocked by the saved migration target. Confirm the destination policy and any replacement settings. Configure new policy-scoped addresses on the destination only after membership and DNS health are verified.

If setup reports recovery, preserve the journal and identity. Use `agcm setup-state` to distinguish a complete member from incomplete enrollment. For a verified member whose policy and DNS become healthy, run `agcm setup-recover` or select **Verify enrollment** on Nodes. If membership did not commit or the destination consumed a token without returning credentials, investigate the destination before resetting anything. Automatic rollback across two independently committed clusters is not supported; the protected original archive is for deliberate offline recovery only, never restore it alongside active destination membership.

The encrypted backup and protected migration-original directory contain sensitive data. Store them securely. A destination policy created from an adopted node retains its source resolver policy when migrating the last source member.
