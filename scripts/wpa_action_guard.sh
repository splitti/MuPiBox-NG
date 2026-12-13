#!/bin/sh
# MuPiBox-NG wpa_action guard (ported from MuPiBox Classic PR #172).
# wpa_cli serializes actions; DHCP can make a DISCONNECTED event stale.
# Do not tear down the new association when the old event finally arrives.
# No background polling; state is per interface and lives only in /run.
IFACE="$1"
ACTION="$2"
REAL="$(dirname "$0")/wpa_action.distrib"
[ -x "${REAL}" ] || REAL=/usr/sbin/wpa_action.distrib
[ -x "${REAL}" ] || REAL=/sbin/wpa_action.distrib
case "${IFACE}" in ''|*[!a-zA-Z0-9_.:-]*|.|..) exec "${REAL}" "$@" ;; esac
CTRL="${WPA_CTRL_DIR:-/run/wpa_supplicant}"
LAST="/run/mupibox-ng-wpa.${IFACE}.net"
SKIPPED="/run/mupibox-ng-wpa.${IFACE}.skipped"
umask 077
log() { logger -t wpa_action "MuPiBox-NG: $*"; }
connected_net() {
    s=$(timeout 1s wpa_cli -p "${CTRL}" -i "${IFACE}" status 2>/dev/null) || return 1
    printf '%s\n' "${s}" | grep -qx 'wpa_state=COMPLETED' || return 0
    id=$(printf '%s\n' "${s}" | sed -n 's/^id=//p')
    case "${id}" in ''|*[!0-9]*) return 0 ;; esac
    printf '%s %s\n' "${id}" "$(printf '%s\n' "${s}" | sed -n 's/^ssid=//p')"
}
# the network is the one this event is for (wpa_cli passes its number; without it: yes)
is_event_net() { [ -z "${WPA_ID}" ] || [ "${WPA_ID}" = "${1%% *}" ]; }

case "${ACTION}" in
	DISCONNECTED)
		last=$(cat "${LAST}" 2>/dev/null)
		i=0
		while [ ${i} -le 6 ]; do
			net=$(connected_net) || break
			if [ -n "${net}" ]; then
				if [ -n "${last}" ] && [ "${net}" = "${last}" ]; then
					log "${IFACE} DISCONNECTED let go - connected to the same network again, the address stays"
					: > "${SKIPPED}"
					exit 0
				fi
				# The box moved to another saved network meanwhile (a new one tried, wpa_supplicant's choice): this event is
				# the late one of the network left. Its ifdown took the link down - the new connection with it - and the
				# box came back in the other network, whose late event did the same: a circle between the two, every ~10 s
				# (seen with two networks in reach). Let go: the CONNECTED of the new network follows and sets up its
				# address (Debian's ifup --force for wpa-roam, a new DHCP lease without taking the link down).
				if { [ -n "${last}" ] && [ "${last}" != "${net}" ]; } ||
				   { [ -n "${WPA_ID}" ] && [ "${WPA_ID}" != "${net%% *}" ]; }; then
					log "${IFACE} stale DISCONNECTED let go - connected to another network meanwhile"
					rm -f "${SKIPPED}" "${LAST}"
					exit 0
				fi
				break
			fi
			# (nothing to compare: the event goes to Debian's script without waiting, as before)
			[ -n "${last}" ] || [ -n "${WPA_ID}" ] || break
			[ ${i} -lt 6 ] || break
			sleep 1
			i=$((i + 1))
		done
		rm -f "${SKIPPED}"
		;;
	CONNECTED)
		if [ -f "${SKIPPED}" ]; then
			rm -f "${SKIPPED}"
			net=$(connected_net)
			if [ -n "${net}" ] && [ "${net}" = "$(cat "${LAST}" 2>/dev/null)" ] && is_event_net "${net}" &&
				ip -4 addr show dev "${IFACE}" scope global 2>/dev/null | grep -q 'inet '; then
				log "${IFACE} CONNECTED to the same network again - address kept"
				exit 0
			fi
		fi
		;;
esac

# (the network this CONNECTED is for, asked before Debian's script runs - its ifup with DHCP takes seconds)
[ "${ACTION}" = CONNECTED ] && before=$(connected_net)
"${REAL}" "$@"
rc=$?
case "${ACTION}" in
	# The network that is up now: a late DISCONNECTED from it can be let go. Only when the box is still in the network
	# the address was set up for - moved on to another one meanwhile, nothing is noted and that one's events run as
	# always (else the address of the first one would have been kept in the other).
	CONNECTED)
		after=$(connected_net)
		# Not connected yet before it (an ifdown of ours had just taken the link down, ifup brought it back): the address
		# is from the network that is up now as well. Noting nothing here kept the circle going: the late DISCONNECTED
		# came with nothing to compare, its ifdown took the working connection down, again and again.
		if [ ${rc} -eq 0 ] && [ -n "${after}" ] && { [ -z "${before}" ] || [ "${after}" = "${before}" ]; } && is_event_net "${after}" &&
			ip -4 addr show dev "${IFACE}" scope global 2>/dev/null | grep -q 'inet '; then
			echo "${after}" > "${LAST}"
		else
			rm -f "${LAST}" "${SKIPPED}"
		fi
		;;
	DISCONNECTED | stop | down) rm -f "${LAST}" "${SKIPPED}" ;;
esac
exit ${rc}
