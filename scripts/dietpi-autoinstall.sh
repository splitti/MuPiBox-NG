#!/bin/bash
set -euo pipefail

LOG=/var/lib/mupibox-ng/install.log
install -d -m 0755 /var/lib/mupibox-ng
export MUPIBOX_INSTALL_LOG_ACTIVE=1
exec > >(tee -a "$LOG") 2>&1

HARDWARE_PROFILE="${MUPIBOX_HARDWARE_PROFILE:-generic}"
for config in /boot/dietpi.txt /boot/firmware/dietpi.txt; do
    [[ -f "$config" ]] || continue
    if grep -Eq '^AUTO_SETUP_CUSTOM_SCRIPT_EXEC=.*[?&]hardware=waveshare-4\.3-dsi([&#]|$)' "$config"; then
        HARDWARE_PROFILE="waveshare-4.3-dsi"
        break
    fi
    if grep -Eq '^AUTO_SETUP_CUSTOM_SCRIPT_EXEC=.*[?&]hardware=waveshare-5-dsi([&#]|$)' "$config"; then
        HARDWARE_PROFILE="waveshare-5-dsi"
        break
    fi
done
case "$HARDWARE_PROFILE" in
    generic|waveshare-5-dsi|waveshare-4.3-dsi) ;;
    *) echo "Invalid MuPiBox hardware profile: $HARDWARE_PROFILE" >&2; exit 2 ;;
esac

ensure_release_clock() {
    local release_url="https://releases.mupibox.de/"

    # Fresh Raspberry Pis have no RTC. Keep NTP running continuously, but do
    # not depend on a successful first NTP packet: retry HTTPS while the
    # network settles and use the release host's plain HTTP Date header only
    # as a last-resort clock seed. Code is still downloaded exclusively over
    # certificate-validated HTTPS afterwards.
    timedatectl set-ntp true >/dev/null 2>&1 || true
    systemctl restart systemd-timesyncd.service >/dev/null 2>&1 || true

    local _
    for _ in $(seq 1 20); do
        curl -fsSI --max-time 5 "$release_url" >/dev/null 2>&1 && return 0
        sleep 1
    done

    local server_date=""
    server_date="$(curl -fsSI --max-time 6 http://releases.mupibox.de/ 2>/dev/null | sed -n 's/^[Dd]ate:[[:space:]]*//p' | tr -d '\r' | head -n1 || true)"
    if [[ -n "$server_date" ]]; then
        date -u -s "$server_date" >/dev/null 2>&1 || true
    fi

    if ! curl -fsSI --max-time 6 "$release_url" >/dev/null 2>&1; then
        echo "MuPiBox: secure release connection is unavailable after automatic clock recovery." >&2
        echo "Current system time: $(date -Is 2>/dev/null || date)" >&2
        exit 3
    fi
}

echo "MuPiBox NG: DietPi first-run completed. Preparing secure installer ($HARDWARE_PROFILE)."
ensure_release_clock
bootstrap="$(mktemp -d)"
chmod 0700 "$bootstrap"
trap 'rm -rf -- "$bootstrap"' EXIT
curl --proto '=https' --proto-redir '=https' -fsSL --retry 5 --retry-delay 3 https://releases.mupibox.de/installer/install.sh -o "$bootstrap/install.sh"
chmod 0700 "$bootstrap/install.sh"
"$bootstrap/install.sh" auto "$HARDWARE_PROFILE"
