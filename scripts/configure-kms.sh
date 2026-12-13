#!/usr/bin/env bash
# Ensure the modern Raspberry Pi KMS/DRM graphics stack required by Qt EGLFS.
set -euo pipefail

if [[ ${EUID:-$(id -u)} -ne 0 ]]; then
    echo "Run as root: sudo bash scripts/configure-kms.sh" >&2
    exit 1
fi

CONFIG=""
for candidate in /boot/firmware/config.txt /boot/config.txt; do
    if [[ -f "$candidate" ]]; then
        CONFIG="$candidate"
        break
    fi
done
[[ -n "$CONFIG" ]] || { echo "No Raspberry Pi config.txt found." >&2; exit 1; }

BACKUP="${CONFIG}.mupibox-before-kms"
[[ -e "$BACKUP" ]] || cp -a "$CONFIG" "$BACKUP"

if grep -Eq '^[[:space:]]*dtoverlay=vc4-fkms-v3d' "$CONFIG"; then
    echo "Legacy FKMS is active in $CONFIG; refusing to stack KMS on top." >&2
    exit 1
fi

# DietPi ships the recommended KMS line commented by default. Prefer enabling
# that existing line so config.txt stays readable; otherwise append it once.
if grep -Eq '^[[:space:]]*#?[[:space:]]*dtoverlay=vc4-kms-v3d(,noaudio)?[[:space:]]*$' "$CONFIG"; then
    sed -i -E 's|^[[:space:]]*#[[:space:]]*dtoverlay=vc4-kms-v3d(,noaudio)?[[:space:]]*$|dtoverlay=vc4-kms-v3d,noaudio|' "$CONFIG"
else
    printf '\n%s\n' '# MuPiBox-NG: Qt EGLFS requires KMS/DRM' >> "$CONFIG"
    printf '%s\n' 'dtoverlay=vc4-kms-v3d,noaudio' >> "$CONFIG"
fi

# Ask systemd to load the DRM/render modules as early as possible on every
# subsequent boot. The device-tree overlay selects the actual outputs; these
# module names are harmless when already built in or loaded.
install -d -m 0755 /etc/modules-load.d
cat >/etc/modules-load.d/mupibox-display.conf <<'EOF'
vc4
v3d
EOF
chmod 0644 /etc/modules-load.d/mupibox-display.conf

echo "MuPiBox KMS/DRM graphics configured in $CONFIG."
echo "Early module preload: /etc/modules-load.d/mupibox-display.conf"
echo "Backup: $BACKUP"
echo "A reboot is required if /dev/dri is not available yet."
