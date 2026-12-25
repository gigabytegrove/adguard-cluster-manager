<p align="center"><img src="web/src/icon.svg" alt="" width="88"></p>
<h1 align="center">AdGuard Cluster Manager</h1>
<p align="center"><strong>Several AdGuard Home servers that act as one, and keep answering when one fails.</strong></p>

Install it on two or more machines. Each gets an official, unmodified AdGuard Home and its own recursive resolver. Lists, rules, clients and records are the same everywhere, and DNS addresses move to a healthy machine by themselves.

- **One configuration.** Change a setting on any node. Every node applies it, reads it back and reports the result. You can inspect each request that was sent and each answer.
- **No main server.** Three voting nodes agree on changes using Raft. Any of them can take over.
- **DNS does not depend on it.** Stop this software on every node, and DNS, filtering, recursion and address failover carry on.
- **No outside DNS provider.** Unbound resolves names from the root servers and validates DNSSEC.
- **Works with what you have.** An existing AdGuard Home is adopted without a reinstall or restart.
- **Nothing else to run.** No Docker, database server, cloud account or licence key.

By [Gigabyte Grove](https://github.com/gigabytegrove). Original author: Brad Trammell. This is an independent project, not affiliated with or endorsed by AdGuard.

## Install

Linux:

```sh
curl -fsSL https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest/download/install.sh | sudo sh
```

Windows: run `adguard-cluster-manager_<version>_windows_amd64_setup.exe` from the [releases](https://github.com/gigabytegrove/adguard-cluster-manager/releases), or the `arm64` one.

Then open `https://<machine>:8443`. The page asks for a code that `sudo agcm setup-code` prints, so nobody else on your network can claim the machine. Repeat on the other machines and choose **Join a cluster**.

## Platforms

| System | AMD64 | ARM64 | ARMv7 | ARMv6 | ARMv5 |
|---|---|---|---|---|---|
| Debian, Ubuntu, Raspberry Pi OS | yes | yes | yes | yes | yes |
| Fedora, Rocky Linux, AlmaLinux | yes | yes | | | |
| Windows 10, 11, Server | yes | yes | | | |
| Virtual DNS addresses | Linux | Linux | Linux | Linux | Linux |

[Compatibility](docs/COMPATIBILITY.md) says which of these were tested on what, and what each cannot do.

## Documentation

[Installation](docs/INSTALL.md) · [Existing AdGuard Home](docs/ADOPTION.md) · [Cluster and addresses](docs/CLUSTER.md) · [Updating](docs/UPGRADE.md) · [Uninstalling](docs/UNINSTALL.md) · [Backup and recovery](docs/RECOVERY.md) · [Troubleshooting](docs/TROUBLESHOOTING.md) · [Security](docs/SECURITY.md) · [API](docs/API.md) · [Architecture](docs/ARCHITECTURE.md) · [Building](docs/BUILDING.md) · [Test results](docs/QUALIFICATION.md)

## Licence

MIT. [Third-party notices](THIRD_PARTY_NOTICES.md).
