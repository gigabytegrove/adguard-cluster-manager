#!/usr/bin/env bash
# Reproducible build. Usage: ./build.sh [all|<os>/<arch> ...]   Targets: see TARGETS.
set -euo pipefail
cd "$(dirname "$0")"
VERSION="${VERSION:-$(cat VERSION)}"
COMMIT="$(git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)"
EPOCH="${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || date +%s)}"
DATE="$(date -u -d "@$EPOCH" +%Y-%m-%dT%H:%M:%SZ)"
export SOURCE_DATE_EPOCH="$EPOCH" CGO_ENABLED=0
TARGETS=(linux/amd64 linux/arm64 linux/armv7 linux/armv6 linux/armv5 windows/amd64 windows/arm64)
[ $# -gt 0 ] && [ "$1" != all ] && TARGETS=("$@")
P=github.com/gigabytegrove/adguard-cluster-manager/internal/brand
LD="-s -w -buildid= -X $P.Version=$VERSION -X $P.Commit=$COMMIT -X $P.BuildDate=$DATE -X $P.UpdateKey=${UPDATE_PUBLIC_KEY:-}"
[ -s web/dist/index.html ] && [ -d web/dist/assets ] || { echo "Build the web interface first: (cd web && npm ci && npm run build)"; exit 1; }
for t in "${TARGETS[@]}"; do
  os=${t%/*} arch=${t#*/} ext="" goarm=""
  [ "$os" = windows ] && ext=.exe
  goarch=$arch
  case $arch in armv5|armv6|armv7) goarch=arm goarm=${arch#armv} ;; esac
  out=build/$os-$arch
  mkdir -p "$out"
  echo "building $os $arch"
  GOOS=$os GOARCH=$goarch GOARM=$goarm go build -trimpath -buildvcs=false -ldflags "$LD" -o "$out/adguard-cluster-manager$ext" ./cmd/adguard-cluster-manager
  [ "$os" != linux ] || GOOS=$os GOARCH=$goarch GOARM=$goarm go build -trimpath -buildvcs=false -ldflags "$LD" -o "$out/agcm-dnscheck" ./cmd/agcm-dnscheck
done
