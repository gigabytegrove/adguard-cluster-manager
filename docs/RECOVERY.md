# Backup and recovery

## What is backed up

Each node makes a backup every night and before updates, reads it back and checks it. It is in `/var/lib/adguard-cluster-manager/backups` or `%ProgramData%\AdGuardClusterManager\data\backups`.

| | Plain | Encrypted |
|---|---|---|
| Lists, rules, clients, records, resolver, virtual addresses, settings | yes | yes |
| This node's `AdGuardHome.yaml` | without passwords and keys | complete |
| Users, cluster keys, notification passwords | no | yes |

Keep an encrypted backup somewhere else. Without its passphrase nobody can open it.

## Undo a change

**History > Configuration > Roll back to this**. It creates a new revision, so you can return.

## Restore a backup

**Backups > Restore** shows what differs and lets you choose. Any backup can be restored into any cluster, including a new one.

## One node is lost

Remove it on the Nodes page, install the new machine and join it. It receives everything from the others.

## A majority of voters is lost for good

Example: two of three voters have failed disks. DNS still works on the third, but changes are paused.

1. Make sure the lost nodes are really gone or switched off.
2. On the best remaining node (the highest revision in `agcm status`):

   ```sh
   sudo systemctl stop adguard-cluster-manager
   sudo agcm recover-cluster            # explains and prints the confirmation command
   sudo agcm recover-cluster --confirm node_…
   sudo systemctl start adguard-cluster-manager
   ```

3. Set up the other machines again: `sudo agcm uninstall --purge`, install, join with a new token.

All other nodes are revoked in step 2. If they come back, they cannot take part, so there are never two clusters with the same identity.

## Every node is lost

1. Install one machine and create a cluster.
2. **Backups > Restore from a file**.
3. Add your virtual addresses again, because they name nodes that no longer exist. The backup's `cluster.json` lists them.
4. Join the other machines.

User accounts are not restored into a new cluster. An encrypted backup contains them for reference.

## Damaged local data

A damaged history database is moved aside and replaced; you see an event. If consensus data is damaged on one node, remove that node and join it again.
