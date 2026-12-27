# Architecture

```
 devices ──▶ virtual address (Keepalived) ──▶ AdGuard Home :53 ──▶ Unbound 127.0.0.1:5335 ──▶ root, TLD, domain servers
                                                   ▲                        ▲
                                        HTTP API   │      config + reload   │
                                             ┌─────┴────────────────────────┴─────┐        TLS 1.3, both sides
                                             │  adguard-cluster-manager (one per node) │◀──── Raft and node calls ────▶ other nodes
                                             └────────────────────────────────────┘
```

The manager is never in the path of a DNS query. AdGuard Home, Unbound and Keepalived are separate system services.

| Package | Task |
|---|---|
| `internal/consensus` | HashiCorp Raft, replicated state, TLS port shared by three protocols (ALPN) |
| `internal/agh` | AdGuard Home API, synchronized sections, detection, installation |
| `internal/resolver`, `internal/vip` | Unbound and Keepalived |
| `internal/server` | Service, reconciliation, monitoring, web API, setup, backups, updates |
| `internal/store` | SQLite for history that belongs to one node |
| `internal/platform` | Everything specific to Linux or Windows |
| `cmd/agcm-dnscheck` | Health check that Keepalived runs |
| `web` | Interface (Preact, Tailwind), embedded in the program |

## What is stored where

Raft: configuration with history, nodes, users, tokens, virtual addresses, settings, result per node. SQLite on each node: queries, measurements, events, transactions with payloads, audit log. Queries never pass through Raft; a search asks every node.

Each node also writes the last applied state to `state.json`. Raft replays its log only after an election, and an election needs the member list to authenticate. Without that copy, a cluster could not start again after all nodes lost power together.

## DNS policy isolation

From 1.1.0, each policy has separate sections, revisions and history in the Raft state. Existing legacy fields represent Default, so an unchanged single-policy cluster keeps its data through an upgrade. Node assignments and VIP membership carry a policy ID, and the state machine rejects cross-policy membership. Reconciliation, application acknowledgements and synchronization transaction history are scoped to the node’s policy. The DNS data plane stays local; policies do not introduce a proxy, database server or additional runtime dependency. Raft quorum and administrator access remain shared. See [DNS policies](POLICIES.md).

## Synchronization

AdGuard Home's settings are divided into 14 sections. Each has a canonical form, so that values can be compared. For every section a node remembers two hashes: what it saw after its last action, and what the cluster wanted then.

| Node value now | Cluster value | Meaning |
|---|---|---|
| equals the cluster's | | nothing to do |
| as last seen | changed | apply |
| changed | as before | someone edited AdGuard Home directly: policy decides |
| changed | changed | conflict: a person decides |

The node's own writes are "as last seen", which is why it never reacts to itself.

After writing, the section is read again and compared. If it differs, the previous value is written back. Lists are an exception: those that could be downloaded stay, and the rest are tried again with growing delays up to five minutes.

## Failover health

`agcm-dnscheck` asks AdGuard Home for a random name below `agcm-health.internal`. Unbound answers it from its own configuration. This tests both programs without a cache and without the Internet. A second check asks root servers directly. Failing it only lowers the priority, so an address is not dropped when every node is offline.
