#!/usr/bin/env bash
# Build and publish a checksum-verified, locally qualified native release.
# Run from an exact, clean detached checkout under dockeradm's project root.
set -Eeuo pipefail
umask 077
ROOT=/root/builds/adguard-cluster-manager
REPO=gigabytegrove/adguard-cluster-manager
VERSION="$(cat "$(git rev-parse --show-toplevel)/VERSION")"
TAG=v$VERSION
BUILDER=agcm-release-builder:go1.27.5
SOURCE="$(git rev-parse --show-toplevel)"
REVISION="$(git rev-parse HEAD)"
STAMP="$(date +%Y%m%d-%H%M%S)"
OUT="$ROOT/artifacts/$TAG/$STAMP"
LOG="$ROOT/logs/$TAG-release-$STAMP.log"
[[ "$(hostname -s)" == dockeradm && "$EUID" == 0 ]]
[[ "$SOURCE" == "$ROOT"/worktrees/* ]]
[[ "$(cat "$SOURCE/VERSION")" == "$VERSION" ]]
[[ -z "$(git -C "$SOURCE" status --porcelain)" ]]
mkdir -p "$ROOT"/{logs,cache/go-mod,cache/go-build,cache/npm} "$OUT"/{native,fixtures,binaries,verified}
exec > >(tee -a "$LOG") 2>&1
trap 'echo "ERROR at line $LINENO; preserved $OUT and $LOG" >&2' ERR
for tool in git docker gh gzip sha256sum flock; do command -v "$tool" >/dev/null; done
exec 9>"$ROOT/release.lock"; flock -n 9
gh auth status
docker image inspect "$BUILDER" >/dev/null
# Do not overwrite an existing public release or silently replace its artifacts.
if gh release view "$TAG" -R "$REPO" >/dev/null 2>&1; then
  echo "Release $TAG already exists. Refusing to overwrite it."; exit 1
fi
if [[ -n "$(git ls-remote --tags origin "refs/tags/$TAG")" ]]; then
  echo "Tag $TAG already exists. Refusing to replace it."; exit 1
fi
# A complete clone inside a disposable volume, with pinned commit and persistent caches.
git -C "$SOURCE" bundle create "$OUT/source.bundle" HEAD
BUILD_VOLUME="agcm-release-$STAMP-$$"
docker volume create "$BUILD_VOLUME" >/dev/null
trap 'docker volume rm "$BUILD_VOLUME" >/dev/null 2>&1 || true' EXIT
docker run --rm \
  --mount "type=volume,src=$BUILD_VOLUME,dst=/work" \
  --mount "type=bind,src=$OUT,dst=/output" \
  --mount "type=bind,src=$ROOT/cache/go-mod,dst=/go/pkg/mod" \
  --mount "type=bind,src=$ROOT/cache/go-build,dst=/cache/go-build" \
  --mount "type=bind,src=$ROOT/cache/npm,dst=/cache/npm" \
  -e VERSION="$VERSION" -e REVISION="$REVISION" -e GOCACHE=/cache/go-build -e npm_config_cache=/cache/npm \
  --entrypoint bash "$BUILDER" -Eeuo pipefail -c '
    git clone /output/source.bundle /work/src
    cd /work/src
    git checkout --detach "$REVISION"
    [[ "$(git rev-parse HEAD)" == "$REVISION" ]]
    [[ "$(cat VERSION)" == "$VERSION" ]]
    go version; node --version; npm --version; nfpm --version; makensis -VERSION
    bash release.sh
    node --test web/test/*.test.mjs
    python3 docker/test_runtime.py
    AGCM_VLAN_LAB_OUTPUT=/output/fixtures go test ./internal/vip -run "^TestRenderVLANLab$" -count=1 -v
    cp -a "release/$VERSION/." /output/native/
    cp -a build/linux-amd64 /output/binaries/
  '
(cd "$OUT/native" && sha256sum -c SHA256SUMS)
"$OUT/binaries/linux-amd64/adguard-cluster-manager" --version
# Match exactly the compiled binaries and the source just tested.
mkdir -p "$OUT/context"
git -C "$SOURCE" archive HEAD | tar -x -C "$OUT/context"
mkdir -p "$OUT/context/build"
cp -a "$OUT/binaries/linux-amd64" "$OUT/context/build/"
IMAGE="agcm-local:$VERSION-$STAMP"
docker build --platform linux/amd64 --build-arg ARCH=amd64 --build-arg REVISION="$REVISION" \
  -f "$OUT/context/docker/Dockerfile" -t "$IMAGE" "$OUT/context"
docker run --rm --entrypoint /usr/bin/adguard-cluster-manager "$IMAGE" --version
docker run --rm --network none --cap-add NET_ADMIN --cap-add NET_RAW --cap-add SYS_ADMIN \
  --security-opt apparmor=unconfined -e AGCM_TEST=disposable \
  --mount "type=bind,src=$SOURCE/internal/server/service_network.py,dst=/tmp/network.py,readonly" \
  --mount "type=bind,src=$SOURCE/docker/vlan-test.py,dst=/tmp/vlan-test.py,readonly" \
  --entrypoint python3 "$IMAGE" /tmp/vlan-test.py
IMAGE="$IMAGE" bash "$SOURCE/docker/smoke.sh"
docker run --rm --network none --cap-add NET_ADMIN --cap-add NET_RAW --cap-add SYS_ADMIN \
  --security-opt apparmor=unconfined -e AGCM_TEST=disposable \
  --mount "type=bind,src=$SOURCE/internal/server/service_network.py,dst=/tmp/network.py,readonly" \
  --mount "type=bind,src=$OUT/fixtures,dst=/fixtures,readonly" \
  --mount "type=bind,src=$SOURCE/test/vlan-vip-lab.py,dst=/tmp/vlan-vip-lab.py,readonly" \
  --entrypoint python3 "$IMAGE" /tmp/vlan-vip-lab.py
# Archive the qualified image. This does not publish to GHCR or change any node.
docker save "$IMAGE" | gzip -n > "$OUT/native/adguard-cluster-manager-$VERSION-docker-amd64.tar.gz"
(
  cd "$OUT/native"
  [[ ! -e SHA256SUMS.sig ]] # Never invalidate signed checksums.
  find . -maxdepth 1 -type f ! -name SHA256SUMS -printf '%f\n' | LC_ALL=C sort | xargs -r sha256sum > SHA256SUMS
  sha256sum -c SHA256SUMS
)
# Publish a draft, verify its assets, then publish the qualified stable release.
git -C "$SOURCE" tag "$TAG" "$REVISION"
git -C "$SOURCE" push origin "refs/tags/$TAG"
[[ "$(git ls-remote --tags origin "refs/tags/$TAG" | cut -f1)" == "$REVISION" ]]
gh release create "$TAG" -R "$REPO" --draft --verify-tag --title "$TAG" \
  --notes-file "$OUT/native/RELEASE_NOTES.md" "$OUT/native/"*
# Download the actual draft assets and validate the bytes before making it public.
gh release download "$TAG" -R "$REPO" --dir "$OUT/verified"
cmp "$OUT/native/SHA256SUMS" "$OUT/verified/SHA256SUMS"
(cd "$OUT/verified" && sha256sum -c SHA256SUMS)
gh release edit "$TAG" -R "$REPO" --draft=false --prerelease=false --latest
gh release view "$TAG" -R "$REPO" --json tagName,isDraft,isPrerelease,url
[[ "$(gh release view "$TAG" -R "$REPO" --json isPrerelease --jq .isPrerelease)" == "false" ]]
[[ "$(gh api "repos/$REPO/releases/latest" --jq .tag_name)" == "$TAG" ]]
echo "SUCCESS: $TAG is published as a qualified stable release."
echo "Revision: $REVISION"
echo "Artifacts: $OUT/native"
echo "Log: $LOG"
