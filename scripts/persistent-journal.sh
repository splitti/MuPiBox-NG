#!/usr/bin/env bash
# Persistent systemd journal, switched from the Admin page (Maintenance ->
# Logs) through mupibox-journal@enable|disable.service. DietPi keeps /var/log
# in RAM and empties every file below it hourly (dietpi-logclear walks
# "find /var/log -type f", which does not follow symlinks). The journal
# therefore lives in /var/lib and /var/log/journal is a symlink to it,
# recreated on every boot before journald flushes into it. Size is capped;
# off by default (SD card writes).
set -euo pipefail

STORE=/var/lib/mupibox-journal
LINK=/var/log/journal
JOURNALD_CONF=/etc/systemd/journald.conf.d/80-mupibox-persistent.conf
FLUSH_DROPIN=/etc/systemd/system/systemd-journal-flush.service.d/80-mupibox-persistent.conf

[[ ${EUID:-$(id -u)} -eq 0 ]] || { echo "Run as root." >&2; exit 1; }

# Puts the symlink in place; journald must not be writing to $LINK.
link_store() {
    if [[ -L "$LINK" ]]; then
        return 0
    fi
    # Bind mount of the earlier test-Pi script (enable-persistent-journal.sh).
    if mountpoint -q "$LINK"; then
        umount "$LINK"
    fi
    rm -rf "$LINK"
    ln -s "$STORE" "$LINK"
}

case "${1:-}" in
    boot)
        # ExecStartPre of systemd-journal-flush.service.
        [[ -f "$JOURNALD_CONF" ]] || exit 0
        install -d -m 2755 -o root -g systemd-journal "$STORE"
        link_store
        ;;
    enable)
        install -d -m 2755 -o root -g systemd-journal "$STORE"
        install -d -m 0755 "$(dirname "$JOURNALD_CONF")" "$(dirname "$FLUSH_DROPIN")"
        cat > "$JOURNALD_CONF" <<'CONF'
# Managed by MuPiBox-NG (Admin: Maintenance -> Logs): keep the journal across reboots.
[Journal]
Storage=persistent
SystemMaxUse=40M
SystemKeepFree=512M
CONF
        cat > "$FLUSH_DROPIN" <<'CONF'
# Managed by MuPiBox-NG: link /var/log/journal (RAM) to /var/lib before the flush.
[Unit]
After=dietpi-ramlog.service
[Service]
ExecStartPre=-/opt/mupibox-release/current/scripts/persistent-journal.sh boot
CONF
        systemctl daemon-reload
        # Hand journald back to /run while the directory is replaced.
        journalctl --relinquish-var 2>/dev/null || true
        link_store
        systemctl restart systemd-journald
        journalctl --flush
        echo "MuPiBox: persistent journal enabled"
        journalctl --disk-usage || true
        ;;
    disable)
        rm -f "$JOURNALD_CONF" "$FLUSH_DROPIN"
        systemctl daemon-reload
        journalctl --relinquish-var 2>/dev/null || true
        if [[ -L "$LINK" ]]; then
            rm -f "$LINK"
        elif mountpoint -q "$LINK"; then
            umount "$LINK"
        fi
        # Storage=auto would keep writing to an existing /var/log/journal.
        rm -rf "$LINK"
        systemctl restart systemd-journald
        rm -rf "${STORE:?}"
        echo "MuPiBox: persistent journal disabled, stored logs removed"
        ;;
    *)
        echo "Usage: $0 enable|disable|boot" >&2
        exit 2
        ;;
esac
