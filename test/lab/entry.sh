#!/bin/sh
# give systemd a unified cgroup tree on a cgroup-v1 host
umount -R /sys/fs/cgroup 2>/dev/null; mount -t cgroup2 cgroup2 /sys/fs/cgroup || echo cg2 failed
mkdir -p /sys/fs/cgroup/node-$(hostname); echo $$ > /sys/fs/cgroup/node-$(hostname)/cgroup.procs
umount /sys/fs/cgroup; unshare -C true 2>/dev/null
exec unshare -C sh -c 'mount -t cgroup2 cgroup2 /sys/fs/cgroup; exec /lib/systemd/systemd'
