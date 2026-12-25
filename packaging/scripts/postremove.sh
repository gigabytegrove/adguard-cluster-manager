#!/bin/sh
[ -d /run/systemd/system ] && systemctl daemon-reload || true
if [ "$1" = purge ]; then
  rm -rf /etc/adguard-cluster-manager /var/lib/adguard-cluster-manager /var/log/adguard-cluster-manager
fi
exit 0
