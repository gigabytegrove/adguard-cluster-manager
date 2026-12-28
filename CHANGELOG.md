# AGCM v1.1.8

## Installation and enrollment

- Require explicit independent-cluster creation; declining enrollment retries or cancels.
- Bind reviewed cluster ID, DNS policy ID, configuration revision and differences to enrollment.
- Reject changed destinations and verify replicated membership and certificate identity.
- Preserve incomplete enrollment identity instead of automatically creating a new cluster.
- Provide setup state and verified enrollment recovery in the CLI and web interface.

## Migration

- Select destination policy on the destination cluster and verify it before source retirement.
- Stage retirement of the last source voting member with encrypted backup and protected original cluster files.
- Preserve AdGuard Home and prevent independent creation or another destination during staged migration.
- Require removal of source service networks and virtual addresses before final retirement.

---

# AGCM v1.1.7

## Dashboard and setup

- Restore the four overview metrics and cluster topology to the top of the dashboard.
- Preserve existing dashboard components, styling and service-network information.
- Persist completed setup checklists in replicated cluster state.
- Align dashboard loading skeletons with the revised section order.

## Rolling updates

- Reconcile node inventories against shared release targets.
- Cache release discovery between requests and coalesce concurrent checks.
- Throttle explicit refreshes and retry failed release sources.
- Prevent incomplete inventories from being presented as fully up to date.
- Disable update installation while required inventory is incomplete.
- Reject incomplete, inconsistent or unreachable cluster inventories before maintenance.
- Require explicit approval for major-version upgrades.
- Verify completed manager update steps before marking a rolling update successful.
- Preserve automatic management reconnection and update progress recovery.

## DNS policies and enrollment

- Provide explicit independent-cluster creation in the interactive installer.
- Support policy-specific enrollment through the CLI and web interface.
- Add CLI token options for existing and newly adopted DNS policies.
- Display the destination cluster and DNS policy during enrollment preview and final review.
- Allow web setup users to select another enrollment token or create an independent cluster.
- Invalidate stale enrollment previews when relevant setup options change.
- Recheck the destination policy and configuration before installation.
- Preserve existing policy-scoped configuration and virtual-address management.

## Regression coverage

- Add shared release inventory, rolling-update preflight and release-cache tests.
- Validate concurrent cache access using the Go race detector.
- Retain existing policy isolation, enrollment, frontend and runtime regression coverage.

---

# AGCM v1.1.6

## Loading experience

- Introduce reusable, content-shaped skeleton screens.
- Add a branded application startup loading shell.
- Improve initial loading across dashboard, cluster, updates,
  configuration, inventory and query views.
- Delay skeleton visibility by 150 milliseconds.
- Use theme-aware placeholders with reduced-motion support.
- Preserve existing content during background refreshes and
  management connection interruptions.
- Retain existing error, retry and empty states.

No changes to DNS processing, cluster consensus, VIP management,
authentication, rolling-update execution or configuration schemas.

---

# AGCM v1.1.5

## Rolling-update recovery qualification

This maintenance release provides a version increment to validate
the management connection recovery and rolling-update monitoring
introduced in v1.1.4.

No application logic, interface, configuration schema, dependencies,
DNS behavior or cluster safety mechanisms have changed.

---

# AGCM v1.1.4

## Management connection recovery

- Detect interrupted management connections and display a persistent reconnecting notice.
- Retry the management event stream automatically with bounded backoff.
- Refresh subscribed API data when the management connection recovers.
- Refresh the session CSRF token after a management service restart.

## Rolling-update monitoring

- Retain the last known update plan during temporary status interruptions.
- Poll update progress every five seconds.
- Prevent starting another update while status is uncertain.
- Automatically retry incomplete release information and refresh installed versions after maintenance.

Existing replicated update plans, DNS health verification, quorum checks,
virtual address placement and rollback mechanisms remain unchanged.

---

# Changelog

## 1.1.3

- Promote DNS Policies to primary navigation.
- Centralize DNS configuration, policy membership and service-address management.
- Add direct policy-specific node enrollment and existing-node assignment.
- Present assignment prerequisites and replacement confirmation before applying changes.
- Display policy synchronization, DNS health and virtual-address status.
- Keep policy management discoverable during mixed-version upgrades.
- Extend browser workflow regression coverage.
- Preserve existing cluster consensus, VLAN isolation and DNS failover safeguards.

## 1.1.2

- Block known competing AdGuard synchronization deployments during native installation and adoption.
- Add Linux package and Windows installer preflight protection.
- Preserve enrolled-node upgrade compatibility.
- Add synchronization detection regression tests.
- Improve migration documentation and private security reporting.
- Publish qualified releases as stable by default.

