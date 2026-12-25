# Installation

## Before you start

- Use at least two machines, and three if configuration changes should survive a failure. One machine works too.
- Give each machine a fixed address, or reserve it in your router.
- Allow these ports: 53 TCP and UDP for DNS, 8443 TCP for the web interface, 8444 TCP between nodes, 5353 UDP for discovery. Virtual addresses also need IP protocol 112 (VRRP) between the nodes.
- Have about 600 MB of free disk space. 1 GB of memory is comfortable; use small lists with less.
- Linux needs systemd and either `apt` or `dnf`.

## Linux

```sh
curl -fsSL https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest/download/install.sh | sudo sh
```

The script picks the package for your system and processor, checks its SHA-256 checksum, installs it and starts setup in the terminal. The log is `/var/log/adguard-cluster-manager-install.log`.

By hand: download the `.deb` or `.rpm`, run `sudo apt install ./file.deb` or `sudo dnf install ./file.rpm`, then `sudo agcm setup`. On other systemd distributions, unpack the `.tar.gz` and run `sudo ./install.sh` in it. You then need Unbound, and Keepalived for virtual addresses, from your distribution.

## Windows

Run the installer as an administrator. It registers a Windows service that restarts after failures, adds firewall rules for private and domain networks, and opens the setup page. Silent: `setup.exe /S`.

Until your organization signs the installers (see [Building](BUILDING.md)), Windows shows a warning about an unknown publisher. Compare the file with `SHA256SUMS`.

On Windows Server, stop the DNS Server role first. Internet Connection Sharing also uses port 53.

## Setup

Use the terminal (`sudo agcm setup`) or the page at `https://<machine>:8443`. The browser warns about the certificate because the machine created it itself; [use your own](SECURITY.md#certificates) to avoid that. Setup:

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

Add [virtual addresses](CLUSTER.md#virtual-addresses) if your nodes run Linux, and have your DHCP server hand out the cluster's DNS addresses. Do not add another provider's DNS server as a "backup": devices use it at any time, not only when yours fail, and then nothing is filtered.
