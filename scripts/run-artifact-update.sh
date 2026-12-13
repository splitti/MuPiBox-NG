#!/usr/bin/env bash
# Wrapper invoked by mupibox-artifact-update@.service. It owns the physical
# display handover so the update UI stays alive while mupibox-ng and the main
# QML UI are stopped/replaced.
set -euo pipefail
# Never change MuPiBox binaries while APT is changing system packages.
# This lock is shared with run-os-package-update.py.
exec 9>/run/mupibox-ng-system-updates.lock
if ! flock -n 9; then
    echo "Another MuPiBox/OS update is active; retry after it completes." >&2
    exit 1
fi

VERSION="${1:?version argument required}"
STATE_DIR="/var/lib/mupibox-ng/updates"
MANIFEST_SOURCE_FILE="$STATE_DIR/pending-manifest-source"
CHANNEL_FILE="$STATE_DIR/pending-channel"
UPDATER="/opt/mupibox-release/current/bin/mupibox-updater"
DISPLAY_UNIT="mupibox-update-display.service"
UI_UNIT="mupibox-ui.service"

if [[ ! -s "$MANIFEST_SOURCE_FILE" || ! -s "$CHANNEL_FILE" ]]; then
    echo "No pending manifest source/channel found in $STATE_DIR; start updates via mupibox-system-agent." >&2
    exit 1
fi
MANIFEST_SOURCE="$(<"$MANIFEST_SOURCE_FILE")"
CHANNEL="$(<"$CHANNEL_FILE")"
# The restricted root:mupibox system-agent intentionally has no
# CAP_DAC_OVERRIDE, so the hand-off directory must remain group-writable.
install -d -m 0770 -o mupibox -g mupibox "$STATE_DIR"

# Persistent update log (see internal/updater/updatelog.go): the journal is in
# RAM on DietPi and the update ends with a reboot. Everything this wrapper and
# the updater print goes to the journal and into this file; boot confirmation
# and the post-update sync append to it after the reboot.
LOG_DIR="$STATE_DIR/logs"
install -d -m 2750 -o root -g mupibox "$LOG_DIR"
LOG_NAME="$(date +%Y%m%d-%H%M%S)-$VERSION.log"
install -m 0640 -o root -g mupibox /dev/null "$LOG_DIR/$LOG_NAME"
printf '%s\n' "$LOG_NAME" >"$LOG_DIR/current"
chmod 0640 "$LOG_DIR/current"
# Keep the newest 15 logs.
{ ls -1 "$LOG_DIR"/*.log 2>/dev/null | sort | head -n -15 | xargs -r rm -f; } || true
exec > >(tee -a "$LOG_DIR/$LOG_NAME") 2>&1
echo "$(date -Is) update to $VERSION (channel $CHANNEL) from $(cat /opt/mupibox-release/current/VERSION 2>/dev/null || echo unknown)"
echo "manifest: $MANIFEST_SOURCE"
echo "free space: $(df -h /opt/mupibox-release 2>/dev/null | awk 'NR==2 {print $4 " of " $2}')"

# Capture theme/language while the backend is still online. Update.qml reads
# this local file directly and therefore has no dependency on mupibox-ng.
if curl -fsS --max-time 2 http://127.0.0.1:8090/api/info >"$STATE_DIR/display-meta.json.tmp" 2>/dev/null; then
    mv "$STATE_DIR/display-meta.json.tmp" "$STATE_DIR/display-meta.json"
else
    printf '{"theme":"modern-dark","language":"de","mode":"update"}\n' >"$STATE_DIR/display-meta.json"
fi
chmod 0644 "$STATE_DIR/display-meta.json"

# Give the independent display something useful to show immediately, before
# the Go updater writes its first status.
cat >"$STATE_DIR/status.json.tmp" <<JSON
{
  "state": "running",
  "stage": "preparing",
  "target_version": "$VERSION",
  "channel": "$CHANNEL",
  "message": "preparing update"
}
JSON
mv "$STATE_DIR/status.json.tmp" "$STATE_DIR/status.json"
chmod 0644 "$STATE_DIR/status.json"

display_started=0
cleanup_display() {
    local rc=$?
    echo "$(date -Is) update wrapper finished (exit $rc)"
    if [[ "$display_started" == "1" ]]; then
        systemctl stop "$DISPLAY_UNIT" >/dev/null 2>&1 || true
        systemctl start "$UI_UNIT" >/dev/null 2>&1 || true
    fi
}
trap cleanup_display EXIT

# EGLFS allows one display owner. Stop the main QML UI first, then start the
# lightweight updater display. mupibox-ng remains online until the update
# engine reaches the backup/activation stage.
systemctl stop "$UI_UNIT" >/dev/null 2>&1 || true
if systemctl start "$DISPLAY_UNIT"; then
    display_started=1
else
    echo "WARNING: independent update display could not be started; continuing update." >&2
fi

"$UPDATER" \
    -manifest="$MANIFEST_SOURCE" \
    -channel="$CHANNEL" \
    -expect-version="$VERSION" \
    -units="mupibox-ng.service,mupibox-system-agent.service" \
    -optional-units="mupibox-spotify.service,mupibox-sendspin.service"

# INST-001: on success, the Go updater itself already installed the
# recovery bootstrap, synchronized the release-owned systemd units/drop-
# ins/daemon-reload, and triggered the boot-confirmation reboot -- see
# Engine.Install's StageRecoveryBootstrap/StageSyncingRuntime/
# StageRebootPending steps. Nothing further to do here; the cleanup_display
# trap below still restores the main UI for the brief remaining window
# before that reboot actually takes effect.
