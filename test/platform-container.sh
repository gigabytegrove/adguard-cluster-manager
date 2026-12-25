#!/bin/bash
# Runs platform-linux.sh inside a distribution container that boots systemd.
set -euo pipefail
cd "$(dirname "$0")/.."
docker build -q -t agcm-dist - <<X >/dev/null
FROM $1
RUN if command -v apt-get; then apt-get update && apt-get install -y systemd systemd-sysv dbus iproute2 procps curl ca-certificates python3; else dnf install -y systemd iproute procps-ng ca-certificates python3 && (command -v curl || dnf install -y curl); fi
RUN systemctl mask systemd-resolved getty.target console-getty.service 2>/dev/null || true
CMD ["/sbin/init"]
X
docker rm -f dist >/dev/null 2>&1 || true
docker run -d --name dist --privileged --cgroupns=private --tmpfs /run --tmpfs /tmp -v "$PWD:/src" agcm-dist >/dev/null
sleep 6; docker exec dist /src/test/platform-linux.sh "$1"
