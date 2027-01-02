#!/usr/bin/env bash
# MuPiBox central PipeWire audio bus.
#
# Every local playback engine targets the virtual sink "mupibox_audio_bus".
# This process forwards that sink to the physical/network PipeWire sink
# selected from BoxSettings, or to the two Bluetooth headphones of a selected
# pair. The analyzer taps the bus monitor, so its input is independent of
# provider and independent of the selected output.
set -euo pipefail

export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/mupibox-pipewire}"
export PIPEWIRE_RUNTIME_DIR="${PIPEWIRE_RUNTIME_DIR:-/run/mupibox-pipewire}"

DB="${MUPIBOX_DB:-/var/lib/mupibox-ng/mupibox.db}"
BUS_NODE="mupibox_audio_bus"
BUS_NAME="MuPiBox Audio Bus"

for _ in $(seq 1 80); do
    if pw-cli info 0 >/dev/null 2>&1 && wpctl status >/dev/null 2>&1; then
        break
    fi
    sleep 0.1
done
pw-cli info 0 >/dev/null 2>&1 || { echo "PipeWire is not ready" >&2; exit 75; }

select_target() (
    local dump="${2:-}" current_default local_only="${1:-0}"
    if [[ -z "$dump" ]]; then
        dump="$(mktemp)"
        trap 'rm -f "$dump"' EXIT
        pw-dump >"$dump"
    fi

    # Before the virtual bus exists, @DEFAULT_AUDIO_SINK@ is a useful hardware
    # fallback. Once the bus is the default, ignore it and let the JSON selector
    # choose another real sink.
    current_default="$(wpctl inspect @DEFAULT_AUDIO_SINK@ 2>/dev/null | sed -n 's/^[[:space:]]*\* node.name = "\(.*\)"/\1/p' | head -n1 || true)"

    python3 "$(dirname "$(readlink -f "$0")")/select-audio-target.py" "$DB" "$dump" "$current_default" "$BUS_NODE" "$local_only"

)

target=""
fallback_local=0
# Allow WirePlumber a short grace period to publish a newly connected A2DP
# sink. If the selected Bluetooth speaker is still missing, route the bus to
# local ALSA instead of taking down playback for every provider. The backend's
# Bluetooth monitor preserves the preferred address until it reconnects
# or a different paired device is adopted.
bluetooth_grace_attempts=15
for attempt in $(seq 1 150); do
    select_rc=0
    target="$(select_target)" || select_rc=$?
    [[ -n "$target" ]] && break
    if (( select_rc == 5 )); then
        # Keep the virtual sink present, but do not connect to speakers.
        target="$(select_target 2)" || target=""
        [[ -n "$target" ]] && break
    fi
    if (( select_rc == 3 && attempt >= bluetooth_grace_attempts )); then
        echo "Selected Bluetooth output is not connected; falling back to local ALSA" >&2
        target="$(select_target 1)" || target=""
        if [[ -n "$target" ]]; then
            fallback_local=1
            break
        fi
        echo "No local ALSA output sink is available for Bluetooth fallback" >&2
        exit 75
    fi
    sleep 0.2
done
if [[ -z "$target" ]]; then
    echo "No PipeWire output sink is available; no silent HDMI substitution attempted" >&2
    echo "ALSA cards detected:" >&2
    cat /proc/asound/cards >&2 2>/dev/null || true
    echo "PipeWire devices and physical sinks:" >&2
    pw-dump 2>/dev/null | python3 -c 'import json,sys
try: nodes=json.load(sys.stdin)
except Exception: nodes=[]
for n in nodes:
    typ=n.get("type","").split(":")[-1]
    if typ not in ("Node","Device"):continue
    p=(n.get("info") or {}).get("props") or {}
    if typ=="Device" or p.get("media.class")=="Audio/Sink":
        print(typ, p.get("device.name") or p.get("node.name"), p.get("device.description") or p.get("node.description"), p.get("alsa.card_name",""))
' >&2 || true
    echo "Audio hint: ALSA test tone can work even when WirePlumber provides no sink; inspect kernel card registration, WirePlumber logs and selected audio card." >&2
    exit 75
fi

echo "MuPiBox audio bus -> $target"

