#!/usr/bin/env bash
# Install the Soloist service and updater. The binary is downloaded only
# after Spotify is enabled and its terms are confirmed.
set -euo pipefail

if [[ ${EUID:-$(id -u)} -ne 0 ]]; then
    echo "Run as root: sudo bash scripts/install-soloist.sh" >&2
    exit 1
fi

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN_DIR="/usr/local/lib/mupibox-ng"

if [[ "$(dpkg --print-architecture)" != "arm64" ]]; then
    echo "MuPiBox Soloist integration currently supports arm64 only." >&2
    exit 1
fi

export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y --no-install-recommends ca-certificates curl pipewire pipewire-alsa wireplumber libspa-0.2-bluetooth

install -d -m 0755 "$BIN_DIR" /etc/systemd/system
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
systemctl enable mupibox-pipewire.service mupibox-wireplumber.service mupibox-audio-bus.service
# The running backend owns service enablement; never arm the Spotify timer
# or download from Spotify as a side effect of provisioning an appliance.
echo "Soloist service and updater installed; Spotify activation provisions the binary."