## 1.1.1

- Fix established UDP and TCP DNS replies on managed VLANs.
- Automatically migrate existing managed firewall policies.
- Preserve VLAN isolation, DHCP, VRRP and subnet-local ICMP.
- Add packet-level DNS regression and combined firewall/VIP tests.
- Derive the dockeradm release version from VERSION.
- Separate release publication from stable promotion.


## 1.1.0 (candidate)

- Independent replicated DNS policies, with backwards-compatible Default configuration, history, and overrides.
- Policy-scoped configuration, filter actions, synchronization, revision history, restore and exports/imports.
- Assign nodes during enrollment or safely reassign existing nodes; adopt an independent AdGuard configuration as a new policy.
- Policy-bound VIP memberships, automatic admission, manual placement validation and application acknowledgement before explicitly assigned members can serve.
- Policy selection and management, guided readiness checklist and clearer DNS configuration labels while preserving the existing design.
- Require all members to support policies before activation; block unsupported in-app downgrades after activation. See [DNS policies](docs/POLICIES.md).
- Permit subnet-local IPv4 ping to managed VLAN addresses and VIPs; atomically refresh previously installed managed VLAN firewall rules without reconfiguring links.
- Candidate verification is not live production qualification.

## 1.0.7

- Prioritize available releases and affected nodes in a prominent update summary with release notes and a clear installation action.
- Keep installation choices and optional OS maintenance in their own card. On-demand maintenance is not counted as a software release.
- Show live rolling progress only while an update is running. Move installed versions and the most recent completed/stopped rollout into separate tabs.
- Preserve per-step diagnostics, safe stop behavior, existing update permissions, sequencing and purple branding.
- Distinguish unavailable release sources, unreachable nodes and externally managed updates from an up-to-date cluster.

## 1.0.6

- New Networks & VLANs navigation and per-node Network & VLANs tab. Create a tagged child directly on a parent without creating a VIP first. Discover existing child tags and use or assign a fixed address to an existing externally managed VLAN.
- Explicit mixed tagged/untagged parent handling, improved duplicate-tag and overlapping-subnet diagnostics, and tests for multiple tags on one parent and labelled address ownership. External VLAN link state, firewall and unrelated addresses are preserved; external isolation remains required.
- Resolver tabs: Overview, DNS providers, Recursion & cache, Private zones, AdGuard upstreams, Compare resolvers and Performance history. Drafts persist when switching tabs.
- Check multiple upstream providers, add custom IPv4 or IPv6 endpoints, edit, remove and reorder individually. Preserve unrelated server selections. Unbound's adaptive server selection is not strict sequential priority. Managed Unbound continues to use one transport per forwarding policy; incompatible custom entries are rejected rather than silently rewritten.
- Virtual IPs tabs: Addresses, Service networks, Eligible nodes and Failover history.
- Cluster, Diagnostics and Security gain focused tabs; diagnostic jobs remain active when switching tabs.
- Preserve the existing purple design and previously released networking configuration. Update all cluster nodes before using the new network operation.
- Release tests include actual rendered Keepalived VLAN failover, Docker startup/restart, mixed-parent VLAN lifecycle, TypeScript checks, Go tests and native packaging. The isolated test does not prove the physical production trunk is configured.


## 1.0.5

- Service-network VIP creation selects the exact configured CIDR and its node-specific links. The VIP editor exposes network setup directly, including when no network exists yet.
- Native managed static VLANs require a real parent, VLAN tag and individually reserved fixed node addresses. Existing externally configured VLAN interfaces are supported. No guessed IPs or management routing changes.
- Activation checks real service addresses and prefixes, UDP and TCP DNS, IPv4 peer ARP adjacency and address conflicts. Service failures are isolated from unrelated management VIPs.
- Node inventory exposes VLAN tag, parent, kind and AGCM ownership when Linux reports them; overview shows current subnet activity and fixed-link/VIP readiness.
- Keep established purple branding and existing management VIP configuration.
- Test coverage includes exact /16 matching, per-node service interfaces, real rendered Keepalived in an isolated three-node tagged VLAN lab and Docker macvlan/ipvlan boot/restart.
- Native production switch trunks, DHCP reservations/leases, IPvlan DHCP, Docker host-mode failover, multiarchitecture image registry publishing, in-app container image replacement and historical ingress attribution remain separately unqualified or unimplemented. Do not assign client DHCP DNS until live VLAN failover is verified.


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