# Keep the selected hardware/network sink at unity gain. MuPiBox owns volume
# on the playback stream itself; leaving a freshly connected Bluetooth sink at
# its common ~40% hardware gain would make the whole box unexpectedly quiet.
target_id="$(pw-dump | python3 -c 'import json,sys; name=sys.argv[1]; x=json.load(sys.stdin); print(next((o["id"] for o in x if (o.get("info") or {}).get("props",{}).get("node.name")==name),""))' "$target" 2>/dev/null || true)"
if [[ -n "$target_id" ]]; then
    wpctl set-volume "$target_id" 1.0 >/dev/null 2>&1 || true
    wpctl set-mute "$target_id" 0 >/dev/null 2>&1 || true
fi

# Keep a pw-cli client connected to the existing PipeWire core: modules loaded
# by a short-lived pw-cli disappear with that client.
eq_config="$(mktemp --suffix=.json)"
eq_log="$(mktemp)"
eq_script="${MUPIBOX_EQ_GENERATOR:-$(dirname "$(readlink -f "$0")")/build-output-eq.py}"
bus_pid=""
eq_pid=""
# Runtime fallback uses the local EQ profile, while the selected/preferred
# Bluetooth target remains in settings for automatic reconnection.
eq_target_override=""
if [[ "$fallback_local" == "1" ]]; then
    eq_target_override="local"
fi
if [[ -f "$eq_script" ]] && MUPIBOX_EQ_TARGET_OVERRIDE="$eq_target_override" python3 "$eq_script" "$DB" "$target" "$eq_config"; then
    eq_args="$(python3 -c 'import json,sys; print(json.dumps(json.load(open(sys.argv[1]))["context.modules"][0]["args"]))' "$eq_config")"
    coproc EQ_CLI { pw-cli >"$eq_log" 2>&1; }
    eq_pid="$EQ_CLI_PID"
    printf 'load-module libpipewire-module-filter-chain %s\n' "$eq_args" >&"${EQ_CLI[1]}"
    eq_nodes_present() {
        pw-dump | python3 -c 'import json,sys
x=json.load(sys.stdin)
names={o.get("info",{}).get("props",{}).get("node.name") for o in x if o.get("type","").endswith(":Node")}
sys.exit(0 if {"mupibox_audio_bus","mupibox_audio_bus_output"} <= names else 1)'
    }
    for _ in $(seq 1 35); do
        if eq_nodes_present; then
            break
        fi
        if ! kill -0 "$eq_pid" 2>/dev/null; then break; fi
        sleep 0.1
    done
    if ! eq_nodes_present; then
        echo "MuPiBox EQ failed to expose its output node; using unfiltered output" >&2
        kill -TERM "$eq_pid" >/dev/null 2>&1 || true
        wait "$eq_pid" 2>/dev/null || true
        eq_pid=""
    else
        echo "MuPiBox 8-band equalizer ready"
    fi
fi
rm -f "$eq_config" "$eq_log"
if [[ -z "$eq_pid" ]]; then
    pw-loopback \
        -n "$BUS_NAME" \
        -C 0 \
        -P "$target" \
        -i "{ node.name=$BUS_NODE node.description=\"$BUS_NAME\" media.class=Audio/Sink audio.position=[ FL FR ] }" \
        -o "{ node.name=mupibox_audio_bus_output node.description=\"MuPiBox Audio Bus Output\" target.object=\"$target\" node.dont-fallback=true node.linger=true }" &
    bus_pid=$!
fi

# The keepalive runs separately from the virtual bus and can be stopped
# immediately if the selected output or power source changes.
knisterschutz_pid=""
start_knisterschutz() {
    local selected="$1"
    [[ "$selected" == alsa_output.* ]] || return 0
    python3 "$(dirname "$(readlink -f "$0")")/audio-knisterschutz.py" "$DB" "$selected" &
    knisterschutz_pid=$!
}
stop_knisterschutz() {
    if [[ -n "$knisterschutz_pid" ]]; then
        kill -TERM "$knisterschutz_pid" 2>/dev/null || true
        wait "$knisterschutz_pid" 2>/dev/null || true
        knisterschutz_pid=""
    fi
}
[[ -n "$target_id" ]] && start_knisterschutz "$target"

cleanup() {
    stop_knisterschutz
    [[ -z "${watch_pid:-}" ]] || kill -TERM "$watch_pid" 2>/dev/null || true
    if [[ -n "$bus_pid" ]]; then
        kill -TERM "$bus_pid" >/dev/null 2>&1 || true
        wait "$bus_pid" 2>/dev/null || true
    fi
    if [[ -n "$eq_pid" ]]; then
        kill -TERM "$eq_pid" >/dev/null 2>&1 || true
        wait "$eq_pid" 2>/dev/null || true
    fi
}
trap cleanup EXIT TERM INT

