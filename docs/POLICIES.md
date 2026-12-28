# DNS policies

One AGCM cluster can manage multiple independent DNS configurations. Each node runs one AdGuard Home instance and one DNS policy. Each virtual address belongs to one policy; only nodes assigned to that policy can be its members. All policies share the same replicated control plane, administration accounts and quorum. They are not a security boundary for mutually untrusted administrators.

## Manage policies from the dashboard

Open **DNS Policies** in the main navigation.

1. Select **Create policy**, give it a name, and choose an existing
   policy to copy. An exported AGCM policy can also be imported.
2. Configure Filtering, DNS records, Clients, Security and Resolvers
   through the shortcuts on the policy.
3. Select **Add new node** to generate an enrollment token with the
   destination policy preselected, or **Assign existing node** to
   move an enrolled DNS server into this policy.
4. For existing nodes, complete the maintenance and virtual-address
   requirements and acknowledge replacement of managed DNS settings.
5. Wait for synchronization, verify DNS responses, and return the node
   to service when appropriate.
6. Select **Manage virtual IPs** to open service-address configuration
   with that policy selected.

An existing node has exactly one assigned DNS policy. Assigning another
policy is an intentional configuration replacement, not an additional
layer of filtering. AGCM does not automatically remove existing VIP
memberships or place production nodes into maintenance from this dialog.

Policy creation and assignment remain visible but unavailable when the
cluster cannot safely accept those operations.

## Example: household and child-friendly DNS

| DNS policy | Nodes | Virtual DNS addresses |
| --- | --- | --- |
| Home (renamed Default) | DNS 1, DNS 2, DNS 3, DNS 4 | 192.168.0.2 and 192.168.0.3 |
| Kids | DNS 5, DNS 6, DNS 7 | 172.23.0.2 and 172.23.0.3 |

The addresses are examples, not automatically allocated addresses. Use your actual CIDRs, reserved fixed addresses for every node, unique VRRP router IDs, and appropriate Layer 2 networks. The two VIPs for each group can fail over among healthy eligible members of their own group. They cannot fail over to the other policy. The cluster control plane must be reachable between all sites or VLANs over its authenticated cluster port; VRRP remains local to each service network. Firewall rules, DHCP and physical switch configuration remain the administrator's responsibility.

## Upgrade an existing cluster

1. Back up the existing AGCM state and each node's AdGuard Home configuration. Retain verified 1.0.7 packages and recovery copies.
2. Update all enrolled members to 1.1.0 or later; wait for each to synchronize. Legacy nodes, VIPs, configuration, revisions and local overrides remain in Default. No other policy is created automatically.
3. Open **DNS policies**. Rename Default to Home if desired. Create Kids by copying a policy, or import an exported policy file.
4. Open the Kids policy's DNS settings. Configure filters, blocklists, custom rules, safe search, upstreams, clients and DNS records as appropriate. Changes are scoped to the selected policy, including history and rollback.
5. In **Nodes > Add node**, select Kids when creating an enrollment token. On an existing independent AdGuard Home installation, choose **Adopt as a new policy** instead if its existing configuration should become the new source of truth. Read the join preview before accepting it.
6. Under **Virtual IPs**, select Kids when creating each child-network address. Only nodes in Kids appear as candidates. Choose the correct service network and fixed node interfaces. Verify readiness, then configure the child-network DHCP DNS addresses. Do not advertise Home addresses to child devices if DNS-level filtering is intended.

## Change an existing node's policy

Move the node into maintenance, remove it from every existing VIP member list, and wait for it to release all virtual addresses. Ensure clients do not depend on its fixed address during the change. Open the node's **Local settings**, select the new policy and confirm. This replaces managed DNS settings and clears old policy-specific synchronization state and local exceptions. Wait until the new policy is fully applied, verify DNS on the fixed address, then exit maintenance and add it to the appropriate VIPs. Automatic membership can include eligible nodes of the matching policy. Existing VIP policy assignments are immutable: retire the old VIP safely and recreate it if the same address must serve a different policy. Do not delete an address still distributed by DHCP.

Legacy Default retains existing node-specific overrides and local sections. Additional policies require uniform managed settings; per-node overrides/local sections are not supported for them. Direct AdGuard changes still follow the configured synchronization/divergence handling, scoped to the node's own policy.

Explicitly assigned nodes must have acknowledged application of their policy before they are eligible to hold a VIP. A failed or held synchronization can remove eligibility. No fallback to an unrelated policy is allowed. Plan at least two DNS nodes per policy and use three or more suitable voters for configuration quorum across the cluster. A policy with no eligible members cannot serve its VIPs; an independent DNS node still runs on its fixed address.

## Backups and recovery

- **DNS policies > Export** downloads a policy's managed configuration (not node credentials, history or topology). Treat the export as sensitive.
- Create a policy from an exported JSON file to import it independently.
- Cluster backups include all policy configurations, node associations and VIP topology. Configuration restore previews a source policy from the archive and applies it to the explicitly selected destination policy rather than overwriting every policy. It does not recreate cluster topology.
- Full Raft/state recovery preserves policy topology; use the established [recovery procedure](RECOVERY.md).
- Once policy features are activated, the built-in updater refuses an older unsupported AGCM version. Never manually downgrade to 1.0.x against activated state: an old program cannot enforce policy isolation. A full rollback requires restoring the matching pre-activation state and configurations across the cluster, with DNS traffic safely moved or stopped.

## Qualification

The 1.1.0 candidate includes model, consensus, API, reconciliation/VIP eligibility and storage tests. A real deployment still requires a rolling-upgrade and live multi-policy DNS/VRRP acceptance test on the intended network:

- Query the fixed node addresses and both floating IPs in each policy over UDP and TCP. Confirm a rule unique to Kids is blocked there and allowed in Home, and vice versa for a Home-only test rule.
- Stop or isolate one member at a time. Verify each affected address is acquired by another member of the same policy, never by a different-policy node. Restore the member and verify stability.
- Change a rule in one policy; confirm the other policy's revision, rules and DNS answers remain unchanged.
- Check a configuration rollback, a backup restore preview, node assignment, and recovery from a temporary loss of quorum.
- Verify the child-network DHCP DNS options and any external controls against alternate DNS paths. DNS filtering itself is not a complete parental-control system.

See [service networks](SERVICE-NETWORKS.md), [cluster](CLUSTER.md) and [updating](UPGRADE.md).
