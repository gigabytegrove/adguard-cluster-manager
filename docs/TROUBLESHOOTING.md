# Troubleshooting

Start with **Diagnostics > Check every node**, or `sudo agcm status`. For a report to share, use **Download diagnostic bundle**; passwords and keys are removed from it, but it contains node names and addresses.

| Symptom | Cause and remedy |
|---|---|
| Setup: port 53 is used by … | Stop that program. On Ubuntu allow setup to turn off the `systemd-resolved` listener. On Windows stop **DNS Server** or **Internet Connection Sharing**. |
| Token cannot be used | It is used, expired or incomplete. Create another. |
| Joining: node did not receive the configuration | The cluster cannot reach the new node on TCP 8444. Check firewalls in both directions. |
| Changes are paused | No majority. Bring voters back. DNS is not affected. If they are lost for good, see [recovery](RECOVERY.md). |
| Node shows **Partly applied** | Open its transaction under **Synchronization**. Usually a list's server does not answer. The node keeps trying. |
| Virtual address: nobody holds it | On each member check that DNS works and that the interface is right. `journalctl -u adguard-cluster-manager-vrrp` shows why. |
| Virtual address: held by two nodes | VRRP (IP protocol 112) is blocked between them. |
| Virtual address does not answer, node's own does | AdGuard Home listens on one address only. Set `bind_hosts: [0.0.0.0]` in `AdGuardHome.yaml` and restart it. |
| All lookups fail, resolver is healthy | The network may block or redirect port 53 to the outside. Test with `dig @198.41.0.4 . NS`. Either allow it, or forward to a server under **Resolvers**. |
| One site fails with SERVFAIL | Its DNSSEC may be broken. Check at dnsviz.net. |
| A local name on a public domain is missing | Rebinding protection removed the private address. Add the domain under **Resolvers > Domains that may use private addresses**. |
| AdGuard Home rejected the stored credentials | You changed its password. Enter it on the node's page under **AdGuard Home**. |
| Forgotten password | `sudo agcm reset-password --user admin` on any node, while there is a majority. |

Logs: `journalctl -u adguard-cluster-manager`, `-u adguard-cluster-manager-resolver`, `-u adguard-cluster-manager-vrrp`, `-u AdGuardHome`. On Windows: `%ProgramData%\AdGuardClusterManager\logs`.
