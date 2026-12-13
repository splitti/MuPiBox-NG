#!/usr/bin/env bash
# Switch the distro EEPROM check from multi-user.target to one delayed timer.
# Call only after installing mupibox-eeprom-check.timer and daemon-reload.
# Preserves the Raspberry Pi firmware update check; does not flash or change
# any EEPROM contents on its own.
set -euo pipefail

if ! command -v systemctl >/dev/null 2>&1; then
    exit 0
fi
if ! systemctl cat rpi-eeprom-update.service >/dev/null 2>&1; then
    # Non-Raspberry-Pi installation or no EEPROM updater package.
    exit 0
fi
if [[ "$(systemctl is-enabled rpi-eeprom-update.service 2>/dev/null || true)" == "masked" ]]; then
    # Respect deliberate administrator masking; do not schedule a broken job.
    echo "MuPiBox: rpi-eeprom-update.service is masked, leaving it unchanged."
    exit 0
fi
if ! systemctl cat mupibox-eeprom-check.timer >/dev/null 2>&1; then
    echo "MuPiBox: deferred EEPROM timer is not installed." >&2
    exit 1
fi

# Leaving the original service enabled would still start it during the normal
# boot, defeating the timer. Only disable auto-start, never mask the service.
systemctl disable rpi-eeprom-update.service >/dev/null
systemctl enable --now mupibox-eeprom-check.timer >/dev/null
echo "MuPiBox: EEPROM firmware check scheduled by mupibox-eeprom-check.timer (2 min after timer activation)."
