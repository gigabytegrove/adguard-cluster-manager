#!/usr/bin/env bash
# Builds every release artifact into release/<version>. Needs Go, Node, nfpm and makensis.
# Optional: UPDATE_PUBLIC_KEY + SIGNING_KEY (Ed25519 PEM) sign the checksums;
#           WINDOWS_SIGN names a command that signs the .exe files given as arguments.
set -euo pipefail
cd "$(dirname "$0")"
export VERSION="${VERSION:-$(cat VERSION)}"
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}"
OUT=release/$VERSION; N=adguard-cluster-manager
rm -rf "$OUT" build; mkdir -p "$OUT" build
(cd web && npm ci --no-audit --no-fund && npm run check && npm run build)
python3 tools/notices.py
go vet ./...
go test ./...
./build.sh all
declare -A DEB=([amd64]=amd64 [arm64]=arm64 [armv7]=armhf [armv6]=armhf [armv5]=armel) RPM=([amd64]=x86_64 [arm64]=aarch64 [armv7]=armv7hl [armv6]=armv6hl [armv5]=armv5tel)
for a in amd64 arm64 armv7 armv6 armv5; do
  b=build/linux-$a
  d=build/pkg/$N-$VERSION; rm -rf build/pkg; mkdir -p "$d"
  cp $b/$N $b/agcm-dnscheck install.sh LICENSE THIRD_PARTY_NOTICES.md README.md "$d/"
  tar --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$SOURCE_DATE_EPOCH" -C build/pkg -cf - "$N-$VERSION" | gzip -9n > "$OUT/${N}_${VERSION}_linux_$a.tar.gz"
  BIN=$b NFPM_ARCH=${DEB[$a]} nfpm package -f packaging/nfpm.yaml -p deb -t "$OUT/${N}_${VERSION}_linux_$a.deb" >/dev/null
  BIN=$b NFPM_ARCH=${RPM[$a]} nfpm package -f packaging/nfpm.yaml -p rpm -t "$OUT/${N}_${VERSION}_linux_$a.rpm" >/dev/null
done
V4=$(echo "$VERSION" | sed 's/-.*//').0
for a in amd64 arm64; do
  [ -z "${WINDOWS_SIGN:-}" ] || $WINDOWS_SIGN build/windows-$a/$N.exe
  (cd build/windows-$a && cp ../../LICENSE LICENSE.txt && python3 -I -c "
import sys,zipfile,time
t=time.gmtime(int(sys.argv[2]))[:6]
z=zipfile.ZipFile(sys.argv[1],'w',zipfile.ZIP_DEFLATED,compresslevel=9)
for f in ('$N.exe','LICENSE.txt'):
  i=zipfile.ZipInfo(f,t); i.compress_type=zipfile.ZIP_DEFLATED; z.writestr(i,open(f,'rb').read())
" "../../$OUT/${N}_${VERSION}_windows_$a.zip" "$SOURCE_DATE_EPOCH")
  makensis -V2 -NOCD -DVERSION="$VERSION" -DVERSION4="$V4" -DARCH=$a -DBIN="$PWD/build/windows-$a" -DOUT="$PWD/$OUT/${N}_${VERSION}_windows_${a}_setup.exe" - < <(sed "s#\"\\.\\.\\\\#\"$PWD/#g; s#\"icon.ico\"#\"$PWD/packaging/icon.ico\"#; s#File \"setup-code.cmd\"#File \"$PWD/packaging/setup-code.cmd\"#" packaging/windows.nsi)
  [ -z "${WINDOWS_SIGN:-}" ] || $WINDOWS_SIGN "$OUT/${N}_${VERSION}_windows_${a}_setup.exe"
done
cp build/sbom.cdx.json "$OUT/$N-$VERSION.cdx.json"; cp install.sh THIRD_PARTY_NOTICES.md "$OUT/"
git archive --format=tar.gz --prefix=$N-$VERSION/ -o "$OUT/$N-$VERSION-source.tar.gz" HEAD
[[ -s "docs/releases/v$VERSION.md" ]] || { echo "Missing release notes for v$VERSION" >&2; exit 1; }
cp "docs/releases/v$VERSION.md" "$OUT/RELEASE_NOTES.md"
(cd "$OUT" && sha256sum $(ls | grep -v SHA256SUMS) > SHA256SUMS)
[ -z "${SIGNING_KEY:-}" ] || openssl pkeyutl -sign -rawin -inkey "$SIGNING_KEY" -in "$OUT/SHA256SUMS" | base64 -w0 > "$OUT/SHA256SUMS.sig"
ls -la "$OUT"
