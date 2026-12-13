#!/usr/bin/env bash
# Sourced by scripts/install-dietpi.sh (and mirrored in install-from-release.sh).
#
# MuPiBox-NG does NOT run its own Wi-Fi stack. On DietPi, DietPi owns network
# configuration (ifupdown + wpa_supplicant, written by `dietpi-network apply`);
# MuPiBox only asks DietPi to enable/disable an adapter and scans/connects via
# wpa_cli against DietPi's own supplicant. That interface (`dietpi-network apply
# <ifname> --enable|--disable ...`) exists since DietPi 10.7, which is therefore
# an explicit minimum requirement, not something to silently break on older
# releases. This script never creates a wpa_supplicant unit and never masks or
# disables DietPi services.

MUPIBOX_MIN_DIETPI_CORE=10
MUPIBOX_MIN_DIETPI_SUB=7

# Fails (return 1) on a DietPi older than the minimum or without the tool.
# On a non-DietPi Debian it only warns: everything except Wi-Fi management from
# the Admin UI still works.
mupibox_require_dietpi_network() {
    if [[ ! -f /boot/dietpi/.version ]]; then
        echo "Note: this is not a DietPi system. Wi-Fi/network management from the MuPiBox Admin UI requires DietPi ${MUPIBOX_MIN_DIETPI_CORE}.${MUPIBOX_MIN_DIETPI_SUB} or newer and will be unavailable." >&2
        return 0
    fi
    local core sub
    core="$(sed -n 's/^G_DIETPI_VERSION_CORE=//p' /boot/dietpi/.version | head -n1)"
    sub="$(sed -n 's/^G_DIETPI_VERSION_SUB=//p' /boot/dietpi/.version | head -n1)"
    if [[ ! "$core" =~ ^[0-9]+$ || ! "$sub" =~ ^[0-9]+$ ]]; then
        echo "Could not read the DietPi version from /boot/dietpi/.version." >&2
        return 1
    fi
    if (( 10#$core < MUPIBOX_MIN_DIETPI_CORE || (10#$core == MUPIBOX_MIN_DIETPI_CORE && 10#$sub < MUPIBOX_MIN_DIETPI_SUB) )); then
        echo "MuPiBox-NG requires DietPi ${MUPIBOX_MIN_DIETPI_CORE}.${MUPIBOX_MIN_DIETPI_SUB} or newer (found ${core}.${sub}). Please update DietPi first ('dietpi-update')." >&2
        return 1
    fi
    if [[ ! -x /boot/dietpi/dietpi-network ]] || ! /boot/dietpi/dietpi-network --help 2>&1 | grep -q 'apply <ifname>'; then
        echo "DietPi ${core}.${sub} does not provide 'dietpi-network apply', which MuPiBox-NG needs for Wi-Fi management." >&2
        return 1
    fi
    return 0
}

# Sets the Wi-Fi regulatory country through DietPi's own tool (it updates
# wpa_supplicant.conf, applies `iw reg set` and records it in dietpi.txt).
# $1 = explicit country code, or empty:
#  - explicit code: always applied.
#  - empty: MuPiBox targets Germany-first setups, so DietPi's stock default (GB)
#    or an unset value (00) becomes DE; any other deliberate choice is kept.
mupibox_configure_wifi_country() {
    local requested="${1:-}" tool=/boot/dietpi/func/dietpi-set_hardware current
    [[ -x "$tool" ]] || return 0
    current="$(sed -n 's/^[[:blank:]]*AUTO_SETUP_NET_WIFI_COUNTRY_CODE=//p' /boot/dietpi.txt 2>/dev/null | head -n1)"
    current="${current^^}"
    if [[ -z "$requested" ]]; then
        case "$current" in
            ''|GB|00) requested=DE ;;
            *) return 0 ;;
        esac
    fi
    requested="${requested^^}"
    if [[ ! "$requested" =~ ^[A-Z]{2}$ ]]; then
        echo "Invalid Wi-Fi country code '$requested' (expected two letters, e.g. DE)." >&2
        return 1
    fi
    echo "Setting the Wi-Fi regulatory country to $requested (DietPi: dietpi-set_hardware wificountrycode)."
    "$tool" wificountrycode "$requested"
}

# Older MuPiBox versions kept private per-interface copies of wpa_supplicant.conf
# (including the Wi-Fi password) here and ran their own supplicant from them.
# Nothing uses them anymore and they would carry a stale country code.
mupibox_remove_legacy_wifi_state() {
    rm -f /var/lib/mupibox-ng/network/wpa_supplicant-*.conf 2>/dev/null || true
    rmdir /var/lib/mupibox-ng/network 2>/dev/null || true
}
