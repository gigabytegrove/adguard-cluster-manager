# API

Base address: `https://<node>:8443/api/v1`. Every node answers every request, and passes changes on to the leader. Bodies are JSON.

Create a token under **Settings > Users and tokens** and send `Authorization: Bearer agcm_…`. A role includes those before it: viewer, operator, admin.

```sh
curl -H "Authorization: Bearer $TOKEN" https://192.168.0.11:8443/api/v1/config
```

Errors look like `{"error": "text"}`. 400 invalid, 401 not signed in, 403 not allowed, 404 not found, 409 changed meanwhile, 422 refused, 429 too many attempts, 502 node not reachable, 503 no majority.

## DNS policy scope (1.1.0)

Scope DNS settings, configuration history, synchronization and related policy operations with `X-AGCM-Policy: <id>` or `?policy=<id>` (query parameter takes precedence). Without either, the existing Default policy is selected. Unknown policy IDs are rejected. Cluster inventory and administration remain cluster-wide. Use `GET /policies` to obtain IDs and readiness.

## Changing DNS settings

`GET /config` returns each section with a `revision`. Send that number back as `base`; if someone else was faster, you get 409 and nothing changes.

```json
POST /config
{"base": {"rules": 12}, "changes": {"rules": ["||ads.example.com^"]}, "message": "Block ads"}
```

A change replaces the whole section. Sections: `upstreams`, `dns`, `cache`, `access`, `filtering`, `allowlists`, `blocklists`, `rules`, `rewrites`, `safety`, `services`, `clients`, `logging`, `protection`, `resolver`. The answer is `{"revision": 13}`. Follow the result per node in `status` of `GET /config`.

Requests that collect data from all nodes return `items` and `missing`, or one entry per node with `ok` and `error`. A node that did not answer is always named.

## Endpoints

