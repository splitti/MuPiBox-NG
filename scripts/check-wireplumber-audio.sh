#!/usr/bin/env bash
# Recover a cold-boot WirePlumber ALSA probe which exposes a card but no output
# sink. Works for local Pi, I2S and USB DACs without restarting healthy boots.
set -euo pipefail

export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/mupibox-pipewire}"
export PIPEWIRE_RUNTIME_DIR="${PIPEWIRE_RUNTIME_DIR:-/run/mupibox-pipewire}"

retry_file="${XDG_RUNTIME_DIR}/wireplumber-audio-retries"
retry_limit="${MUPIBOX_WIREPLUMBER_RETRY_LIMIT:-2}"
wait_steps="${MUPIBOX_WIREPLUMBER_SINK_WAIT_STEPS:-30}"
[[ "$retry_limit" =~ ^[0-9]+$ ]] || retry_limit=2
[[ "$wait_steps" =~ ^[0-9]+$ ]] || wait_steps=30

# Check only for a physical/network output, never the virtual MuPiBox bus.
# In particular, this must not change volume or mute state while probing.
has_sink() {
    pw-dump 2>/dev/null | python3 -c '
import json, sys
try:
    objects = json.load(sys.stdin)
except (ValueError, OSError):
    sys.exit(1)
for obj in objects:
    props = (obj.get("info") or {}).get("props") or {}
    name = str(props.get("node.name") or "")
    if props.get("media.class") == "Audio/Sink" and name and name not in ("mupibox_audio_bus", "mupibox_audio_bus_output"):
        sys.exit(0)
sys.exit(1)
'
}

# A deliberately selected Bluetooth or network output can legitimately have
# no connected sink. Don't restart the local session manager for that case.
selected_target() {
    local db="${MUPIBOX_DB:-/var/lib/mupibox-ng/mupibox.db}"
    [[ -r "$db" ]] || return 0
    python3 - "$db" 2>/dev/null <<'PY' || true
import json, sqlite3, sys
try:
    con = sqlite3.connect('file:' + sys.argv[1] + '?mode=ro', uri=True)
    try:
        row = con.execute("SELECT value FROM settings WHERE key='box.settings'").fetchone()
    finally:
        con.close()
    if row:
        print(str((json.loads(row[0]).get('output') or {}).get('target_id') or 'local'))
except (ValueError, sqlite3.Error, OSError, TypeError):
    pass
PY
}

for ((step=0; step<wait_steps; step++)); do
    if has_sink; then
        rm -f "$retry_file"
        exit 0
    fi
    sleep 0.1
done
if has_sink; then
    rm -f "$retry_file"
    exit 0
fi

target="$(selected_target)"
if [[ -n "$target" && "$target" != "local" && "$target" != "local-headphones" ]]; then
    rm -f "$retry_file"
    exit 0
fi

alsa_playback="$(aplay -l 2>/dev/null || true)"
card_lines="$(grep -E '^card [0-9]+:' <<<"$alsa_playback" || true)"
if [[ -z "$card_lines" ]]; then
    rm -f "$retry_file"
    exit 0
fi

# HDMI can be exposed by ALSA without any connected audio-capable display.
# With no other playback card, a missing HDMI sink is not a recoverable I2S/
# onboard card race and must not cause spurious WirePlumber restarts.
non_hdmi_cards="$(grep -Eiv '(hdmi|vc4)' <<<"$card_lines" || true)"
if [[ -z "$non_hdmi_cards" ]]; then
    rm -f "$retry_file"
    exit 0
fi

retries=0
if [[ -r "$retry_file" ]]; then
    read -r retries <"$retry_file" || retries=0
fi
[[ "$retries" =~ ^[0-9]+$ ]] || retries=0

if (( retries < retry_limit )); then
    retries=$((retries + 1))
    printf '%s\n' "$retries" >"$retry_file"
    echo "MuPiBox audio recovery: ALSA card present but no PipeWire output sink; WirePlumber retry $retries/$retry_limit." >&2
    echo "MuPiBox audio recovery: ALSA cards: $(tr '\n' ';' <<<"$card_lines")" >&2
    pw-dump 2>/dev/null | python3 -c '
import json, sys
try:
    objects = json.load(sys.stdin)
except ValueError:
    sys.exit(0)
for obj in objects:
    props = (obj.get("info") or {}).get("props") or {}
    if props.get("media.class") in ("Audio/Device", "Audio/Sink"):
        print("MuPiBox audio recovery: PipeWire", props.get("media.class"), props.get("device.name") or props.get("node.name") or "unknown", "profile=" + str(props.get("device.profile.name") or "unknown"), file=sys.stderr)
' || true
    exit 75
fi

echo "MuPiBox audio recovery: still no PipeWire output sink after $retry_limit WirePlumber retries; leaving service running for diagnostics." >&2
exit 0
