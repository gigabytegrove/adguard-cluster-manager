#!/bin/bash
# Test lab: real systemd nodes in containers, a private signed DNS root and a local
# mirror of the official AdGuard Home release. Needs root, Docker and Internet access.
#   lab.sh infra            build images and start DNS, mirror and list servers
#   lab.sh node <n> [image] start an empty node at 10.77.0.1<n>
#   lab.sh up [count]       create a cluster from the DEB in ../../build
set -e
cd "$(dirname "$0")"
W=${LAB_DIR:-/var/tmp/agcm-lab}; NET=agcmlab
deb() { ls -t ../../build/adguard-cluster-manager_*amd64.deb ../../release/adguard-cluster-manager_*linux_amd64.deb 2>/dev/null | head -1; }
infra() {
  mkdir -p $W/www/agh $W/www/lists
  docker network inspect $NET >/dev/null 2>&1 || docker network create --subnet 10.77.0.0/24 $NET >/dev/null
  docker build -q --network host -t agcm-lab-node -f Dockerfile.debian . >/dev/null
  docker build -q --network host -t agcm-lab-infra -f Dockerfile.infra . >/dev/null
  B=https://static.adtidy.org/adguardhome/release
  for f in checksums.txt AdGuardHome_linux_amd64.tar.gz version.json; do [ -s $W/www/agh/$f ] || curl -fsSL -o $W/www/agh/$f $B/$f; done
  printf '! Title: Lab ads\n||ads.example.com^\n||tracker.example.com^\n' > $W/www/lists/ads.txt
  printf '! Title: Lab malware\n||evil.example.com^\n' > $W/www/lists/malware.txt
  printf '! Title: Lab allow\n@@||tracker.example.com^\n' > $W/www/lists/allow.txt
  docker rm -f infra >/dev/null 2>&1 || true
  docker run -d --name infra --network $NET --ip 10.77.0.53 --cap-add NET_ADMIN -v $W/www:/www -v $PWD/infra-start.sh:/start.sh agcm-lab-infra bash /start.sh >/dev/null
  for i in $(seq 30); do sleep 1; [ -s $W/www/root.ds ] && docker exec infra dig +short @198.18.0.53 . SOA | grep -q . && return; done
  docker logs infra; exit 1
}
node() {
  docker rm -f n$1 >/dev/null 2>&1 || true
  docker run -d --name n$1 --hostname n$1 --privileged --network $NET --ip 10.77.0.1$1 --tmpfs /run --tmpfs /tmp ${2:-agcm-lab-node} >/dev/null
  sleep 4
  docker exec n$1 bash -c 'cat > /etc/default/adguard-cluster-manager <<X
AGCM_AGH_MIRROR=http://10.77.0.53/agh
AGCM_ALLOW_HTTP_DOWNLOADS=test-only
AGCM_RELEASE_FEED=http://10.77.0.53/release.json
X
printf "[Unit]\nBefore=network.target\n[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/bin/sh -c \"ip route replace 198.18.0.0/24 dev eth0\"\n[Install]\nWantedBy=multi-user.target\n" > /etc/systemd/system/labroute.service; chmod 644 /etc/systemd/system/labroute.service
systemctl enable --now labroute >/dev/null 2>&1; mkdir -p /lab; for f in root.ds root.hints; do curl -s http://10.77.0.53/$f -o /lab/$f; done; printf "correct-horse-battery\n" > /lab/pw; chmod 755 /lab; chmod 644 /lab/*'
}
install() { docker cp -q "$(deb)" n$1:/lab/a.deb; docker exec n$1 bash -c 'apt-get install -y /lab/a.deb >/dev/null 2>&1'; }
R="--root-hints /lab/root.hints --trust-anchor /lab/root.ds"
create() { docker exec n1 agcm setup --unattended --create --cluster-name Lab --node-name n1 --admin-password-file /lab/pw $R --no-blocklist "$@"; }
join() { T=$(docker exec n1 agcm token 2>/dev/null); docker exec n$1 bash -c "echo '$T' > /lab/tok"; i=$1; shift; docker exec n$i agcm setup --unattended --join-file /lab/tok --node-name n$i $R "$@"; }
up() { c=${1:-4}; for i in $(seq $c); do (node $i; install $i) & done; wait; create | tail -1; for i in $(seq 2 $c); do join $i | tail -1; done; }
"$@"
