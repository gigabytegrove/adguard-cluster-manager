#!/bin/sh
# $1 is "remove" or "upgrade" for deb, and the number of remaining versions for rpm.
case "$1" in
  remove|0)
    [ -x /usr/bin/adguard-cluster-manager ] && /usr/bin/adguard-cluster-manager uninstall --packaged || true
    [ -d /run/systemd/system ] && systemctl disable adguard-cluster-manager.service >/dev/null 2>&1 || true
    echo "AdGuard Home and the resolver keep running with their last configuration."
    ;;
esac
exit 0
