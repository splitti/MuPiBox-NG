#!/usr/bin/env bash
# Build a MuPiBox first-boot image from an official DietPi Raspberry Pi image.
# The image intentionally reuses the normal DietPi -> MuPiBox release installer
# path. No second updater/package manager is introduced here.
set -euo pipefail
umask 077

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PROFILE="generic-lan"
SOURCE_SHA256="${SOURCE_SHA256:-}"
WIFI_COUNTRY="${MUPIBOX_WIFI_COUNTRY:-}"
WIFI_SSID="${MUPIBOX_WIFI_SSID:-}"
WIFI_KEY="${MUPIBOX_WIFI_KEY:-}"
KEEP_IMG=0
CHECK_ONLY=0

usage() {
    cat <<'USAGE'
Usage:
  sudo scripts/build-base-image.sh [options] <dietpi.img|dietpi.img.xz> <output.img.xz>
  scripts/build-base-image.sh --check

Options:
  --profile NAME       generic-lan (default), generic-wifi,
                       waveshare-5-dsi-lan, waveshare-5-dsi-wifi,
                       waveshare-4.3-dsi-lan, waveshare-4.3-dsi-wifi
  --source-sha256 HEX  verify the supplied DietPi source image/archive first
  --wifi-country CC    write the two-letter regulatory country into dietpi.txt
  --wifi-ssid SSID     write WiFi entry 0 (personal/local builds only)
  --wifi-key KEY       write WiFi entry 0 key (personal/local builds only)
  --keep-img           also keep the uncompressed customized .img
  --check              validate repository templates/prerequisites without mounting

The generated image uses a local /boot/Automation_Custom_Script.sh copied from
this repository and then downloads the signed MuPiBox release through the normal
public installer. WiFi variants with no SSID/key remain intentionally unpaired;
edit dietpi-wifi.txt on the FAT boot partition before first boot.
USAGE
}

fail() { echo "MuPiBox base-image: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || fail "required command missing: $1"; }

profile_files() {
    case "$PROFILE" in
        generic-lan)               DIETPI_TEMPLATE="dietpi-mupibox-lan.txt"; HARDWARE_PROFILE="generic"; NETWORK_MODE="lan" ;;
        generic-wifi)              DIETPI_TEMPLATE="dietpi-mupibox-wifi.txt"; HARDWARE_PROFILE="generic"; NETWORK_MODE="wifi" ;;
        waveshare-5-dsi-lan)       DIETPI_TEMPLATE="dietpi-mupibox-waveshare-5-dsi-lan.txt"; HARDWARE_PROFILE="waveshare-5-dsi"; NETWORK_MODE="lan" ;;
        waveshare-5-dsi-wifi)      DIETPI_TEMPLATE="dietpi-mupibox-waveshare-5-dsi-wifi.txt"; HARDWARE_PROFILE="waveshare-5-dsi"; NETWORK_MODE="wifi" ;;
        waveshare-4.3-dsi-lan)     DIETPI_TEMPLATE="dietpi-mupibox-waveshare-4.3-dsi-lan.txt"; HARDWARE_PROFILE="waveshare-4.3-dsi"; NETWORK_MODE="lan" ;;
        waveshare-4.3-dsi-wifi)    DIETPI_TEMPLATE="dietpi-mupibox-waveshare-4.3-dsi-wifi.txt"; HARDWARE_PROFILE="waveshare-4.3-dsi"; NETWORK_MODE="wifi" ;;
        *) fail "unknown profile: $PROFILE" ;;
    esac
}

