#!/bin/bash
# Quick development package for the lab.
set -e
cd "$(dirname "$0")/.."
(cd web && npm run build 2>/dev/null | tail -1)
./build.sh linux/amd64
VERSION=$(cat VERSION) NFPM_ARCH=amd64 BIN=build/linux-amd64 nfpm package -f packaging/nfpm.yaml -p deb -t build/ | tail -1
