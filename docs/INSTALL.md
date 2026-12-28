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

If a step fails, its changes are undone and you see the reason. The log is `setup.log` in `/var/log/adguard-cluster-manager` or `%ProgramData%\AdGuardClusterManager\logs`.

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
