#!/bin/sh
set -e

# Preserve the upgrade path for enrolled AGCM installations.
if [ -s /etc/adguard-cluster-manager/ca.pem ]; then
    exit 0
fi

/bin/sh -s <<'AGCM_SYNC_PREFLIGHT'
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