validate_templates() {
    profile_files
    local dietpi="$ROOT_DIR/deploy/$DIETPI_TEMPLATE"
    local wifi="$ROOT_DIR/deploy/dietpi-wifi.example.txt"
    local auto="$ROOT_DIR/scripts/dietpi-autoinstall.sh"
    [[ -s "$dietpi" ]] || fail "missing profile template: $dietpi"
    [[ -s "$wifi" ]] || fail "missing WiFi template: $wifi"
    [[ -s "$auto" ]] || fail "missing first-boot installer: $auto"
    grep -q '^AUTO_SETUP_AUTOMATED=1$' "$dietpi" || fail "$DIETPI_TEMPLATE is not unattended"
    grep -q '^AUTO_SETUP_INSTALL_SOFTWARE_ID=$' "$dietpi" || fail "$DIETPI_TEMPLATE must not auto-provision optional packages"
    grep -q '^AUTO_SETUP_CUSTOM_SCRIPT_EXEC=' "$dietpi" || fail "$DIETPI_TEMPLATE has no custom-script hook"
    grep -q 'https://releases.mupibox.de/installer/install.sh' "$auto" || fail "first-boot installer no longer delegates to public MuPiBox installer"
    if [[ "$NETWORK_MODE" == "wifi" ]]; then
        grep -q '^AUTO_SETUP_NET_WIFI_ENABLED=1$' "$dietpi" || fail "$DIETPI_TEMPLATE is not a WiFi profile"
    else
        grep -q '^AUTO_SETUP_NET_ETHERNET_ENABLED=1$' "$dietpi" || fail "$DIETPI_TEMPLATE is not a LAN profile"
    fi
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --profile) [[ $# -ge 2 ]] || fail "--profile needs a value"; PROFILE="$2"; shift 2 ;;
        --source-sha256) [[ $# -ge 2 ]] || fail "--source-sha256 needs a value"; SOURCE_SHA256="$2"; shift 2 ;;
        --wifi-country) [[ $# -ge 2 ]] || fail "--wifi-country needs a value"; WIFI_COUNTRY="$2"; shift 2 ;;
        --wifi-ssid) [[ $# -ge 2 ]] || fail "--wifi-ssid needs a value"; WIFI_SSID="$2"; shift 2 ;;
        --wifi-key) [[ $# -ge 2 ]] || fail "--wifi-key needs a value"; WIFI_KEY="$2"; shift 2 ;;
        --keep-img) KEEP_IMG=1; shift ;;
        --check) CHECK_ONLY=1; shift ;;
        -h|--help) usage; exit 0 ;;
        --*) fail "unknown option: $1" ;;
        *) break ;;
    esac
done

validate_templates
for cmd in awk cp grep sed sha256sum; do need "$cmd"; done

if [[ "$CHECK_ONLY" == "1" ]]; then
    echo "MuPiBox base-image templates: OK"
    echo "profile=$PROFILE hardware=$HARDWARE_PROFILE network=$NETWORK_MODE template=$DIETPI_TEMPLATE"
    exit 0
fi

[[ $# -eq 2 ]] || { usage >&2; exit 2; }
SOURCE="$1"
OUTPUT="$2"
[[ -f "$SOURCE" ]] || fail "source image not found: $SOURCE"
[[ "$OUTPUT" == *.img.xz ]] || fail "output must end in .img.xz"
[[ "${EUID:-$(id -u)}" -eq 0 ]] || fail "image customization requires root (loop mount)"
for cmd in losetup mount umount xz findmnt blockdev python3; do need "$cmd"; done

[[ -n "$SOURCE_SHA256" ]] || fail "Supply the trusted DietPi image SHA-256 via --source-sha256"
if [[ -e "$OUTPUT" || -L "$OUTPUT" || -e "${OUTPUT}.sha256" || -L "${OUTPUT}.sha256" ]]; then fail "Output already exists"; fi
if [[ "$KEEP_IMG" == "1" && ( -e "${OUTPUT%.xz}" || -L "${OUTPUT%.xz}" ) ]]; then fail "Uncompressed output already exists"; fi
if [[ -n "$SOURCE_SHA256" ]]; then
    [[ "$SOURCE_SHA256" =~ ^[0-9A-Fa-f]{64}$ ]] || fail "--source-sha256 must be 64 hex characters"
    actual_source_sha="$(sha256sum "$SOURCE" | awk '{print $1}')"
    [[ "${actual_source_sha,,}" == "${SOURCE_SHA256,,}" ]] || fail "source SHA256 mismatch: expected $SOURCE_SHA256 got $actual_source_sha"
fi

if [[ -n "$WIFI_COUNTRY" ]]; then
    WIFI_COUNTRY="${WIFI_COUNTRY^^}"
    [[ "$WIFI_COUNTRY" =~ ^[A-Z]{2}$ ]] || fail "WiFi country must be a two-letter ISO code"
fi
if [[ "$NETWORK_MODE" != "wifi" && ( -n "$WIFI_SSID" || -n "$WIFI_KEY" || -n "$WIFI_COUNTRY" ) ]]; then
    fail "WiFi options require a *-wifi profile"
fi

WORK="$(mktemp -d)"
LOOP=""
MOUNT_DIR="$WORK/boot"
IMG="$WORK/mupibox-base.img"
cleanup() {
    set +e
    if mountpoint -q "$MOUNT_DIR" 2>/dev/null; then umount "$MOUNT_DIR"; fi
    [[ -n "$LOOP" ]] && losetup -d "$LOOP" >/dev/null 2>&1 || true
    rm -rf "$WORK"
}
trap cleanup EXIT INT TERM
mkdir -p "$MOUNT_DIR"

case "$SOURCE" in
    *.img.xz) xz -dc -- "$SOURCE" > "$IMG" ;;
    *.img) cp --sparse=always -- "$SOURCE" "$IMG" ;;
    *) fail "source must be .img or .img.xz" ;;
esac

LOOP="$(losetup --find --show --partscan "$IMG")"
BOOT_PART="${LOOP}p1"
for _ in $(seq 1 30); do [[ -b "$BOOT_PART" ]] && break; sleep 0.1; done
[[ -b "$BOOT_PART" ]] || fail "boot partition ${BOOT_PART} not found"
mount -o nosuid,nodev,noexec "$BOOT_PART" "$MOUNT_DIR"

