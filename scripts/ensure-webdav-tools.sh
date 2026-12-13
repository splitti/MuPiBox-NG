#!/usr/bin/env bash
# Idempotent WebDAV prerequisites for existing and freshly updated MuPiBoxes.
# Called by post-update dependency sync and on demand from the system agent.
set -euo pipefail

have_webdav_tools() {
    local package
    for package in rclone fuse3; do
        [[ "$(dpkg-query -W -f='${Status}' "$package" 2>/dev/null || true)" == "install ok installed" ]] || return 1
    done
    command -v rclone >/dev/null 2>&1 &&
        command -v fusermount3 >/dev/null 2>&1
}

if have_webdav_tools; then
    echo "MuPiBox: WebDAV dependencies already installed."
    exit 0
fi

if [[ ${EUID:-$(id -u)} -ne 0 ]]; then
    echo "ERROR: installing WebDAV dependencies requires root." >&2
    exit 1
fi

export DEBIAN_FRONTEND=noninteractive
apt_options=(-o DPkg::Lock::Timeout=120 -o Acquire::Retries=3 -o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30)
for attempt in 1 2 3; do
    echo "MuPiBox: installing rclone and fuse3 (attempt $attempt/3)"
    if apt-get "${apt_options[@]}" update &&
       apt-get "${apt_options[@]}" install -y --no-install-recommends rclone fuse3 &&
       have_webdav_tools; then
        echo "MuPiBox: WebDAV dependencies are ready."
        exit 0
    fi
    if (( attempt < 3 )); then
        echo "WARNING: WebDAV dependency installation failed, retrying." >&2
        sleep "$((attempt * 5))"
    fi
done

echo "ERROR: rclone/fuse3 installation failed. Check network, apt locks and package sources." >&2
exit 1
