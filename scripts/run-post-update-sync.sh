#!/usr/bin/env bash
# Started by mupibox-runtime-dependencies-sync.service after boot
# confirmation accepted an update: host preparation of the confirmed release
# and its optional runtime dependencies, written to the journal and to the
# persistent update log (see internal/updater/updatelog.go).
set -uo pipefail

ROOT=/opt/mupibox-release/current
LOG_DIR=/var/lib/mupibox-ng/updates/logs
log=""
if [[ -d "$LOG_DIR" && -s "$LOG_DIR/current" ]]; then
    name="$(basename "$(head -n1 "$LOG_DIR/current")")"
    [[ -f "$LOG_DIR/$name" ]] && log="$LOG_DIR/$name"
fi

run() {
    echo "$(date -Is) post-update sync of $(cat "$ROOT/VERSION" 2>/dev/null || echo unknown) started"
    bash "$ROOT/scripts/sync-runtime-systemd.sh" "$ROOT" --post-boot
    local rc=$?
    echo "$(date -Is) post-update sync finished (exit $rc)"
    return "$rc"
}

if [[ -n "$log" ]]; then
    run 2>&1 | tee -a "$log"
    exit "${PIPESTATUS[0]}"
fi
run
