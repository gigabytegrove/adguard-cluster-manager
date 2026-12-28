# Keeping an existing AdGuard Home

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




Setup finds AdGuard Home as a service, a running program, a snap or a container, wherever it is installed. Choose **Keep the AdGuard Home that is already here** and enter its user and password. Version 0.107.72 or newer is required.

**What happens.** The configuration file is copied, and the copy compared, before anything else. The program is not replaced or restarted. Lists, rules, rewrites, clients, blocked services, certificates and the password stay.

**One thing is added.** The domain `agcm-health.internal` is excluded from the query log and statistics, so that health checks do not appear in them.

## Creating a cluster

The cluster starts with this server's settings. Your upstream servers stay unless you tick **Use it instead of the present upstream servers**.

## Joining a cluster

The cluster's settings replace different ones here. You first see every difference and must accept it. To combine two servers, create the cluster from one, then add what is missing from the differences shown for the other.

To go back, restore the copy on the node's page under **AdGuard Home**, or from `/var/lib/adguard-cluster-manager/backups/adguard/`.

## Containers

An AdGuard Home in Docker or Podman is managed through its web address. The host's service then cannot update or restart it, read its configuration file, or restore it. Unbound runs on the host at 127.0.0.1, which a container with its own network cannot reach, so set upstream servers for that node. A container that publishes port 53 answers on virtual addresses too.

## Changes made in AdGuard Home itself

Its interface keeps working. The node notices a change within 30 seconds. **Settings > General** decides what follows:

| Choice | Effect |
|---|---|
| Ask first (default) | The change stays on that node until you accept it for all, keep it there only, or undo it |
| Accept | It is copied to all nodes |
| Undo | The cluster value returns |

If the cluster value changed too, you are always asked. Neither value is overwritten before you decide.

Settings that belong to one machine are never copied: listening addresses, certificates, passwords, DHCP, and lists read from local files. **Synchronization > What is synchronized** has the full table.
