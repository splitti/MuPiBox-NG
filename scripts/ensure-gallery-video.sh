#!/usr/bin/env bash
# Explicitly requested through Admin ("videos in the photo gallery"): the Qt
# video module for the display. Never part of the base player update.
set -euo pipefail

installed() {
    [[ "$(dpkg-query -W -f='${Status}' qml6-module-qtmultimedia 2>/dev/null || true)" == "install ok installed" ]]
}

if installed; then
    echo "MuPiBox: Qt6 multimedia already installed."
    exit 0
fi
if (( EUID != 0 )); then
    echo "ERROR: installing Qt6 multimedia requires root." >&2
    exit 1
fi

export DEBIAN_FRONTEND=noninteractive
apt_options=(-o DPkg::Lock::Timeout=120 -o Acquire::Retries=3 -o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30)
for attempt in 1 2 3; do
    echo "MuPiBox: installing Qt6 multimedia (attempt $attempt/3)"
    if apt-get "${apt_options[@]}" update &&
       apt-get "${apt_options[@]}" install -y --no-install-recommends qml6-module-qtmultimedia &&
       installed; then
        echo "MuPiBox: Qt6 multimedia ready; restarting touch UI to load it."
        systemctl try-restart --no-block mupibox-ui.service || true
        exit 0
    fi
    if (( attempt < 3 )); then sleep "$((attempt * 5))"; fi
done
echo "ERROR: installing Qt6 multimedia failed. Check APT sources, locks and storage." >&2
exit 1
