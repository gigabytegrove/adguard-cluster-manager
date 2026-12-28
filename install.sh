#!/bin/sh
# Installs or updates AdGuard Cluster Manager on Linux.
#   curl -fsSL https://github.com/gigabytegrove/adguard-cluster-manager/releases/latest/download/install.sh | sudo sh
# Options (after "sh -s --"): --version X.Y.Z   --no-setup   and any option of "agcm setup".
# When run from an unpacked archive, the files beside this script are used and nothing is downloaded.
set -eu
N=adguard-cluster-manager; REPO=https://github.com/gigabytegrove/$N; LOG=/var/log/$N-install.log
VERSION=""; SETUP=1
say() { echo "$*"; echo "$(date '+%F %T') $*" >> "$LOG" 2>/dev/null || true; }
die() { say "Error: $*"; exit 1; }
ARGS=""
while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION="${2:?}"; shift ;;
    --no-setup) SETUP=0 ;;
    *) ARGS="$ARGS '$(printf %s "$1" | sed "s/'/'\\\\''/g")'" ;;
  esac
  shift
done
[ "$(id -u)" = 0 ] || die "run this with sudo"
[ "$(uname -s)" = Linux ] || die "this script is for Linux; Windows has its own installer"
[ -d /run/systemd/system ] || die "systemd is required"
case "$(uname -m)" in
  x86_64|amd64) A=amd64 ;; aarch64|arm64) A=arm64 ;; armv7*) A=armv7 ;; armv6*) A=armv6 ;; armv5*) A=armv5 ;;
  *) die "unsupported processor: $(uname -m)" ;;
esac
# A 64-bit kernel may run a 32-bit system, for example on Raspberry Pi OS.
if [ "$A" = arm64 ] && [ "$(getconf LONG_BIT 2>/dev/null || echo 64)" = 32 ]; then A=armv7; fi
if [ "$A" != amd64 ] && [ "$A" != arm64 ] && [ -r /proc/cpuinfo ] && grep -qi 'CPU architecture: *7' /proc/cpuinfo && ! grep -qiE '^Features.*(vfpv3|neon)' /proc/cpuinfo; then A=armv6; fi
# AGCM synchronization conflict preflight.
# Existing enrolled nodes retain their normal upgrade path.
if [ ! -s /etc/$N/ca.pem ]; then
  say "Checking for conflicting AdGuard synchronization software"
  if ! /bin/sh -s <<'AGCM_SYNC_PREFLIGHT'
#!/bin/sh

# Read-only synchronization conflict detection.
# Never stop, disable or remove third-party software.

signature='(^|[^[:alnum:]])(adguardhome[-_]?sync|adguard[-_]?sync|adguard[-_]?home[-_]?sync|sync[-_]?adguardhome|sync[-_]?adguard)([^[:alnum:]]|$)'

matches() {
    printf '%s\n' "$1" | grep -Eiq "$signature"
}

conflicts=0

report() {
    printf '%s\n' "$1"
    conflicts=1
}

scan_containers() {
    runtime="$1"

    command -v "$runtime" >/dev/null 2>&1 || return 0

    if ! containers=$(
        "$runtime" ps -a \
            --format '{{.ID}} {{.Names}} {{.Image}}' \
            2>/dev/null
    ); then
        report "Unable to inspect $runtime containers. Restore runtime access before installation."
        return 0
    fi

    while IFS= read -r entry; do
        [ -n "$entry" ] || continue

        id=${entry%% *}

        if matches "$entry"; then
            report "Conflicting $runtime container: $id. Disable its deployment and remove the container."
            continue
        fi

        if ! metadata=$(
            "$runtime" inspect \
                --format '{{json .Config.Entrypoint}} {{json .Config.Cmd}} {{json .Config.Labels}}' \
                "$id" 2>/dev/null
        ); then
            report "Unable to inspect $runtime container $id."
            continue
        fi

        if matches "$metadata"; then
            report "Conflicting $runtime container: $id. Disable its deployment and remove the container."
        fi
    done <<CONTAINERS
$containers
CONTAINERS
}

scan_containers docker
scan_containers podman

# Include disabled and inactive service definitions.
for directory in \
    /etc/systemd/system \
    /run/systemd/system \
    /usr/lib/systemd/system \
    /lib/systemd/system \
    /etc/systemd/user \
    /usr/lib/systemd/user \
    /etc/init.d \
    /etc/cron.d \
    /etc/cron.hourly \
    /etc/cron.daily \
    /etc/cron.weekly \
    /etc/cron.monthly \
    /var/spool/cron \
    /var/spool/cron/crontabs
do
    [ -d "$directory" ] || continue

    files=$(find "$directory" \
        -maxdepth 3 \
        \( -type f -o -type l \) \
        -print 2>/dev/null || true)

    while IFS= read -r file; do
        [ -n "$file" ] || continue

        if matches "${file##*/}"; then
            report "Conflicting service or scheduled job: $file. Disable and remove its deployment."
        elif [ -f "$file" ] && \
            grep -Eiv '^[[:space:]]*(#|;|$)' "$file" 2>/dev/null |
            grep -Eiq "$signature"
        then
            report "Conflicting synchronization command in: $file. Remove the synchronization service or scheduled job."
        fi
    done <<FILES
$files
FILES
done

if [ -f /etc/crontab ] && \
    grep -Ev '^[[:space:]]*(#|$)' /etc/crontab |
    grep -Eiq "$signature"
