# Uninstalling

First remove the node on the **Nodes** page of another node. That revokes its access.

Removing the program does not stop DNS. AdGuard Home and the resolver keep running with their last settings, and an AdGuard Home that you installed yourself is never removed. Virtual addresses are released.

| Goal | Linux | Windows |
|---|---|---|
| Remove the program, keep its data | `apt remove adguard-cluster-manager` or `dnf remove …` | Uninstall in Settings, or `uninstall.exe /S` |
| Remove its data as well | `agcm uninstall --purge`, then remove the package | Tick **Cluster data**, or add `/PURGE` |
| Remove AdGuard Home and resolver that setup installed | add `--remove-adguard --remove-resolver` to `agcm uninstall` | Tick **AdGuard Home and resolver**, or add `/REMOVEDNS` |

Before the last one, make sure that no device, including this machine, uses it for DNS. The Unbound and Keepalived packages stay; remove them with your package manager.
