#!/usr/bin/env bash
# Started by mupibox-runtime-dependencies-sync.service after boot
# confirmation accepted an update: host preparation of the confirmed release
# and its optional runtime dependencies, written to the journal and to the
# persistent update log (see internal/updater/updatelog.go).
set -uo pipefail

ROOT=/opt/mupibox-release/current
LOG_DIR=/var/lib/mupibox-ng/updates/logs
# Shared with run-artifact-update.sh, run-dietpi-update.py and
# run-os-package-update.py.
LOCK=/run/mupibox-ng-system-updates.lock
LOCK_WAIT=1800
log=""
if [[ -d "$LOG_DIR" && -s "$LOG_DIR/current" ]]; then
    name="$(basename "$(head -n1 "$LOG_DIR/current")")"
    [[ -f "$LOG_DIR/$name" ]] && log="$LOG_DIR/$name"
fi

# Installing packages while another update does the same makes one of the two
# fail. An update that is already running finishes first. The wait is limited
# and the sync runs in any case: a stuck job must not cost the confirmed
# release its host preparation.
take_update_lock() {
    if ! { exec 9>"$LOCK"; } 2>/dev/null; then
        echo "WARNING: $LOCK is not available, continuing without it" >&2
        return
    fi
    flock -n 9 && return
    echo "$(date -Is) another update is active, waiting up to $((LOCK_WAIT / 60)) minutes"
    flock -w "$LOCK_WAIT" 9 ||
        echo "WARNING: the other update is still active, continuing without the lock" >&2
}

run() {
    take_update_lock
    echo "$(date -Is) post-update sync of $(cat "$ROOT/VERSION" 2>/dev/null || echo unknown) started"
    # Only this script may keep the lock, not a process the sync leaves behind.
    bash "$ROOT/scripts/sync-runtime-systemd.sh" "$ROOT" --post-boot 9>&-
    local rc=$?
    echo "$(date -Is) post-update sync finished (exit $rc)"
    return "$rc"
}

# Programs that do not know the lock (apt in a terminal) are waited for as well.
apt_conf="$(mktemp)"
trap 'rm -f "$apt_conf"' EXIT
chmod 0644 "$apt_conf"
echo 'DPkg::Lock::Timeout "120";' >"$apt_conf"
export APT_CONFIG="$apt_conf"

if [[ -n "$log" ]]; then
    run 2>&1 | tee -a "$log"
    exit "${PIPESTATUS[0]}"
fi
run
