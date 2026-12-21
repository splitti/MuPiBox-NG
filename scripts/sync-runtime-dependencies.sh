#!/usr/bin/env bash
# Idempotently synchronize optional runtime dependencies after an artifact update.
# Failures are warnings: MuPiBox core stays usable even when an optional provider
# or TTS download is temporarily unavailable.
set -u

ROOT="${1:-/opt/mupibox-release/current}"
[[ -d "$ROOT/scripts" ]] || { echo "Missing release scripts directory: $ROOT/scripts" >&2; exit 1; }

failed_steps=()

run_optional() {
    local label="$1"; shift
    echo "MuPiBox: checking $label..."
    if ! "$@"; then
        echo "WARNING: $label synchronization failed; MuPiBox will continue and retry on a later update." >&2
        failed_steps+=("$label")
    fi
}

ensure_pipewire_audio() {
    local package missing=0
    for package in pipewire pipewire-bin wireplumber pipewire-alsa libspa-0.2-bluetooth rtkit; do
        if ! dpkg-query -W -f='${Status}' "$package" 2>/dev/null | grep -q '^install ok installed$'; then
            missing=1
        fi
    done
    if (( missing )); then
        export DEBIAN_FRONTEND=noninteractive
        apt-get update && apt-get install -y --no-install-recommends pipewire pipewire-bin wireplumber pipewire-alsa libspa-0.2-bluetooth rtkit || return 1
    fi
    # RTKit is normally D-Bus activated. Start it now so an upgrade that
    # adds the package can establish RT audio without a second reboot.
    # Respect administrator masking and report failure as an optional warning.
    systemctl start rtkit-daemon.service || return 1
    command -v pw-loopback >/dev/null 2>&1 &&
        command -v pw-record >/dev/null 2>&1 &&
        command -v wpctl >/dev/null 2>&1
}

ensure_power_key_support() {
    local package missing=0
    for package in dbus libpam-systemd; do
        if ! dpkg-query -W "$package" >/dev/null 2>&1; then
            missing=1
        fi
    done
    if (( missing )); then
        export DEBIAN_FRONTEND=noninteractive
        apt-get update && apt-get install -y --no-install-recommends dbus libpam-systemd || return 1
    fi
    # gpio-shutdown generates KEY_POWER. DietPi masks systemd-logind by
    # default, so without this the MuPiHAT button is electrically alive but
    # pressing it does nothing at all.
    systemctl unmask systemd-logind.service || return 1
    systemctl start systemd-logind.service || return 1
    systemctl is-active --quiet systemd-logind.service
}

ensure_camera_tools() {
    command -v v4l2-ctl >/dev/null 2>&1 && return 0
    export DEBIAN_FRONTEND=noninteractive
    apt-get update && apt-get install -y --no-install-recommends v4l-utils
}

ensure_cd_import_tools() {
    command -v cdparanoia >/dev/null 2>&1 && return 0
    export DEBIAN_FRONTEND=noninteractive
    apt-get update && apt-get install -y --no-install-recommends cdparanoia
}

ensure_wireguard_tools() {
    command -v wg >/dev/null 2>&1 && command -v nft >/dev/null 2>&1 && return 0
    export DEBIAN_FRONTEND=noninteractive
    apt-get update && apt-get install -y --no-install-recommends wireguard-tools nftables
}

ensure_cifs_utils() {
    command -v mount.cifs >/dev/null 2>&1 && return 0
    export DEBIAN_FRONTEND=noninteractive
    apt-get update && apt-get install -y --no-install-recommends cifs-utils
}

# WebDAV shares are mounted with rclone over FUSE. A dedicated installer
# also supports automatic on-demand repair without blocking NAS requests.
ensure_webdav_tools() {
    bash "$ROOT/scripts/ensure-webdav-tools.sh"
}