bus_id=""
for _ in $(seq 1 50); do
    bus_id="$(pw-dump | python3 -c 'import json,sys; x=json.load(sys.stdin); print(next((o["id"] for o in x if (o.get("info") or {}).get("props",{}).get("node.name")=="mupibox_audio_bus"),""))' 2>/dev/null || true)"
    [[ -n "$bus_id" ]] && break
    sleep 0.1
done
if [[ -z "$bus_id" ]]; then
    echo "MuPiBox virtual audio sink did not appear" >&2
    exit 75
fi

wpctl set-default "$bus_id"
wpctl set-volume "$bus_id" 1.0 >/dev/null 2>&1 || true
wpctl set-mute "$bus_id" 0 >/dev/null 2>&1 || true

# Retarget the EXISTING playback stream. Restarting this service destroys
# mupibox_audio_bus and can make Spotify/mpv pause or lose their queue.
# WirePlumber supports moving an active stream through the target.object
# metadata (subject = stream node id). This works for pw-loopback and the EQ
# filter's common playback node, without touching any provider.
current_target="$target"
current_sink_id="$target_id"
last_requested=""
# Link every selected sink and drop leftovers, see audio-bus-links.py.
# Returns 0 if nothing was to do, 1 after a change, 2 if no selected sink is
# linked yet.
align_links() {
    local snapshot="$1" steps="" action="" first="" second=""
    shift
    steps="$(python3 "$(dirname "$(readlink -f "$0")")/audio-bus-links.py" "$@" <"$snapshot")" || return 2
    [[ -n "$steps" ]] || return 0
    while read -r action first second <&3; do
        case "$action" in
            volume)
                wpctl set-volume "$first" 1.0 >/dev/null 2>&1 || true
                wpctl set-mute "$first" 0 >/dev/null 2>&1 || true ;;
            link) pw-link "$first" "$second" >/dev/null 2>&1 || true ;;
            unlink) pw-link -d "$first" >/dev/null 2>&1 || true ;;
        esac
    done 3<<< "$steps"
    [[ "$steps" == wait ]] || echo "MuPiBox audio bus links updated for $# output(s)"
    return 1
}

