#!/usr/bin/env bash
# A DRM/DSI panel may be connected while its I2C/USB input node is still
# registering. Give the touch controller a short chance to appear *before*
# Qt EGLFS opens libinput. Always allow the UI to start even when touch is
# absent: a black UI or restart loop would make the device less recoverable.
set -euo pipefail

DRM_ROOT="${MUPIBOX_TOUCH_DRM_ROOT:-/sys/class/drm}"
INPUT_ROOT="${MUPIBOX_TOUCH_INPUT_ROOT:-/sys/class/input}"
STEPS="${MUPIBOX_TOUCH_WAIT_STEPS:-60}"
INTERVAL="${MUPIBOX_TOUCH_WAIT_INTERVAL:-0.1}"

is_dsi_connected() {
    local port
    for port in "$DRM_ROOT"/card*-DSI-*/status; do
        [[ -f "$port" ]] || continue
        [[ "$(cat "$port" 2>/dev/null || true)" == "connected" ]] && return 0
    done
    return 1
}

touch_present() {
    local path name
    for path in "$INPUT_ROOT"/event*/device/name; do
        [[ -f "$path" ]] || continue
        name="$(cat "$path" 2>/dev/null || true)"
        if [[ "${name,,}" =~ (touch|goodix|ilitek|ft5|ft6|edt|raspberrypi-ts|raspberrypi_touch|waveshare|ili21) ]]; then
            return 0
        fi
    done
    return 1
}

# HDMI-only/headless boxes should not wait for a touchscreen.
is_dsi_connected || exit 0
for ((i=0; i<STEPS; i++)); do
    if touch_present; then
        echo "MUPIBOX_TOUCH_READY: touchscreen input device enumerated"
        exit 0
    fi
    sleep "$INTERVAL"
done
# The kernel may have lost the touch device after a warm reboot. There is no
# safe generic I2C reset across Waveshare and official Raspberry Pi panels.
# Log an actionable distinction for remote diagnosis, not a destructive fix.
echo "MUPIBOX_TOUCH_NOT_READY: DSI panel connected, but touchscreen input device absent; check /proc/bus/input/devices and journalctl -b -k" >&2
exit 0
