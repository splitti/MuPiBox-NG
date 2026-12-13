#!/bin/sh
# Configure the Waveshare 4.3-inch 800x480 DSI panel used by MuPiBox-NG.
#
# On DietPi, dietpi-display is the correct tool for display mode/rotation.
# The Waveshare panel itself still needs its Raspberry Pi device-tree overlay,
# because dietpi-display does not identify/configure third-party DSI panel drivers.
set -eu

[ "$(id -u)" -eq 0 ] || { echo "Run as root: sudo sh $0" >&2; exit 1; }

if [ -f /boot/firmware/config.txt ]; then
    CONFIG=/boot/firmware/config.txt
elif [ -f /boot/config.txt ]; then
    CONFIG=/boot/config.txt
else
    echo "No Raspberry Pi config.txt found under /boot/firmware or /boot." >&2
    exit 1
fi

PANEL_OVERLAY='dtoverlay=vc4-kms-dsi-waveshare-800x480'
LEGACY_PANEL_OVERLAY='dtoverlay=vc4-kms-dsi-7inch'
KMS_OVERLAY='dtoverlay=vc4-kms-v3d'
OVERLAY_NAME='vc4-kms-dsi-waveshare-800x480'

if [ ! -f "/boot/firmware/overlays/${OVERLAY_NAME}.dtbo" ] && [ ! -f "/boot/overlays/${OVERLAY_NAME}.dtbo" ]; then
    echo "The installed Raspberry Pi kernel does not provide ${OVERLAY_NAME}.dtbo." >&2
    echo "Update the Raspberry Pi kernel/firmware before enabling the Waveshare 4.3-inch profile." >&2
    exit 1
fi

BACKUP="${CONFIG}.mupibox-before-display"
if [ ! -e "$BACKUP" ]; then
    cp -a "$CONFIG" "$BACKUP"
fi

# Older MuPiBox-NG 4.3-inch profiles used the generic Raspberry 7-inch
# overlay. It can drive the picture, but current Raspberry Pi kernels provide
# a dedicated Waveshare 800x480 overlay that also wires the edt-ft5406 touch
# controller correctly. Migrate only the MuPiBox-owned legacy block; do not
# silently rewrite unrelated user display configuration.
LEGACY_MARKER='# MuPiBox-NG: Waveshare 4.3-inch 800x480 DSI'
if grep -Fqx "$LEGACY_MARKER" "$CONFIG"; then
    awk -v marker="$LEGACY_MARKER" -v legacy="$LEGACY_PANEL_OVERLAY" '
        $0 == marker { skip_marker=1; next }
        skip_marker && $0 == legacy { skip_marker=0; next }
        { skip_marker=0; print }
    ' "$CONFIG" > "${CONFIG}.mupibox-tmp"
    cat "${CONFIG}.mupibox-tmp" > "$CONFIG"
    rm -f "${CONFIG}.mupibox-tmp"
fi

# Do not stack a different DSI panel overlay on top of an existing one.
if grep -Eq '^[[:space:]]*dtoverlay=vc4-kms-dsi-' "$CONFIG" && \
   ! grep -Fqx "$PANEL_OVERLAY" "$CONFIG"; then
    echo "A different vc4-kms-dsi-* panel overlay is already configured in $CONFIG." >&2
    echo "Please remove/resolve it manually before installing the MuPiBox Waveshare profile." >&2
    grep -E '^[[:space:]]*dtoverlay=vc4-kms-dsi-' "$CONFIG" >&2 || true
    exit 1
fi

add_line() {
    line=$1
    if ! grep -Fqx "$line" "$CONFIG"; then
        printf '%s\n' "$line" >> "$CONFIG"
    fi
}

if ! grep -Fqx '# MuPiBox-NG: Waveshare 4.3-inch 800x480 DSI' "$CONFIG"; then
    printf '\n%s\n' '# MuPiBox-NG: Waveshare 4.3-inch 800x480 DSI' >> "$CONFIG"
fi

# Qt Quick/EGLFS needs the modern KMS/DRM graphics stack. DietPi v10.5+
# can toggle this via dietpi-config; for an unattended MuPiBox install we
# ensure the same KMS overlay directly and idempotently here.
if ! grep -Eq '^[[:space:]]*dtoverlay=vc4-kms-v3d(,noaudio)?[[:space:]]*$' "$CONFIG"; then
    add_line "$KMS_OVERLAY"
fi

# Raspberry Pi's dedicated overlay for the Waveshare 4.3-inch 800x480 DSI
# panel includes the edt-ft5406 touchscreen element. This is preferable to
# the generic 7-inch clone overlay, which can produce an image while leaving
# touch unavailable on some 4.3-inch revisions.
# Default is DSI1. For Pi 5/CM boards on DSI0, use:
# dtoverlay=vc4-kms-dsi-waveshare-800x480,dsi0
add_line "$PANEL_OVERLAY"

printf '%s\n' \
    "Configured the Waveshare 4.3-inch 800x480 DSI panel in $CONFIG." \
    "Backup: $BACKUP" \
    "A reboot is required." \
    "On DietPi, use 'sudo dietpi-display' after reboot for mode/rotation if needed;" \
    "do not add legacy framebuffer or display_rotate settings."