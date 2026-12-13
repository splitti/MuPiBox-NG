#!/usr/bin/env bash
set -euo pipefail
IMAGE="${1:?usage: verify-base-image.sh <mupibox.img|mupibox.img.xz>}"
[[ -f "$IMAGE" ]] || { echo "Image not found: $IMAGE" >&2; exit 1; }
[[ "${EUID:-$(id -u)}" -eq 0 ]] || { echo "Run as root (loop mount required)." >&2; exit 1; }
for cmd in losetup mount umount xz grep python3; do command -v "$cmd" >/dev/null || { echo "Missing: $cmd" >&2; exit 1; }; done
WORK="$(mktemp -d)"; LOOP=""; MNT="$WORK/boot"; IMG="$WORK/image.img"
cleanup(){ set +e; mountpoint -q "$MNT" 2>/dev/null && umount "$MNT"; [[ -n "$LOOP" ]] && losetup -d "$LOOP" >/dev/null 2>&1; rm -rf "$WORK"; }
trap cleanup EXIT INT TERM
mkdir -p "$MNT"
case "$IMAGE" in *.xz) xz -dc "$IMAGE" > "$IMG";; *.img) cp --sparse=always "$IMAGE" "$IMG";; *) echo "Unsupported image suffix" >&2; exit 1;; esac
LOOP="$(losetup --find --show --partscan "$IMG")"; PART="${LOOP}p1"
for _ in $(seq 1 30); do [[ -b "$PART" ]] && break; sleep .1; done
[[ -b "$PART" ]] || { echo "No boot partition" >&2; exit 1; }
mount -o ro "$PART" "$MNT"
for file in dietpi.txt dietpi-wifi.txt Automation_Custom_Script.sh mupibox-base-image.json; do [[ -s "$MNT/$file" ]] || { echo "Missing $file" >&2; exit 1; }; done
grep -q '^AUTO_SETUP_AUTOMATED=1$' "$MNT/dietpi.txt"
grep -q '^AUTO_SETUP_CUSTOM_SCRIPT_EXEC=0$' "$MNT/dietpi.txt"
grep -q 'MUPIBOX_HARDWARE_PROFILE=' "$MNT/Automation_Custom_Script.sh"
grep -q 'https://releases.mupibox.de/installer/install.sh' "$MNT/Automation_Custom_Script.sh"
python3 - "$MNT/mupibox-base-image.json" <<'PY'
import json,sys
p=sys.argv[1]
d=json.load(open(p))
assert d['schema']==1
assert d['profile']
assert d['hardware_profile'] in {'generic','waveshare-5-dsi','waveshare-4.3-dsi'}
assert d['network_mode'] in {'lan','wifi'}
assert len(d['source_sha256'])==64 and len(d['bootstrap_sha256'])==64
print('metadata:', d)
PY
echo "MuPiBox base image verification: OK"
