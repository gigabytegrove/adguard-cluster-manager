# Changelog

## 1.0.1

- Full live AdGuard DNS registry with a bundled fallback, category and risk filters, record counts, source details and list sizes.
- Explicit cluster-wide confirmation for high-risk or unclassified catalog subscriptions, external blocklists and re-enabling existing blocklists.
- Custom list validation reports known broad rules and rejects truncated files.

- Configure IPv4/IPv6 rate-limit subnet prefixes, a custom EDNS client subnet address, and AdGuard Home statistics collection and exclusions from the cluster UI.
- Configure per-client upstream cache size and enablement in client policies.
- Repeated DNS checks for 10, 30, or 120 rounds from selected nodes, with response counts, DNS errors, latency summaries and cancellation.

## 1.0.0

- Neutral graphite and violet interface; green reserved for health indicators.
- Dashboard shows each configured DNS service address and its current owner.
- Opt-in automatic virtual address membership on the selected shared subnet, including future eligible nodes.
- Fixed node addresses or DHCP reservations; floating addresses remain customer-configured.
- Existing virtual address groups remain manually managed until automatic membership is enabled.

## 1.0.0-rc.1

First release candidate.
