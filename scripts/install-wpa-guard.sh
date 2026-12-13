#!/usr/bin/env bash
# Install an update-resistant wrapper without touching active WLAN links.
set -euo pipefail
[[ $EUID -eq 0 ]] || { echo "Run as root" >&2; exit 1; }
source_file="$(dirname "$0")/wpa_action_guard.sh"
reg=$(dpkg-query -L wpasupplicant 2>/dev/null | grep -m1 -E '^/(usr/)?sbin/wpa_action$' || true)
[[ -n "$reg" ]] || exit 0
diverted="$reg.distrib"
owner=$(dpkg-divert --listpackage "$reg")
if [[ -n "$owner" ]]; then
    [[ "$owner" == LOCAL && "$(dpkg-divert --truename "$reg")" == "$diverted" && -x "$diverted" ]] || {
        echo "Unexpected wpa_action diversion; leaving it untouched" >&2; exit 1;
    }
    # Do not silently overwrite an administrator's custom wrapper.
    if [[ -e "$reg" ]] && ! grep -Fq 'MuPiBox-NG wpa_action guard' "$reg"; then
        echo "Existing custom wpa_action wrapper; leaving it untouched" >&2; exit 1
    fi
fi
case "${1:-install}" in
    install)
        [[ -f "$source_file" ]] || exit 1
        if [[ -n "$owner" ]] && cmp -s "$source_file" "$reg"; then exit 0; fi
        if [[ -z "$owner" ]]; then [[ -x "$reg" && ! -e "$diverted" ]] || exit 1; fi
        new=$(mktemp "$reg.mupibox-ng.XXXXXX")
        fresh=0
        cleanup() {
            local rc=$?
            rm -f "$new"
            if [[ "$fresh" == 1 && ! -e "$reg" ]]; then
                dpkg-divert --local --rename --remove --divert "$diverted" "$reg" || true
            fi
            return "$rc"
        }
        trap cleanup EXIT
        install -m 0755 -o root -g root "$source_file" "$new"
        if [[ -z "$owner" ]]; then
            dpkg-divert --local --rename --add --divert "$diverted" "$reg"
            fresh=1
        fi
        [[ -x "$diverted" ]]
        mv -fT "$new" "$reg"
        echo "MuPiBox-NG WLAN guard installed at $reg"
        ;;
    remove)
        [[ -n "$owner" ]] || exit 0
        # Restore the original atomically before unregistering the diversion.
        new=$(mktemp "$reg.mupibox-ng.XXXXXX")
        trap 'rm -f "$new"' EXIT
        cp -p "$diverted" "$new"
        mv -fT "$new" "$reg"
        dpkg-divert --local --no-rename --remove --divert "$diverted" "$reg"
        rm -f "$diverted"
        ;;
    *) exit 2 ;;
esac
