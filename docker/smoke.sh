#!/usr/bin/env bash
# Private Docker-created dummy parents. Never attach to a real LAN.
set -Eeuo pipefail
: "${IMAGE:?}"
for driver in macvlan ipvlan; do
 name="agcm-test-$driver-$$"
 subnet=192.0.2.0/28
 id=
 net=
 cleanup(){
   if [[ -n $id ]]; then
     docker stop -t 40 "$id" >/dev/null || true
     docker rm -v "$id" >/dev/null || true
   fi
   if [[ -n $net ]]; then docker network rm "$net" >/dev/null || true;fi
 }
 trap cleanup EXIT
 net=$(docker network create --driver "$driver" --subnet "$subnet" "$name")
 id=$(docker run -d --network "$name" --cap-add NET_ADMIN --security-opt=no-new-privileges -e "AGCM_NETWORK=$driver" "$IMAGE")
 for pass in 1 2; do
  ok=0
  for i in {1..35}; do
   if docker exec "$id" /usr/local/bin/systemctl health >/dev/null 2>&1 &&
     docker exec "$id" adguard-cluster-manager setup-code >/dev/null 2>&1; then ok=1;break;fi
   sleep 2
  done
  if (( !ok ));then echo "Failed $driver boot $pass";docker inspect -f '{{.State.Status}} {{.State.Error}}' "$id";docker logs "$id" 2>&1 || true;exit 1;fi
  if ((pass==1));then
    docker exec "$id" touch /state/restart-check
    docker restart -t 40 "$id" >/dev/null
  fi
 done
 docker exec "$id" test -e /state/restart-check
 echo "$driver first-run and restart passed"
 cleanup
 trap - EXIT
done

