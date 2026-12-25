#!/bin/sh
set -e
svc=adguard-cluster-manager
[ -d /run/systemd/system ] || exit 0
systemctl daemon-reload || true
systemctl enable "$svc.service" >/dev/null 2>&1 || true
systemctl restart "$svc.service" || true
if [ ! -s /etc/$svc/ca.pem ]; then
  echo "AdGuard Cluster Manager is installed. Next, run: sudo agcm setup"
  echo "Or open https://<this machine>:8443 and unlock it with: sudo agcm setup-code"
fi
exit 0