# A DietPi Raspberry Pi image always exposes its FAT boot partition to the user.
# Keep all image-specific mutations there so the root filesystem remains the
# upstream DietPi image and normal first-run logic owns OS initialization.
cp "$ROOT_DIR/deploy/$DIETPI_TEMPLATE" "$MOUNT_DIR/dietpi.txt"
cp "$ROOT_DIR/deploy/dietpi-wifi.example.txt" "$MOUNT_DIR/dietpi-wifi.txt"

# Base images carry the exact first-boot bootstrap they were built from rather
# than fetching that shell script separately. The bootstrap itself still hands
# off to releases.mupibox.de and the normal signed release/update path.
{
    echo '#!/bin/bash'
    printf 'export MUPIBOX_HARDWARE_PROFILE=%q\n' "$HARDWARE_PROFILE"
    tail -n +2 "$ROOT_DIR/scripts/dietpi-autoinstall.sh"
} > "$MOUNT_DIR/Automation_Custom_Script.sh"
chmod 0755 "$MOUNT_DIR/Automation_Custom_Script.sh"
sed -i 's#^AUTO_SETUP_CUSTOM_SCRIPT_EXEC=.*#AUTO_SETUP_CUSTOM_SCRIPT_EXEC=0#' "$MOUNT_DIR/dietpi.txt"

if [[ "$NETWORK_MODE" == "wifi" ]]; then
    if [[ -n "$WIFI_COUNTRY" ]]; then
        sed -i "s/^AUTO_SETUP_NET_WIFI_COUNTRY_CODE=.*/AUTO_SETUP_NET_WIFI_COUNTRY_CODE=${WIFI_COUNTRY}/" "$MOUNT_DIR/dietpi.txt"
    fi
    # Avoid interpolating user-controlled network data into sed commands.
    # Credentials are optional, local-only inputs, never public image defaults.
    MUPI_IMAGE_SSID="$WIFI_SSID" MUPI_IMAGE_KEY="$WIFI_KEY" python3 - "$MOUNT_DIR/dietpi-wifi.txt" <<'PY_WIFI'
import os,sys,re,shlex
from pathlib import Path
p=Path(sys.argv[1]);s=p.read_text()
for field,env in (("aWIFI_SSID","MUPI_IMAGE_SSID"),("aWIFI_KEY","MUPI_IMAGE_KEY")):
    value=os.environ[env]
    if not value:continue
    if any(ord(c)<32 or ord(c)==127 for c in value):raise ValueError("Invalid Wi-Fi input")
    s,n=re.subn(r"^"+re.escape(field)+r"\[0\]=.*$",lambda m:field+"[0]="+shlex.quote(value),s,flags=re.M)
    if n!=1:raise ValueError("Unexpected Wi-Fi template")
p.write_text(s)
PY_WIFI
fi

BUILD_UTC="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
SOURCE_NAME="$(basename "$SOURCE")"
SOURCE_HASH="$(sha256sum "$SOURCE" | awk '{print $1}')"
BOOTSTRAP_HASH="$(sha256sum "$MOUNT_DIR/Automation_Custom_Script.sh" | awk '{print $1}')"
cat > "$MOUNT_DIR/mupibox-base-image.json" <<META
{
  "schema": 1,
  "profile": "$PROFILE",
  "hardware_profile": "$HARDWARE_PROFILE",
  "network_mode": "$NETWORK_MODE",
  "source_image": "$SOURCE_NAME",
  "source_sha256": "$SOURCE_HASH",
  "bootstrap_sha256": "$BOOTSTRAP_HASH",
  "built_utc": "$BUILD_UTC",
  "installer": "https://releases.mupibox.de/installer/install.sh"
}
META
sync
umount "$MOUNT_DIR"
LOOP=""
losetup -d "$(losetup -j "$IMG" | cut -d: -f1 | head -n1)" 2>/dev/null || true

mkdir -p "$(dirname "$OUTPUT")"
UNCOMPRESSED="${OUTPUT%.xz}"
if [[ "$KEEP_IMG" == "1" ]]; then
    cp --sparse=always "$IMG" "$UNCOMPRESSED"
fi
(set -o noclobber; xz -T2 -6 -c "$IMG" > "$OUTPUT")
sha256sum "$OUTPUT" > "${OUTPUT}.sha256"

cat <<DONE
MuPiBox base image built successfully.
  profile: $PROFILE
  hardware: $HARDWARE_PROFILE
  network: $NETWORK_MODE
  output: $OUTPUT
  checksum: ${OUTPUT}.sha256
DONE
if [[ "$NETWORK_MODE" == "wifi" && -z "$WIFI_SSID" ]]; then
    echo "  note: WiFi credentials are blank; edit dietpi-wifi.txt on the boot partition before first boot."
fi
