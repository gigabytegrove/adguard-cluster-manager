#!/bin/sh
# Installs or updates AdGuard Cluster Manager on Linux.
#   curl -fsSL https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest/download/install.sh | sudo sh
# Options (after "sh -s --"): --version X.Y.Z   --no-setup   and any option of "agcm setup".
# When run from an unpacked archive, the files beside this script are used and nothing is downloaded.
set -eu
N=adguard-cluster-manager; REPO=https://github.com/gigabytegrove/$N; LOG=/var/log/$N-install.log
VERSION=""; SETUP=1
say() { echo "$*"; echo "$(date '+%F %T') $*" >> "$LOG" 2>/dev/null || true; }
die() { say "Error: $*"; exit 1; }
ARGS=""
while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION="${2:?}"; shift ;;
    --no-setup) SETUP=0 ;;
    *) ARGS="$ARGS '$(printf %s "$1" | sed "s/'/'\\\\''/g")'" ;;
  esac
  shift
done
[ "$(id -u)" = 0 ] || die "run this with sudo"
[ "$(uname -s)" = Linux ] || die "this script is for Linux; Windows has its own installer"
[ -d /run/systemd/system ] || die "systemd is required"
case "$(uname -m)" in
  x86_64|amd64) A=amd64 ;; aarch64|arm64) A=arm64 ;; armv7*) A=armv7 ;; armv6*) A=armv6 ;; armv5*) A=armv5 ;;
  *) die "unsupported processor: $(uname -m)" ;;
esac
# A 64-bit kernel may run a 32-bit system, for example on Raspberry Pi OS.
if [ "$A" = arm64 ] && [ "$(getconf LONG_BIT 2>/dev/null || echo 64)" = 32 ]; then A=armv7; fi
if [ "$A" != amd64 ] && [ "$A" != arm64 ] && [ -r /proc/cpuinfo ] && grep -qi 'CPU architecture: *7' /proc/cpuinfo && ! grep -qiE '^Features.*(vfpv3|neon)' /proc/cpuinfo; then A=armv6; fi
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
HERE=$(cd "$(dirname "$0")" 2>/dev/null && pwd || echo /nonexistent)
restore() {
  say "Installation failed; restoring the previous files"
  for f in bin/$N libexec/$N/agcm-dnscheck; do
    if [ -e "$T/old/$f" ]; then cp -p "$T/old/$f" "/usr/$f"; else rm -f "/usr/$f"; fi
  done
  if [ -e "$T/old/bin/$N" ]; then systemctl restart $N || true; else systemctl disable --now $N 2>/dev/null || true; rm -f /etc/systemd/system/$N.service /usr/bin/agcm; systemctl daemon-reload; fi
  exit 1
}
archive() { # $1: directory with the two programs
  mkdir -p "$T/old/bin" "$T/old/libexec/$N" /usr/libexec/$N
  for f in bin/$N libexec/$N/agcm-dnscheck; do if [ -e "/usr/$f" ]; then cp -p "/usr/$f" "$T/old/$f"; fi; done
  { install -m 755 "$1/$N" "$T/n" && mv "$T/n" /usr/bin/$N && install -m 755 "$1/agcm-dnscheck" /usr/libexec/$N/agcm-dnscheck && ln -sf $N /usr/bin/agcm && $N service install; } >> "$LOG" 2>&1 || restore
  sleep 2; systemctl is-active --quiet $N || restore
}
if [ -x "$HERE/$N" ] && [ -x "$HERE/agcm-dnscheck" ] && [ "$HERE" != /usr/bin ]; then
  say "Installing from $HERE"; archive "$HERE"
else
  command -v curl >/dev/null || die "curl is required"
  if [ -z "$VERSION" ]; then
    VERSION=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$REPO/releases/latest" | sed 's#.*/tag/v##'); case "$VERSION" in [0-9]*) ;; *) die "no published release was found" ;; esac
  fi
  if command -v apt-get >/dev/null; then K=deb; elif command -v dnf >/dev/null; then K=rpm; else K=tar.gz; fi
  F=${N}_${VERSION}_linux_$A.$K
  say "Downloading $F"
  curl -fsSL -o "$T/$F" "$REPO/releases/download/v$VERSION/$F" || die "the download failed"
  curl -fsSL -o "$T/SHA256SUMS" "$REPO/releases/download/v$VERSION/SHA256SUMS" || die "the checksums could not be downloaded"
  (cd "$T" && grep " $F\$" SHA256SUMS | sha256sum -c - >/dev/null 2>&1) || die "the checksum does not match; nothing was installed"
  say "Checksum verified"
  case $K in
    deb) DEBIAN_FRONTEND=noninteractive apt-get install -y "$T/$F" >> "$LOG" 2>&1 || die "apt-get failed, see $LOG" ;;
    rpm) dnf install -y "$T/$F" >> "$LOG" 2>&1 || die "dnf failed, see $LOG" ;;
    *) mkdir "$T/x"; tar -xzf "$T/$F" -C "$T/x" --strip-components 1; archive "$T/x" ;;
  esac
fi
say "$($N version | head -1) is installed"
if [ "$SETUP" = 0 ] || [ -s /etc/$N/ca.pem ]; then exit 0; fi
if [ -n "$ARGS" ]; then eval "$N setup $ARGS"; elif [ -r /dev/tty ] && [ -t 1 ]; then $N setup < /dev/tty; else say "Next: sudo agcm setup"; fi
