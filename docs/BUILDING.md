# Building

Needs Go (version in `go.mod`), Node 22, [nfpm](https://nfpm.goreleaser.com) 2.49.2, NSIS and Python 3. On the Gigabyte Grove build server, use `/root/builds/adguard-cluster-manager` as the permanent workspace. All build dependencies, compilation, tests and packaging must run inside a dedicated disposable Docker container. Never install build dependencies on the host.

```sh
./release.sh        # tests, all platforms, packages, checksums → release/<version>/
```

Dependencies are pinned in `go.sum` and `package-lock.json`. Builds use the time of the last commit, so the same commit gives the same programs.

A development package: `test/pack.sh`. One platform: `./build.sh linux/arm64`.

## Releasing

1. Set `VERSION`, update `CHANGELOG.md`, add `docs/releases/v<version>.md`.
2. Build the exact commit in an isolated Docker container on dockeradm, running `./release.sh` there. GitHub Actions are disabled and are not used.
3. Verify the output checksums and create a draft GitHub release targeting the built commit using the existing authenticated GitHub CLI on the host.
4. Verify all uploaded assets, publish the stable release, then remove the dedicated build container. Retain the verified output and logs in the project workspace.

## Signing

Checksums, so that nodes accept only your updates:

```sh
openssl genpkey -algorithm ed25519 -out update-key.pem      # keep this offline
export UPDATE_PUBLIC_KEY=$(openssl pkey -in update-key.pem -pubout -outform DER | tail -c 32 | base64)
SIGNING_KEY=update-key.pem ./release.sh
```

Nodes built with the key refuse unsigned releases, so keep signing from then on.

Windows programs: set `WINDOWS_SIGN` to a command that signs the files it is given, for example a wrapper around `osslsigncode` or `signtool`.

## Tests

| What | Command |
|---|---|
| Unit tests | `go test ./...` |
| Every setting against a real AdGuard Home | `AGH_BIN=/path/AdGuardHome go test ./internal/agh` |
| Full cluster | `test/lab/lab.sh infra && test/lab/lab.sh up 4 && test/qualify.py` |
| Interface | `test/ui.py` with the same cluster |
| One real machine | `test/platform-linux.sh`, `test/platform-windows.ps1` |

The lab runs systemd in containers, with a private, signed DNS root. It needs root and Docker.