# Returns 1 while a check has to be repeated soon: the graph could not be read
# or a requested move is not linked yet. Everything else waits for a change.
retarget_bus() {
    local wanted="" rc=0 aligned=0 members=() node_id="" sink_id="" linked="" graph="" snapshot="" serial="" request="" metadata_type=""
    snapshot="$(mktemp)"
    if ! pw-dump >"$snapshot"; then
        rm -f "$snapshot"
        return 1
    fi
    wanted="$(MUPIBOX_ALL_TARGETS=1 select_target 0 "$snapshot")" || rc=$?
    if [[ "$wanted" == *$'\n'* ]]; then
        # Both headphones are there. While one of them plays, the other one
        # joins without a move, so the sound never stops for the first.
        mapfile -t members <<< "$wanted"
        wanted="${members[0]}"
        align_links "$snapshot" "${members[@]}" || aligned=$?
        if (( aligned != 2 )); then
            rm -f "$snapshot"
            return "$aligned"
        fi
    fi
    if (( rc == 3 )); then
        # The preferred Bluetooth headset disconnected; prefer the previous
        # local hardware over another Bluetooth sink or a virtual monitor.
        wanted="$(select_target 1 "$snapshot")" || wanted=""
    fi
    if (( rc == 5 )); then
        current_target="" # force explicit relink when the DAC reappears
        rm -f "$snapshot"
        return 0
    fi
    if [[ -z "$wanted" ]]; then
        rm -f "$snapshot"
        return 0
    fi
    # A cached sink name is not proof of a link. BlueZ may recreate a
    # node with the same name, or WirePlumber may accept metadata before
    # completing the move. Inspect one coherent graph and retry until linked.
    graph="$(python3 -c 'import json,sys
objects=json.load(sys.stdin)
def props(o): return (o.get("info") or {}).get("props") or {}
node=next((o["id"] for o in objects if props(o).get("node.name")=="mupibox_audio_bus_output"), None)
sink=next((o["id"] for o in objects if props(o).get("node.name")==sys.argv[1] and props(o).get("media.class")=="Audio/Sink"), None)
if node is None or sink is None: sys.exit(1)
sinks={o["id"] for o in objects if props(o).get("media.class")=="Audio/Sink"}
linked={(o.get("info") or {}).get("input-node-id") for o in objects if (o.get("info") or {}).get("output-node-id")==node}
serial=next((str(props(o).get("object.serial") or "-") for o in objects if o.get("id")==sink), "-")
print(node,sink,int(linked.intersection(sinks)=={sink}),serial)
' "$wanted" <"$snapshot" 2>/dev/null)" || graph=""
    if [[ -z "$graph" ]]; then
        rm -f "$snapshot"
        return 1
    fi
    read -r node_id sink_id linked serial <<< "$graph"
    if [[ "$wanted" == "$current_target" && "$sink_id" == "$current_sink_id" ]]; then
        if [[ "$linked" == 1 ]]; then
            rm -f "$snapshot"
            return 0
        fi
        # The bus has moved, but the links of a second headphone stay until
        # somebody removes them.
        align_links "$snapshot" "$wanted" || aligned=$?
        if (( aligned == 1 )); then
            rm -f "$snapshot"
            return 1
        fi
    fi
    rm -f "$snapshot"
    [[ -n "$node_id" && -n "$sink_id" ]] || return 1
    # A new A2DP sink may reuse the same name but has a new object.serial.
    # Request the exact live object. If a link is still missing, alternate
    # the two equivalent identifiers so metadata observers see a change.
    request="$wanted"
    metadata_type=Spa:String
    if [[ "$serial" =~ ^[0-9]+$ && "$last_requested" != "$serial" ]]; then
        request="$serial"
        metadata_type=Spa:Id
    fi
    if pw-metadata -n default "$node_id" target.object "$request" "$metadata_type" >/dev/null 2>&1; then
        last_requested="$request"
        if [[ "$wanted" != "$current_target" || "$sink_id" != "$current_sink_id" ]]; then
            wpctl set-volume "$sink_id" 1.0 >/dev/null 2>&1 || true
            wpctl set-mute "$sink_id" 0 >/dev/null 2>&1 || true
            stop_knisterschutz
            start_knisterschutz "$wanted"
        fi
        current_sink_id="$sink_id"
        if [[ "$current_target" != "$wanted" ]]; then
            echo "MuPiBox audio bus move requested: $current_target -> $wanted"
        fi
        current_target="$wanted"
    else
        echo "MuPiBox audio bus could not move to $wanted; will retry" >&2
    fi
    return 1
}

# One check starts pw-dump, wpctl and two Python programs. Repeating it every
# second cost a quarter of a Raspberry Pi 4 core on an idle box. The watcher
# reports changes of outputs, bus links and settings instead. Reading from it
# with a timeout keeps the 1s cadence for delayed BlueZ/A2DP publishing and for
# the process checks below without starting a program.
watch_fd=""
watch_pid=""
watch_started=0
start_watch() {
    watch_started=$SECONDS
    exec {watch_fd}< <(exec python3 "$(dirname "$(readlink -f "$0")")/audio-bus-watch.py" "$DB")
    watch_pid=$!
}
start_watch
recheck=1     # 1: a check is due or has to be repeated
retries=0
last_check=$SECONDS
while :; do
    if [[ -n "$bus_pid" ]]; then
        kill -0 "$bus_pid" 2>/dev/null || break
    else
        kill -0 "$eq_pid" 2>/dev/null || break
    fi
    if [[ -n "$watch_fd" ]]; then
        rc=0
        read -r -t 1 -u "$watch_fd" _ || rc=$?
        if (( rc == 0 )); then
            recheck=1
            retries=0
        elif (( rc <= 128 )); then
            echo "Audio output watcher ended; checking every second until it runs again" >&2
            exec {watch_fd}<&-
            watch_fd=""
            watch_pid=""
        fi
    else
        sleep 1
        recheck=1
        retries=0
        (( SECONDS - watch_started < 30 )) || start_watch
    fi
    # A move that never links is retried every second at first, then every 5s.
    if (( recheck && (retries < 30 || SECONDS - last_check >= 5) )) ||
       (( SECONDS - last_check >= 60 )); then
        last_check=$SECONDS
        if retarget_bus; then
            recheck=0
            retries=0
        else
            recheck=1
            retries=$((retries + 1))
        fi
    fi
done
if [[ -n "$bus_pid" ]]; then
    wait "$bus_pid"
else
    wait "$eq_pid" || true
    echo "MuPiBox EQ client exited; requesting audio bus restart" >&2
    exit 75
fi
