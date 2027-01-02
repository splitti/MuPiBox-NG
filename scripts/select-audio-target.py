#!/usr/bin/env python3
# Select the physical PipeWire sink without ever silently falling back
# from an explicitly configured HAT audio card to HDMI.
import json, os, re, sqlite3, sys

db_path, dump_path, current_default, bus_node, local_only = sys.argv[1:6]
settings = {}
if os.path.exists(db_path):
    try:
        con = sqlite3.connect(f"file:{db_path}?mode=ro", uri=True)
        try:
            row = con.execute("SELECT value FROM settings WHERE key='box.settings'").fetchone()
        finally:
            con.close()
        if row:
            settings = json.loads(row[0])
    except Exception:
        settings = {}

with open(dump_path, encoding="utf-8") as f:
    objects = json.load(f)

sinks = []
for obj in objects:
    props = (obj.get("info") or {}).get("props") or {}
    if props.get("media.class") != "Audio/Sink":
        continue
    name = str(props.get("node.name") or "")
    if not name or name == bus_node:
        continue
    sinks.append((name, props))

output = settings.get("output") or {}
target_id = str(output.get("target_id") or "local").strip()
audio = settings.get("audio") or {}
device = str(audio.get("device") or "").strip()

# A disconnected Bluetooth target may fall back only to a real local ALSA
# output. Never select another Bluetooth speaker or the virtual bus.
if local_only == "1":
    sinks = [(name, props) for name, props in sinks if name.startswith("alsa_output.")]
elif target_id in ("local", "local-headphones"):
    # BlueZ may still be connected or even be the WirePlumber default after
    # a failed disconnect. Explicit wired selection must never use that sink.
    sinks = [(name, props) for name, props in sinks
             if not name.startswith("bluez_") and props.get("device.api") != "bluez5"]

def contains(props, needle):
    n = needle.lower()
    for value in props.values():
        if isinstance(value, str) and n in value.lower():
            return True
    return False

# Child-facing Bluetooth selection carries the actual MAC. BlueZ node names
# use underscores while other properties commonly retain colons.
if target_id.startswith("bluetooth:") and local_only != "1":
    mac = target_id.split(":", 1)[1].strip().upper()
    macs = [mac]
    # Two headphones at once: the selected one leads, the other one plays
    # along, and either of them alone is still the selected output.
    pair = output.get("bluetooth_pair")
    if output.get("bluetooth_pair_active") is True and isinstance(pair, list) and len(pair) == 2:
        pair = [str(address).strip().upper() for address in pair]
        if pair[0] == mac and pair[1]:
            macs = pair
    found = []
    for mac in macs:
        token = mac.lower().replace(":", "_")
        found += [name for name, props in sinks if token in name.lower() or contains(props, mac)][:1]
    if found:
        # Only the running bus asks for both; everything else needs one sink.
        print("\n".join(found if os.environ.get("MUPIBOX_ALL_TARGETS") == "1" else found[:1]))
        raise SystemExit(0)
    # The target is explicit. BlueZ can report Connected before WirePlumber
    # publishes the A2DP sink; returning no target here makes the outer retry
    # loop wait for *this* sink instead of silently routing back to the box.
    # Exit code 3 tells the loop that this exact device is absent.
    raise SystemExit(3)

# The optional second ALSA output is selected only by an explicit, validated
# target. Never route an unavailable headphone sink to HDMI or Bluetooth.
# If unplugged, fall back to the separately configured primary output.
if target_id == "local-headphones" and local_only != "1":
    wanted = str(output.get("headphones_sink") or "").strip()
    if output.get("headphones_enabled") and wanted.startswith("alsa_output."):
        for name, _ in sinks:
            if name == wanted:
                print(name)
                raise SystemExit(0)
    # Do not send a potentially elevated headphone stream to the speaker.
    if output.get("headphones_enabled") and output.get("headphones_max_volume", 30) > 50:
        print("Elevated headphone limit: waiting for headphone sink or explicit output switch", file=sys.stderr)
        if local_only == "2" and wanted.startswith("alsa_output."):
            print(wanted)
            raise SystemExit(0)
        raise SystemExit(5)
    print("Optional headphone sink is unavailable; using primary local output", file=sys.stderr)

# For primary local routing, exclude the optional headphone sink unless
# explicitly selected above, even when WirePlumber considers it the default.
secondary = str(output.get("headphones_sink") or "").strip()
if output.get("headphones_enabled") and secondary:
    sinks = [(name, props) for name, props in sinks if name != secondary]

# The persisted device is historically an mpv device string. Reuse only the
# hardware identity from it; all applications themselves now target the bus.
if device.startswith("pipewire/"):
    wanted = device.split("/", 1)[1]
    if wanted != bus_node:
        for name, _ in sinks:
            if name == wanted:
                print(name)
                raise SystemExit(0)
        print(f"Configured PipeWire output {wanted} is missing; refusing a different output", file=sys.stderr)
        raise SystemExit(4)

m = re.search(r"(?:^|/)\w*:CARD=([^,/:]+)", device, re.I)
# On migrated boxes the backend device is the virtual bus rather than the
# physical card. The MuPiHAT audio flag is then the authoritative hardware
# identity: NEVER use WirePlumber's default HDMI sink in its place.
card = m.group(1) if m else ""
mupihat = settings.get("mupihat") or {}
if not card and mupihat.get("audio_enabled") is True:
    card = "MAX98357A"
if card:
    for name, props in sinks:
        card_name = str(props.get("alsa.card_name") or props.get("api.alsa.card.name") or "")
        if card_name.lower() == card.lower() or contains(props, card):
            print(name)
            raise SystemExit(0)
    print(f"Configured ALSA audio card {card} is missing; refusing silent HDMI fallback", file=sys.stderr)
    raise SystemExit(4)

if current_default and current_default != bus_node:
    for name, _ in sinks:
        if name == current_default:
            print(name)
            raise SystemExit(0)

# No explicitly configured card: first prefer non-HDMI local sinks.
# The PipeWire default can be the virtual bus itself after an audio restart.
for name, _ in sinks:
    if name.startswith("alsa_output.") and "hdmi" not in name.lower():
        print(name)
        raise SystemExit(0)
for name, _ in sinks:
    if name.startswith("alsa_output."):
        print(name)
        raise SystemExit(0)
if sinks:
    print(sinks[0][0])
    raise SystemExit(0)
raise SystemExit(1)