then
    report "Conflicting synchronization job in /etc/crontab."
fi

# Inspect process names and executable paths without printing arguments
# that might contain passwords or access tokens.
for process in /proc/[0-9]*; do
    [ -d "$process" ] || continue

    pid=${process##*/}
    executable=$(readlink "$process/exe" 2>/dev/null || true)
    name=$(cat "$process/comm" 2>/dev/null || true)

    if matches "$executable $name"; then
        report "Conflicting synchronization process: PID $pid. Stop and remove its deployment."
    fi
done

if [ "$conflicts" -ne 0 ]; then
    printf '%s\n' \
        "AdGuard Cluster Manager installation blocked." \
        "Disable and remove conflicting AdGuard synchronization software, then retry." \
        "AGCM must be the sole synchronization authority." \
        "Existing AdGuard Home configuration has not been modified."
    exit 1
fi

exit 0
AGCM_SYNC_PREFLIGHT
  then
    die "Remove the conflicting synchronization deployment before retrying"
  fi
fi

T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
HERE=$(cd "$(dirname "$0")" 2>/dev/null && pwd || echo /nonexistent)
restore() {
  say "Installation failed; restoring the previous files"
  for f in bin/$N libexec/$N/agcm-dnscheck; do
    if [ -e "$T/old/$f" ]; then cp -p "$T/old/$f" "/usr/$f"; else rm -f "/usr/$f"; fi
  done
  if [ -e "$T/old/bin/$N" ]; then systemctl restart $N || true; else systemctl disable --now $N 2>/dev/null || true; rm -f /etc/systemd/system/$N.service /usr/bin/agcm; systemctl daemon-reload; fi
  exit 1
}
archive() { # $1: directory with the two programs
  mkdir -p "$T/old/bin" "$T/old/libexec/$N" /usr/libexec/$N
  for f in bin/$N libexec/$N/agcm-dnscheck; do if [ -e "/usr/$f" ]; then cp -p "/usr/$f" "$T/old/$f"; fi; done
  { install -m 755 "$1/$N" "$T/n" && mv "$T/n" /usr/bin/$N && install -m 755 "$1/agcm-dnscheck" /usr/libexec/$N/agcm-dnscheck && ln -sf $N /usr/bin/agcm && $N service install; } >> "$LOG" 2>&1 || restore
  sleep 2; systemctl is-active --quiet $N || restore
}
if [ -x "$HERE/$N" ] && [ -x "$HERE/agcm-dnscheck" ] && [ "$HERE" != /usr/bin ]; then
  say "Installing from $HERE"; archive "$HERE"
else
  command -v curl >/dev/null || die "curl is required"
  if [ -z "$VERSION" ]; then
    VERSION=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$REPO/releases/latest" | sed 's#.*/tag/v##'); case "$VERSION" in [0-9]*) ;; *) die "no published release was found" ;; esac
  fi
  if command -v apt-get >/dev/null; then K=deb; elif command -v dnf >/dev/null; then K=rpm; else K=tar.gz; fi
  F=${N}_${VERSION}_linux_$A.$K
  say "Downloading $F"
  curl -fsSL -o "$T/$F" "$REPO/releases/download/v$VERSION/$F" || die "the download failed"
  curl -fsSL -o "$T/SHA256SUMS" "$REPO/releases/download/v$VERSION/SHA256SUMS" || die "the checksums could not be downloaded"
  (cd "$T" && grep " $F\$" SHA256SUMS | sha256sum -c - >/dev/null 2>&1) || die "the checksum does not match; nothing was installed"
  say "Checksum verified"
  case $K in
    deb) DEBIAN_FRONTEND=noninteractive apt-get install -y "$T/$F" >> "$LOG" 2>&1 || die "apt-get failed, see $LOG" ;;
    rpm) dnf install -y "$T/$F" >> "$LOG" 2>&1 || die "dnf failed, see $LOG" ;;
    *) mkdir "$T/x"; tar -xzf "$T/$F" -C "$T/x" --strip-components 1; archive "$T/x" ;;
  esac
fi
say "$($N version | head -1) is installed"
if [ "$SETUP" = 0 ]; then exit 0; fi
# Membership must be verified by the running manager, not inferred from a CA file.
STATE=""
I=0
while [ "$I" -lt 30 ]; do
  STATE=$("$N" setup-state 2>/dev/null) || STATE=""
  case "$STATE" in needed|member|busy) break ;; esac
  I=$((I+1))
  sleep 1
done
case "$STATE" in
  member) say "Existing cluster membership verified; setup not repeated."; [ -z "$ARGS" ] || die "setup arguments cannot be applied to an enrolled node"; exit 0 ;;
  busy) say "Setup is already running; check the management interface."; exit 0 ;;
  recovery) die "Incomplete cluster identity detected. Preserve its files and check agcm setup-state; do not create another cluster." ;;
  needed) ;;
  *) die "Could not verify setup status. Check systemctl status $N." ;;
esac
if [ -n "$ARGS" ]; then
  # Only explicit unattended setup may run without a controlling terminal.
  if [ -t 0 ]; then eval "$N setup $ARGS"
  elif ( : </dev/tty ) 2>/dev/null; then eval "$N setup $ARGS" </dev/tty
  else eval "$N setup $ARGS" </dev/null
  fi
elif ( : </dev/tty ) 2>/dev/null; then
  "$N" setup </dev/tty
else
  say "Package installed. Setup has not run. Next: sudo agcm setup"
fi
