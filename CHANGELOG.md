# Changelog

## 1.0.4 (candidate)

- Add replicated service networks, per-node interface bindings, VLAN reconciliation and per-network VRRP sources and health probes.
- Extend the existing VIP editor, dashboard, node diagnostics and IPv4 client-subnet views.
- Add Docker packaging, process supervision, launch and qualification scripts. See docs/SERVICE-NETWORKS.md for limitations.

## 1.0.1

- Distribute preferred VIP ownership across healthy automatic members, with delayed VRRP return and manual-placement override; unchanged consensus and quorum architecture.

- Measure configured local resolution paths every five minutes and retain seven days of samples, compare times for the same upstream policy, and show hourly uncached upstream request timings. Expose parallel upstream response racing explicitly.

- Full live AdGuard DNS registry with a bundled fallback, category and risk filters, record counts, source details and list sizes.
- Explicit cluster-wide confirmation for high-risk or unclassified catalog subscriptions, external blocklists and re-enabling existing blocklists.
- Custom list validation reports known broad rules and rejects truncated files.

- Configure IPv4/IPv6 rate-limit subnet prefixes, a custom EDNS client subnet address, and AdGuard Home statistics collection and exclusions from the cluster UI.
- Configure per-client upstream cache size and enablement in client policies.
- Repeated DNS checks for 10, 30, or 120 rounds from selected nodes, with response counts, DNS errors, latency summaries and cancellation.

- Portable private reverse DNS: implicit OS-resolver fallback is disabled when no private upstream is supplied, preventing failed node enrollment. Explicit private upstreams are unchanged.
- Managed Unbound and direct AdGuard Home provider presets for Cloudflare, Google, Quad9 and AdGuard DNS, with verified IPv4/IPv6 addresses and supported encrypted transports. Preserve custom domain routes and require explicit saves.
- Compare ordinary-DNS latency and answer reliability for existing local DNS paths and fixed public endpoints from selected nodes without changing DNS configuration.

## 1.0.0

- Neutral graphite and violet interface; green reserved for health indicators.
- Dashboard shows each configured DNS service address and its current owner.
- Opt-in automatic virtual address membership on the selected shared subnet, including future eligible nodes.
- Fixed node addresses or DHCP reservations; floating addresses remain customer-configured.
- Existing virtual address groups remain manually managed until automatic membership is enabled.

## 1.0.0-rc.1

First release candidate.
