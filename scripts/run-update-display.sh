#!/usr/bin/env bash
set -euo pipefail

QML="/opt/mupibox-release/current/ui/qtquick/Update.qml"
QMLSCENE="/usr/lib/qt6/bin/qmlscene"
DISPLAY_META="/var/lib/mupibox-ng/updates/display-meta.json"
UI_START="/opt/mupibox-release/current/scripts/ui-start.sh"
INSTALL_MODE=0
if [[ -r "$DISPLAY_META" ]] && grep -Eq '"mode"[[:space:]]*:[[:space:]]*"install"' "$DISPLAY_META"; then
    INSTALL_MODE=1
fi

# The maintenance UI continues after mupibox-ng stops for an update.
# Resolve rotation before launching the standalone Qt scene, using persisted
# settings + active DSI hardware rather than relying on the backend HTTP API.
ORIENTATION_HELPER="/opt/mupibox-release/current/scripts/resolve-update-display-orientation.py"
ORIENTATION_JSON="/var/lib/mupibox-ng/updates/display-orientation.json"
if [[ -f "$ORIENTATION_HELPER" ]]; then
    if python3 "$ORIENTATION_HELPER" > "${ORIENTATION_JSON}.tmp"; then
        mv "${ORIENTATION_JSON}.tmp" "$ORIENTATION_JSON" || true
    else
        rm -f "${ORIENTATION_JSON}.tmp"
    fi
fi

run_qml() {
    "$@" "$QMLSCENE" "$QML" &
    qml_pid=$!
    stopping=0

    clean_stop() {
        stopping=1
        kill -TERM "$qml_pid" >/dev/null 2>&1 || true
    }
    trap clean_stop TERM INT

    set +e
    wait "$qml_pid"
    rc=$?
    set -e
    trap - TERM INT

    if [[ "$stopping" == "1" ]]; then
        exit 0
    fi
    return "$rc"
}

run_eglfs() {
    export QT_QPA_PLATFORM=eglfs
    export QT_QPA_EGLFS_HIDECURSOR=1
    export QT_QPA_EGLFS_ALWAYS_SET_MODE=1
    unset QT_QUICK_BACKEND || true
    # The same screens as the touch interface, also mirrored. Its own folder
    # in /run is gone while that service is stopped.
    export MUPIBOX_KMS_CONFIG=/var/lib/mupibox-ng/updates/display-kms.json
    if [[ -r "$UI_START" ]]; then
        run_qml sh "$UI_START"
    else
        run_qml
    fi
}

run_linuxfb() {
    export QT_QPA_PLATFORM="linuxfb:fb=/dev/fb0"
    export QT_QUICK_BACKEND=software
    run_qml
}

# A fresh install still runs under DietPi's first-run environment. Prefer the
# framebuffer backend there because it is less invasive than taking DRM/KMS
# master mid-install. Normal updates run after boot and keep EGLFS first.
if [[ "$INSTALL_MODE" == "1" && -e /dev/fb0 ]]; then
    run_linuxfb && exit 0
fi

if [[ -d /dev/dri ]] && compgen -G '/sys/class/drm/card*-*' >/dev/null; then
    run_eglfs && exit 0
fi

if [[ -e /dev/fb0 ]]; then
    run_linuxfb && exit 0
fi

echo "No DRM/KMS connector or framebuffer is available for the install/update display." >&2
exit 1
