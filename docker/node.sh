#!/usr/bin/env bash
# Launch a lab node. For DHCP keep this launcher supervised in the foreground.
set -Eeuo pipefail
: "${NAME:?choose a unique node name}" "${MODE:?macvlan, ipvlan or host}" "${IMAGE:?use the tested image ID or digest}"
[[ $NAME =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,49}$ ]]
opts=(--name "$NAME" --hostname "$NAME" --mount "type=volume,src=$NAME-state,dst=/state" --cap-add=NET_ADMIN --security-opt=no-new-privileges --stop-timeout=45 -e "AGCM_NETWORK=$MODE")
case "$MODE" in
host)
 [[ ${DHCP:-0} == 0 ]]
 echo "Host mode shares the host network. Run only one AGCM node per host."
 opts+=(--network host)
 ;;
macvlan|ipvlan)
 if [[ ${DHCP:-0} == 1 ]]; then
  [[ $MODE == macvlan ]]
  : "${PARENT:?choose the physical or tagged LAN parent}" "${MAC:?assign a unique stable locally administered unicast MAC}"
  [[ $MAC =~ ^02(:[a-fA-F0-9]{2}){5}$ ]]
  ip link show dev "$PARENT" >/dev/null
  cid=$(docker run -d "${opts[@]}" --network none -e AGCM_DHCP=1 "$IMAGE")
  temp="ac${cid:0:10}"
  local_link=0
  cleanup(){
    if ((local_link)); then ip link del "$temp" 2>/dev/null || true; fi
    docker stop "$cid" >/dev/null || true
    docker rm "$cid" >/dev/null || true
  }
  trap cleanup EXIT
  trap 'exit 1' TERM INT
  pid=$(docker inspect -f '{{.State.Pid}}' "$cid")
  [[ $pid =~ ^[1-9][0-9]*$ ]]
  ip link add link "$PARENT" name "$temp" address "$MAC" type macvlan mode bridge
  local_link=1
  ip link set dev "$temp" netns "$pid"
  local_link=0
  docker exec "$cid" ip link set "$temp" name lan0
  docker logs -f "$cid" &
  wait "$!"
  exit "$(docker wait "$cid")"
 fi
 : "${NETWORK:?name an existing Docker LAN network}" "${IP:?choose a reserved IP outside DHCP}"
 [[ $(docker network inspect -f '{{.Driver}}' "$NETWORK") == "$MODE" ]]
 if [[ $MODE == ipvlan ]]; then
  m=$(docker network inspect -f '{{index .Options "ipvlan_mode"}}' "$NETWORK")
  [[ -z $m || $m == l2 ]]
 fi
 opts+=(--network "$NETWORK" --ip "$IP")
 ;;
*) echo "Choose macvlan, ipvlan or host" >&2;exit 2;;
esac
docker run -d --restart unless-stopped "${opts[@]}" "$IMAGE"