| Request | Role | |
|---|---|---|
| `GET /health` | none | Version, and whether setup is needed |
| `POST /auth/login` | none | `user`, `password`, `code` |
| `GET /auth/me` | viewer | Present account |
| `POST /auth/logout` | viewer | End this session |
| `POST /auth/password` | viewer | Change own password: `current`, `new` |
| `POST /auth/mfa/start` | viewer | Begin two-step setup |
| `POST /auth/mfa/enable` | viewer | Confirm with `pending`, `code`; returns recovery codes |
| `POST /auth/mfa/disable` | viewer | `password` |
| `GET /sessions` | admin | Sessions on all nodes |
| `DELETE /sessions/{id}` | admin | End a session |
| `GET /users` | admin | Users and API tokens |
| `PUT /users/{name}` | admin | Create or change: `role`, `password`, `disabled`, `resetMFA` |
| `DELETE /users/{name}` | admin |  |
| `POST /api-tokens` | admin | `name`, `role`, `days`; the token is returned once |
| `DELETE /api-tokens/{id}` | admin |  |
| `GET /overview` | viewer | Everything on the start page |
| `GET /cluster` | viewer | Quorum, nodes, discovered machines |
| `POST /cluster/rename` | admin | `name` |
| `POST /cluster/transfer` | admin | Make `node` the leader |
| `GET /enroll-tokens` | admin |  |
| `POST /enroll-tokens` | admin | `minutes`, `role` (empty, `voter`, `nonvoter`), optional `policyId` or `newPolicyName` for adoption |
| `DELETE /enroll-tokens/{id}` | admin |  |
| `GET /policies` | viewer | Policy IDs, names, revision, node and VIP IDs, and upgrade readiness |
| `POST /policies` | admin | `name`, `source` (source policy ID), optional `sections` from a policy export |
| `PATCH /policies/{id}` | admin | Rename with `name` |
| `DELETE /policies/{id}` | admin | Only unused non-default policies |
| `GET /policies/{id}/export` | admin | Configuration JSON: name and sections |
| `POST /nodes/{id}/policy` | admin | `policyId`, `confirm: true`; requires maintenance and removal from all VIPs |
| `GET /nodes` | viewer | Nodes with their last report |
| `PATCH /nodes/{id}` | operator | `maintenance`; administrators also `name`, `role`, `rolePinned`, `localSections` |
| `DELETE /nodes/{id}` | admin | Remove and revoke |
| `GET /nodes/{id}/logs/{unit}` | operator | `manager`, `adguard`, `resolver`, `failover`; `lines` |
| `GET /nodes/{id}/metrics` | viewer | `hours` |
| `GET /nodes/{id}/resolver-history` | viewer | `hours` (1–168); local path samples and hourly uncached upstream query summaries |
| `POST /nodes/{id}/service` | operator | `unit`, `action` (`start`, `stop`, `restart`) |
| `POST /nodes/{id}/sync` | operator | Check this node now |
| `POST /nodes/{id}/flush` | operator | Clear caches, or one `name` |
| `POST /nodes/{id}/rotate-certificate` | admin |  |
| `POST /nodes/{id}/adguard-credentials` | admin | Login of an AdGuard Home that setup installed |
| `POST /nodes/{id}/adguard-login` | admin | Store `user`, `password` |
| `POST /nodes/{id}/adguard-backups` | admin | List copies |
| `POST /nodes/{id}/adguard-backup` | admin | Make a copy |
| `POST /nodes/{id}/adguard-restore` | admin | Restore copy `name` |
| `GET /config` | viewer | Sections, overrides, pending changes, status per node |
| `GET /config/capabilities` | viewer | What is synchronized and how |
| `POST /config` | operator | Change sections, see above |
| `GET /config/history` | viewer |  |
| `GET /config/history/{rev}` | viewer | Values before and after |
| `POST /config/rollback` | admin | Return to `revision` |
| `POST /config/pending/{id}` | operator | Direct change: `action` is `accept`, `override` or `reject` |
| `PUT /config/overrides/{node}/{section}` | operator | Value for one node |
| `DELETE /config/overrides/{node}/{section}` | operator |  |
| `GET /sync` | viewer | Transactions; `before` |
| `GET /sync/{node}/{id}` | viewer | Requests, answers, differences, steps |
| `POST /sync/run` | operator | Check all nodes now |
| `GET /queries` | viewer | `domain`, `client`, `node`, `type`, `decision`, `rcode`, `category`, `from`, `to`, `before`, `limit`; times in milliseconds |
| `GET /queries/export` | viewer | As above, with `format` `csv` or `json` |
| `GET /queries/stream` | viewer | Server-sent events `query` and `node` |
| `GET /events/stream` | viewer | Server-sent notices about changed topics |
| `GET /filters` | viewer | Lists as each node sees them, and presets |
| `POST /filters/refresh` | operator | Update lists on all nodes |
| `POST /filters/validate` | operator | Test a list `url` |
| `GET /filters/check` | viewer | What happens to `name`, optionally for `client` |
| `GET /services` | viewer | Services that can be blocked |
| `GET /clients/discovered` | viewer | Devices seen by each node |
| `GET /events` | viewer | `class`, `before` |
| `GET /audit` | operator | Who did what |
| `GET /vips` | viewer | Addresses, holders, history |
| `PUT /vips/{id}` | admin | Change, or create with `new` |
| `DELETE /vips/{id}` | admin |  |
| `POST /vips/{id}/failover` | operator | Move to `node` |
| `POST /diagnostics/run` | operator | All checks on all nodes |
| `POST /diagnostics/lookup` | operator | `name`, `type`, `net`, `target`, `node`, `dnssec`; targets: `adguard`, `resolver`, configured VIP ID, or fixed `probe-cloudflare`, `probe-google`, `probe-quad9`, `probe-quad9-unfiltered`, `probe-adguard`, `probe-adguard-unfiltered` (explicit public DNS comparison; no arbitrary addresses) |
| `GET /diagnostics/bundle` | admin | Archive without secrets |
| `GET /backups` | admin | On this node |
| `POST /backups` | admin | `passphrase` encrypts and adds secrets; `history` |
| `GET /backups/{name}` | admin | Download |
| `DELETE /backups/{name}` | admin |  |
| `POST /backups/restore` | admin | `name` or base64 `data`, `passphrase`; without `sections` it only compares |
| `GET /updates` | viewer | `refresh=1` checks now |
| `POST /updates/plan` | admin | Start: `components`, `allowMajor` |
| `POST /updates/cancel` | admin | Stop after the present step |
| `GET /settings` | viewer |  |
| `PUT /settings` | admin | `settings`, `secrets` |
| `POST /notifications/test/{id}` | admin |  |
