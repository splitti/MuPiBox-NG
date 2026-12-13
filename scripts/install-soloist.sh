#!/usr/bin/env bash
# Install Spotify Soloist from Spotify's official ARM64 download.
# The binary is downloaded on the target device and is never redistributed.
set -euo pipefail

if [[ ${EUID:-$(id -u)} -ne 0 ]]; then
    echo "Run as root: sudo bash scripts/install-soloist.sh" >&2
    exit 1
fi

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN_DIR="/usr/local/lib/mupibox-ng"
TARGET="$BIN_DIR/soloist"
URL="https://soloist-builds.spotifycdn.com/soloist_release_arm64.tar.gz"

if [[ "$(dpkg --print-architecture)" != "arm64" ]]; then
    echo "MuPiBox Soloist integration currently supports arm64 only." >&2
    exit 1
fi

export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y --no-install-recommends ca-certificates curl pipewire pipewire-alsa wireplumber libspa-0.2-bluetooth

install -d -m 0755 "$BIN_DIR" /etc/systemd/system
if [[ ! -x "$TARGET" ]]; then
    tmp="$(mktemp -d)"
    trap 'rm -rf "$tmp"' EXIT
    curl -fL --retry 3 "$URL" -o "$tmp/soloist.tar.gz"
    tar -C "$tmp" -xzf "$tmp/soloist.tar.gz"
    [[ -x "$tmp/soloist" ]] || {
        echo "Spotify archive did not contain an executable soloist binary." >&2
        exit 1
    }
    version="$("$tmp/soloist" --version 2>&1)"
    echo "$version"
    [[ "$version" == *"(linux/aarch64)"* ]] || {
        echo "Downloaded Soloist binary is not linux/aarch64." >&2
        exit 1
    }
    install -m 0755 "$tmp/soloist" "$TARGET"
else
    "$TARGET" --version 2>&1 | head -n1
fi
install -m 0755 "$REPO_DIR/scripts/run-soloist.sh" "$BIN_DIR/run-soloist.sh"
install -m 0755 "$REPO_DIR/scripts/update-soloist.sh" "$BIN_DIR/update-soloist.sh"
install -m 0644 "$REPO_DIR/deploy/mupibox-pipewire.service" /etc/systemd/system/mupibox-pipewire.service
install -m 0644 "$REPO_DIR/deploy/mupibox-wireplumber.service" /etc/systemd/system/mupibox-wireplumber.service
install -m 0644 "$REPO_DIR/deploy/mupibox-audio-bus.service" /etc/systemd/system/mupibox-audio-bus.service
install -m 0644 "$REPO_DIR/deploy/mupibox-soloist.service" /etc/systemd/system/mupibox-soloist.service
install -m 0644 "$REPO_DIR/deploy/mupibox-soloist-update@.service" /etc/systemd/system/mupibox-soloist-update@.service
install -m 0644 "$REPO_DIR/deploy/mupibox-soloist-update.timer" /etc/systemd/system/mupibox-soloist-update.timer
install -m 0644 "$REPO_DIR/deploy/mupibox-spotify.service" /etc/systemd/system/mupibox-spotify.service
install -m 0644 "$REPO_DIR/deploy/mupibox-ng.service" /etc/systemd/system/mupibox-ng.service

systemctl daemon-reload
systemctl enable mupibox-pipewire.service mupibox-wireplumber.service mupibox-audio-bus.service mupibox-soloist.service
systemctl enable --now mupibox-soloist-update.timer
systemctl start --no-block mupibox-soloist-update@auto.service || true
echo "Soloist installed at $TARGET."
echo "Configure the Soloist API key and select playback backend 'soloist', then restart MuPiBox."