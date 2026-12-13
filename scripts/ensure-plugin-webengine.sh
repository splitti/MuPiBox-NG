#!/usr/bin/env bash
# Explicitly requested through Admin: optional Qt WebEngine for community apps.
# Never install this ~265 MB dependency as part of the base player update.
set -euo pipefail

installed() {
    [[ "$(dpkg-query -W -f='${Status}' qml6-module-qtwebengine 2>/dev/null || true)" == "install ok installed" ]]
}

if installed; then
    echo "MuPiBox: Qt6 WebEngine already installed."
    exit 0
fi
if (( EUID != 0 )); then
    echo "ERROR: installing Qt6 WebEngine requires root." >&2
    exit 1
fi

export DEBIAN_FRONTEND=noninteractive
apt_options=(-o DPkg::Lock::Timeout=120 -o Acquire::Retries=3 -o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30)
for attempt in 1 2 3; do
    echo "MuPiBox: installing optional Qt6 WebEngine (attempt $attempt/3)"
    if apt-get "${apt_options[@]}" update &&
       apt-get "${apt_options[@]}" install -y --no-install-recommends qml6-module-qtwebengine &&
       installed; then
        echo "MuPiBox: Qt6 WebEngine ready; restarting touch UI to load new QML module."
        systemctl try-restart --no-block mupibox-ui.service || true
        exit 0
    fi
    if (( attempt < 3 )); then sleep "$((attempt * 5))"; fi
done
echo "ERROR: WebEngine installation failed. Check APT sources, locks and storage." >&2
echo "If APT reports lzma_read errors, rebuild its package lists (apt clean; rm -rf /var/lib/apt/lists/*; apt update)." >&2
exit 1
