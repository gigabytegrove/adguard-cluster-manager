#!/bin/bash
# Installs the release on this machine and checks it against the real Internet.
# It changes the DNS setup of the machine: use it on disposable systems only.
set -euo pipefail
cd "$(dirname "$0")/.."
D=$(ls -d release/*/ | head -1); V=$(basename "$D")
A=$(uname -m); case $A in x86_64) A=amd64 ;; aarch64) A=arm64 ;; esac
ok() { echo "PASS $*"; }; no() { echo "FAIL $*"; journalctl -u adguard-cluster-manager -u AdGuardHome -u adguard-cluster-manager-resolver --no-pager -n 60 || true; exit 1; }
[ "${1:-}" ] && echo "$1"; . /etc/os-release; echo "$PRETTY_NAME $(uname -m), systemd $(systemctl --version | head -1 | cut -d' ' -f2)"
printf 'a-long-test-password\n' > /root/pw
if command -v apt-get >/dev/null; then apt-get update -qq; apt-get install -y "./$D/adguard-cluster-manager_${V}_linux_$A.deb" >/dev/null; command -v dig >/dev/null || apt-get install -y -qq dnsutils >/dev/null
else dnf install -y -q "./$D/adguard-cluster-manager_${V}_linux_$A.rpm" bind-utils openssl >/dev/null; fi
[ "$(agcm version | head -1 | cut -d' ' -f4)" = "$V" ] && ok "package installs" || no "package version"
agcm setup --unattended --create --cluster-name CI --admin-password-file /root/pw --free-port-53 && ok "setup" || no "setup"
[ "$(dig +short +time=5 @127.0.0.1 example.com | head -1)" ] && ok "UDP resolution" || no "UDP resolution"
[ "$(dig +short +tcp @127.0.0.1 example.com | head -1)" ] && ok "TCP resolution" || no "TCP resolution"
dig +dnssec @127.0.0.1 iana.org | grep -q 'flags:.* ad' && ok "DNSSEC accepts iana.org" || no "DNSSEC validation"
dig @127.0.0.1 dnssec-failed.org | grep -q SERVFAIL && ok "DNSSEC refuses dnssec-failed.org" || no "DNSSEC refusal"
[ "$(dig +short @127.0.0.1 doubleclick.net | head -1)" = 0.0.0.0 ] && ok "official AdGuard list blocks doubleclick.net" || no "filtering"
agcm status; agcm status --json | python3 -c '
import json,sys; d=json.load(sys.stdin); n=d["nodes"][0]
assert n["live"]["sync"]["status"]=="synced", n["live"]["sync"]; assert n["live"]["resolver"]["ok"]; assert n["vipCapable"], n["vipReason"]; print("PASS in sync, resolver healthy, can hold virtual addresses. Memory", n["live"]["system"]["selfRss"]//1048576, "MB")' || no "status"
systemctl stop adguard-cluster-manager; [ "$(dig +short @127.0.0.1 www.iana.org | head -1)" ] && ok "DNS works while the manager is stopped" || no "independence"; systemctl start adguard-cluster-manager
if command -v apt-get >/dev/null; then apt-get remove -y -qq adguard-cluster-manager >/dev/null; else dnf remove -y -q adguard-cluster-manager >/dev/null; fi
[ "$(dig +short @127.0.0.1 example.net | head -1)" ] && ok "DNS works after removing the package" || no "removal"
if command -v apt-get >/dev/null; then apt-get install -y "./$D/adguard-cluster-manager_${V}_linux_$A.deb" >/dev/null; else dnf install -y -q "./$D/adguard-cluster-manager_${V}_linux_$A.rpm" >/dev/null; fi
for i in $(seq 30); do sleep 1; agcm status 2>/dev/null | grep -q 'accepting changes' && break; done; agcm status | grep -q 'accepting changes' && ok "reinstalling finds the kept cluster" || no "reinstall"
agcm uninstall --purge --remove-adguard --remove-resolver >/dev/null; [ ! -e /opt/AdGuardHome ] && [ ! -e /etc/adguard-cluster-manager/node.json ] && ok "complete removal" || no "complete removal"
