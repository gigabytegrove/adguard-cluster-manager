# Cluster and addresses

## How many nodes

| Nodes | Voters | Survives, for DNS | Survives, for changes |
|---|---|---|---|
| 1 | 1 | nothing | nothing |
| 2 | 1 | 1 failure | failure of the non-voting node only |
| 3 | 3 | 2 failures | 1 failure |
| 4 | 3 and a replica | 3 failures | 1 failure |
| 5 | 5 | 4 failures | 2 failures |

A change is saved when a majority of voters has it. Two voters would be worse than one, because either failure would stop changes, so two nodes get one voter. Voters are chosen automatically; you can fix a node's role on its page.

Without a majority every node keeps answering with the last saved settings, you can still sign in and look at everything, and changes wait. Two halves of a split network can never both accept changes.

## Adding nodes

**Nodes > Add node** creates a token. It works once, expires, and contains the fingerprint of your cluster, so a new node cannot be tricked into joining another one. New machines on the same network are listed on the Cluster page. Being listed gives them no access.

Across routed networks, allow TCP 8444 in both directions. If the addresses in the token cannot be reached, enter one yourself when joining.

## Virtual addresses

A virtual address is a DNS address held by one node at a time. When that node fails, another takes it. Give devices two of them, for example `192.168.0.2` and `192.168.0.3`, outside your DHCP range. In Omada: **Settings > Wired Networks > LAN**, edit the network, set DNS Server to Manual, and enter both.

- All members must share one Layer 2 network. Use one or more addresses per network.
- The first node in the list is preferred. Put a different node first for each address to share the load.
- Use fixed member addresses (static configuration or DHCP reservations). The floating addresses must not be assigned permanently to any node.
- Enable automatic membership for each virtual address to include healthy eligible nodes on its shared Layer 2 subnet, including new cluster members. The new member waits 60 seconds before starting VRRP so existing peers can learn it. This feature requires all nodes to run 1.0.0 or later. Automatic membership can be disabled to select nodes manually. It does not force a healthy current owner to give up an address; use Move here if desired.
- A node gives up its addresses when its DNS health check fails repeatedly, not merely when a process stops. The check is answered inside the node, so a shared Internet outage does not make every node give up. When Internet-reachability tracking is configured, a node that loses reachability has its VRRP priority reduced; if another healthy member has a higher effective priority, it can take over.
- With automatic preferred ownership enabled, healthy preferred nodes can reclaim addresses after the configured preemption delay (at least 30 seconds for automatically balanced addresses). With manual placement and preemption disabled, an address stays where it is after a failure. Moving back can cause a second brief interruption.
- Expect a few seconds without an answer. Devices repeat the question or use the second address.
- Nodes exchange VRRP messages directly (unicast), which also works on switches that filter multicast.
- Every 30 seconds each member checks whether an unknown device answers for the address, and warns you.

Keepalived runs as its own service. Addresses move even if this software is stopped.

### Windows and other networks

Windows has no VRRP service that we could verify as safe for this, so Windows nodes do everything except hold virtual addresses. Give devices the nodes' own addresses instead.

For one address across routed networks, announce it from each node with a routing daemon such as FRR or BIRD, using BGP or OSPF. Run `/usr/libexec/adguard-cluster-manager/agcm-dnscheck check` as its health check: it exits with 0 while DNS works. AdGuard Home must listen on `0.0.0.0`. This software does not configure routing.

## Maintenance

**Maintenance** on a node's page moves its virtual addresses away. DNS on its own address continues until you stop it.

### Automatic preferred ownership

Starting with 1.0.1, enabled automatic-membership addresses spread preferred ownership across their network's ready members. Once every node is updated and all members are healthy with VRRP running, the leader adjusts at most one preference per balancing cycle. Keepalived performs the actual move with at least 30 seconds of preemption delay; no member is forced into fault by the balancing process. The automatic placement checkbox can be turned off independently of automatic membership. Manual reordering or an explicit Move here pins that address's preference. Vote count does not affect data-plane failover. One VRRP address has one owner at a time, so two addresses can use at most two nodes simultaneously; clients choose between the two addresses. Other eligible members remain available for takeover.

### Understanding ownership changes

The management leader and the owner of a virtual address are independent. VRRP priorities are assigned from each address's member order (200 for the first member, 190 for the second, 180 for the third, and so on, with a minimum of 110). DNS response times in the dashboard are monitoring measurements, not scores used to move addresses. A DNS health failure, loss of VRRP advertisements, maintenance, manual movement, a returning preferred node, or an automatic placement adjustment can change ownership. A single healthy node can temporarily hold multiple addresses. The automatic planner spreads preferred ownership when all members are ready; it preserves the existing preference on ties rather than rotating addresses periodically. Default timings are one-second VRRP advertisements, DNS checks every two seconds, two failed checks before fault, and three successful checks before recovery. Actual takeover times also depend on the configured checks, protocol timers and network conditions.

To investigate a move, open **Virtual IPs**, inspect the address's member priorities and failover history, and correlate the time with cluster events or maintenance activity. The current owner alone does not identify the cause of a move.

### Configuration revision

The revision shown in the header is the latest committed shared DNS configuration revision. It advances when a shared configuration section actually changes, such as DNS records, filtering or resolver policy. An unchanged configuration, DNS requests, leadership elections, VIP ownership changes and software upgrades do not themselves increment this number. **History** shows the committed configuration changes; **Synchronization** shows how nodes have applied them. A software version such as 1.0.3 is separate from the configuration revision.
