# Security

## Between nodes

One port (8444) with TLS 1.3 and certificates on both sides. A connection is accepted only if the certificate comes from the cluster's own authority, names a present member, **and** has exactly the fingerprint recorded for that member. A certificate alone is therefore not enough, and removing a node ends its access at once, including open connections.

Each node creates its private key itself and never sends it. Certificates last a year and are renewed 60 days before they expire.

An enrollment token holds a random 256-bit secret and the fingerprint of the cluster's authority. It works once and expires. The cluster stores only its hash. The new node checks the fingerprint before it sends the secret.

The authority's key and stored notification passwords are encrypted with a cluster key that every member holds. This is needed so that any node can take over. **It also means that every member could read them. If a node was compromised rather than merely retired, build a new cluster and change the notification passwords.**

## Web interface

- Passwords: Argon2id, at least 10 characters. Optional two-step sign-in (TOTP) with recovery codes.
- Sessions: random tokens in `__Host-` cookies, stored as hashes. Active sessions are extended. Changing a password, blocking a user or ending a session takes effect on every node at once.
- Roles: viewer, operator, administrator. API tokens carry one of these roles.
- Failed sign-ins are limited per address and per user. Changes need a CSRF token. A strict content security policy applies, and the page loads nothing from other servers.
- Every change is recorded with user and address under **History > Who did what**.

## The service

It runs with administrative rights, because it installs packages and controls services. It never passes input to a shell: programs, services and actions come from fixed lists. The page cannot run commands of your choice.

The health-check helper is a separate small program without network listeners.

## Data

DNS queries are stored on the node that answered them, and leave it only when you search or watch them from another node, over the encrypted connection. Nothing is sent to us or anyone else. The software contacts the outside only for updates, filter lists, notifications you configure, and DNS itself. Online checks by AdGuard Home (safe browsing, adult content) are off unless you turn them on.

Secrets are removed before transactions, logs, plain backups and diagnostic bundles are written.

Direct recursion is not encrypted. Your Internet provider can see these lookups. Authoritative servers see the address of your connection.

## Certificates

To use your own certificate for the web interface, run on each node:

```sh
sudo agcm set web-certificate /etc/ssl/node.pem && sudo agcm set web-key /etc/ssl/node.key
sudo systemctl restart adguard-cluster-manager
```

## Downloads

Updates are verified with SHA-256 over HTTPS. Releases built with an update key are also signed with Ed25519, and nodes then refuse unsigned ones.

## Reporting a problem

Use **Security > Report a vulnerability** on GitHub. Please do not open a public issue.
