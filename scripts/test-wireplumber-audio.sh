#!/usr/bin/env bash
# Hardware-free regression checks for the WirePlumber cold-boot recovery guard.
set -euo pipefail
script="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/check-wireplumber-audio.sh"
root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
mkdir -p "$root/bin" "$root/run"

cat >"$root/bin/aplay" <<'MOCK'
#!/bin/sh
cat "$MOCK_ALSA"
MOCK
cat >"$root/bin/pw-dump" <<'MOCK'
#!/bin/sh
cat "$MOCK_PW_DUMP"
MOCK
cat >"$root/bin/wpctl" <<'MOCK'
#!/bin/sh
echo 'probe unexpectedly changed PipeWire state' >&2
exit 99
MOCK
chmod +x "$root/bin/"*

write_target() {
    python3 - "$root/box.db" "$1" <<'PY'
import sqlite3, json, sys
con = sqlite3.connect(sys.argv[1])
con.execute('CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT)')
con.execute('REPLACE INTO settings VALUES (?, ?)', ('box.settings', json.dumps({'output': {'target_id':sys.argv[2]}})))
con.commit()
con.close()
PY
}
write_alsa() { printf '%s\n' "$1" > "$root/alsa.txt"; }
write_pw() { printf '%s\n' "$1" > "$root/pw.json"; }

run_check() {
    local expected="$1" rc=0
    env PATH="$root/bin:$PATH" XDG_RUNTIME_DIR="$root/run" PIPEWIRE_RUNTIME_DIR="$root/run" \
        MUPIBOX_DB="$root/box.db" MOCK_ALSA="$root/alsa.txt" MOCK_PW_DUMP="$root/pw.json" \
        MUPIBOX_WIREPLUMBER_SINK_WAIT_STEPS=1 \
        bash "$script" >"$root/out" 2>"$root/err" || rc=$?
    if [[ "$rc" != "$expected" ]]; then
        echo "expected rc=$expected, got $rc; stderr: $(cat "$root/err")" >&2
        exit 1
    fi
}
reset_retries() { rm -f "$root/run/wireplumber-audio-retries"; }

write_target local
write_alsa 'card 0: sndrpihifiberry [snd_rpi_hifiberry_dac], device 0: HiFi [HiFi]'
write_pw '[{"info":{"props":{"media.class":"Audio/Device","device.name":"alsa_card.platform-soc_sound"}}},{"info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.platform-soc_sound.stereo-fallback"}}}]'
run_check 0
[[ ! -e "$root/run/wireplumber-audio-retries" ]]

# A virtual bus alone is not a functioning output.
write_pw '[{"info":{"props":{"media.class":"Audio/Device","device.name":"alsa_card.platform-soc_sound"}}},{"info":{"props":{"media.class":"Audio/Sink","node.name":"mupibox_audio_bus"}}}]'
run_check 75
[[ "$(cat "$root/run/wireplumber-audio-retries")" == 1 ]]
run_check 75
[[ "$(cat "$root/run/wireplumber-audio-retries")" == 2 ]]
run_check 0
grep -q 'after 2 WirePlumber retries' "$root/err"

# Other ALSA playback cards get the same recovery, never just bcm2835.
for card in 'bcm2835 Headphones' 'MAX98357A' 'USB DAC'; do
    reset_retries
    write_alsa "card 0: Audio [$card], device 0: HiFi [HiFi]"
    run_check 75
done

# Explicit non-local output and HDMI-only devices must not restart WirePlumber.
write_alsa 'card 0: sndrpihifiberry [snd_rpi_hifiberry_dac], device 0: HiFi [HiFi]'
write_target 'bluetooth:AA:BB:CC:DD:EE:FF'
reset_retries
run_check 0
write_target 'local'
write_alsa 'card 0: vc4hdmi0 [vc4-hdmi-0], device 0: MAI PCM i2s-hifi-0 [MAI PCM i2s-hifi-0]'
run_check 0

# No hardware present = no false recovery.
write_alsa 'aplay: device_list:279: no soundcards found...'
run_check 0

# Once a sink appears, clear the retry counter and leave volume/mute untouched.
write_alsa 'card 0: sndrpihifiberry [snd_rpi_hifiberry_dac], device 0: HiFi [HiFi]'
write_pw '[{"info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.platform-soc_sound.stereo-fallback"}}}]'
printf '2\n' > "$root/run/wireplumber-audio-retries"
run_check 0
[[ ! -e "$root/run/wireplumber-audio-retries" ]]
printf '%s\n' 'WirePlumber audio recovery regression tests passed.'