# Storybook covers require Qt5Compat. Community WebEngine is different:
# it is a large optional dependency and is installed only after an explicit
# request from the Admin's plugin prerequisites section.
ensure_qt5compat_effects() {
    dpkg-query -W -f='${Status}' qml6-module-qt5compat-graphicaleffects 2>/dev/null | grep -q '^install ok installed$' && return 0
    export DEBIAN_FRONTEND=noninteractive
    apt-get update && apt-get install -y --no-install-recommends qml6-module-qt5compat-graphicaleffects
}

ensure_notes_qt_guest() {
    [[ -x "$ROOT/bin/mupi-qt-guest-runner" ]] || return 0
    local package
    for package in qt6-wayland qml6-module-qtwayland-compositor; do
        if ! dpkg-query -W -f='${Status}' "$package" 2>/dev/null | grep -q '^install ok installed$'; then
            export DEBIAN_FRONTEND=noninteractive
            apt-get update && apt-get install -y --no-install-recommends qt6-wayland qml6-module-qtwayland-compositor
            return $?
        fi
    done
}

ensure_system_sounds() {
    local source_dir="$ROOT/system-sounds"
    local target_dir="/srv/mupibox/sounds"
    [[ -d "$source_dir" ]] || return 0
    install -d -m 0775 -o mupibox -g mupibox "$target_dir" || return 1
    local sound
    shopt -s nullglob
    for sound in "$source_dir"/*.wav "$source_dir"/*.mp3 "$source_dir"/*.ogg "$source_dir"/*.flac; do
        install -m 0664 -o mupibox -g mupibox "$sound" "$target_dir/$(basename "$sound")" || return 1
    done
    shopt -u nullglob
}

ensure_local_discovery() {
    local package missing=0
    for package in avahi-daemon libnss-mdns; do
        if ! dpkg-query -W -f='${Status}' "$package" 2>/dev/null | grep -q '^install ok installed$'; then
            missing=1
        fi
    done
    if (( missing )); then
        export DEBIAN_FRONTEND=noninteractive
        apt-get update && apt-get install -y --no-install-recommends avahi-daemon libnss-mdns || return 1
    fi
    systemctl enable --now avahi-daemon.service
}

run_optional "Qt5Compat QML effects (Storybook covers)" ensure_qt5compat_effects
run_optional "Lost Notes Qt guest" ensure_notes_qt_guest
run_optional "bundled MuPi coloring pages" bash "$ROOT/scripts/sync-coloring-pages.sh" "$ROOT"
run_optional "bundled system sounds" ensure_system_sounds
run_optional "power-key handling (MuPiHAT)" ensure_power_key_support
run_optional "central PipeWire audio bus" ensure_pipewire_audio
run_optional "local mDNS discovery" ensure_local_discovery
run_optional "USB camera mode discovery" ensure_camera_tools
run_optional "Audio CD import" ensure_cd_import_tools
run_optional "SMB/CIFS NAS support" ensure_cifs_utils
run_optional "WireGuard client tools" ensure_wireguard_tools
run_optional "WebDAV NAS support" ensure_webdav_tools
run_optional "Audible provider" bash "$ROOT/scripts/install-audible-provider.sh" "$ROOT"
run_optional "Piper TTS engine" bash "$ROOT/scripts/install-piper-engine.sh"
run_optional "mandatory TTS voices" bash "$ROOT/scripts/install-tts-voices.sh" --mandatory-only
run_optional "Spotify Soloist" bash "$ROOT/scripts/install-soloist.sh"
run_optional "go-librespot" bash "$ROOT/scripts/install-go-librespot.sh"
run_optional "Sendspin player" bash "$ROOT/scripts/install-sendspin-player.sh"

# One line at the end of the update log: a single warning gets lost between the
# package messages.
if (( ${#failed_steps[@]} )); then
    printf 'WARNING: %d synchronization step(s) failed: ' "${#failed_steps[@]}" >&2
    printf '%s; ' "${failed_steps[@]}" >&2
    printf 'to repeat them, use "Repair runtime integration" in the mupi shell menu.\n' >&2
fi

exit 0
