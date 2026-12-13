#!/usr/bin/env bash
# MuPiBox boot-performance acceptance snapshot for the current boot.
set -euo pipefail

target_seconds="${MUPIBOX_UI_READY_TARGET_SECONDS:-6.0}"

first_monotonic() {
    local unit="$1" pattern="$2" line
    line="$(journalctl -b -u "$unit" -o short-monotonic --no-pager 2>/dev/null | grep -E "$pattern" | head -n 1 || true)"
    [[ -n "$line" ]] || return 0
    printf '%s\n' "$line" | sed -E 's/^\[[[:space:]]*([0-9.]+)\].*/\1/'
}

ui_start="$(first_monotonic mupibox-ui.service 'Started mupibox-ui\.service' || true)"
ui_ready="$(first_monotonic mupibox-ng.service 'MUPIBOX_UI_READY' || true)"
splash_start="$(first_monotonic mupibox-splash.service 'Starting mupibox-splash\.service' || true)"
if [[ -z "$splash_start" ]]; then
    splash_us="$(systemctl show mupibox-splash.service -p ExecMainStartTimestampMonotonic --value 2>/dev/null || true)"
    if [[ "$splash_us" =~ ^[0-9]+$ ]] && [[ "$splash_us" -gt 0 ]]; then
        splash_start="$(awk -v us="$splash_us" 'BEGIN { printf "%.6f", us/1000000 }')"
    fi
fi
backend_ready="$(first_monotonic mupibox-ng.service 'MuPiBox .*http://' || true)"
tts_ready="$(first_monotonic mupibox-ng.service 'tts-manager-deferred-ready' || true)"
smbd_start="$(first_monotonic smbd.service 'Started smbd\.service|Started Samba SMB' || true)"
nmbd_start="$(first_monotonic nmbd.service 'Started nmbd\.service|Started Samba NMB' || true)"

echo 'MuPiBox boot acceptance'
echo '======================='
systemd-analyze time
printf '\n%-24s %s\n' 'Splash start:' "${splash_start:-not seen}"
printf '%-24s %s\n' 'UI service start:' "${ui_start:-not seen}"
printf '%-24s %s\n' 'UI ready:' "${ui_ready:-not seen}"
printf '%-24s %s\n' 'Backend ready:' "${backend_ready:-not seen}"
printf '%-24s %s\n' 'TTS deferred ready:' "${tts_ready:-not seen}"
printf '%-24s %s\n' 'Samba SMB ready:' "${smbd_start:-disabled/not seen}"
printf '%-24s %s\n' 'Samba NMB ready:' "${nmbd_start:-disabled/not seen}"
printf '%-24s %s s\n' 'UI-ready target:' "$target_seconds"

if [[ -n "$ui_ready" ]]; then
    if awk -v actual="$ui_ready" -v target="$target_seconds" 'BEGIN { exit !(actual < target) }'; then
        echo "UI_READY: PASS (< ${target_seconds}s)"
    else
        echo "UI_READY: FAIL (${ui_ready}s >= ${target_seconds}s)"
    fi
else
    echo 'UI_READY: NOT MEASURABLE (MUPIBOX_UI_READY marker missing)'
fi

if [[ -n "$ui_ready" && -n "$smbd_start" ]]; then
    if awk -v ui="$ui_ready" -v samba="$smbd_start" 'BEGIN { exit !(samba >= ui) }'; then
        echo 'SAMBA_ORDER: PASS (SMB starts after UI ready)'
    else
        echo 'SAMBA_ORDER: FAIL (SMB started before UI ready)'
    fi
fi

echo
echo 'Slowest systemd units:'
systemd-analyze blame --no-pager | head -n 20
