#!/usr/bin/env bash
# Explicit Admin repair. Fix only MuPiBox's access to V4L2; never chmod /dev.
set -euo pipefail
if (( EUID != 0 )); then echo "ERROR: root required." >&2; exit 1; fi
getent passwd mupibox >/dev/null || { echo "ERROR: mupibox service account missing." >&2; exit 1; }
getent group video >/dev/null || { echo "ERROR: video group missing." >&2; exit 1; }
if ! id -nG mupibox | tr ' ' '\n' | grep -qx video; then
    usermod -aG video mupibox
    echo "MuPiBox: added service user mupibox to video group."
fi
# Group changes take effect only after the backend is restarted.
systemctl try-restart --no-block mupibox-ng.service || true
echo "MuPiBox: webcam access permissions refreshed. Recheck status in Admin."
