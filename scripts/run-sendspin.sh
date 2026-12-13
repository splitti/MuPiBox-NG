#!/usr/bin/env bash
# Generate Sendspin's runtime config from the single MuPiBox settings database,
# then replace this wrapper with the release-matched player daemon.
set -euo pipefail

DB="${MUPIBOX_DB:-/var/lib/mupibox-ng/mupibox.db}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="${SENDSPIN_PLAYER_BIN:-$ROOT/bin/sendspin-player}"
RUNTIME_DIR="${RUNTIME_DIRECTORY:-/run/mupibox-sendspin}"
CONFIG="$RUNTIME_DIR/player.yaml"

[[ -x "$BIN" ]] || { echo "sendspin-player is not installed" >&2; exit 69; }
[[ -f "$DB" ]] || { echo "MuPiBox database is unavailable: $DB" >&2; exit 69; }
mkdir -p "$RUNTIME_DIR"

state="$(python3 - "$DB" "$CONFIG" <<'PY'
import hashlib, json, os, re, socket, sqlite3, sys, uuid

db_path, config_path = sys.argv[1:3]
con = sqlite3.connect(db_path)
try:
    row = con.execute("SELECT value FROM settings WHERE key='box.settings'").fetchone()
finally:
    con.close()
if not row:
    raise SystemExit("MuPiBox settings are not initialized")
settings = json.loads(row[0])
svc = ((settings.get("services") or {}).get("sendspin") or {})
audio = settings.get("audio") or {}
wifi = settings.get("wifi") or {}

hostname = socket.gethostname().strip() or "mupibox"
name = str(svc.get("player_name") or "").strip() or f"MuPiBox · {hostname}"
codec = str(svc.get("preferred_codec") or "pcm").strip().lower()
if codec not in {"pcm", "flac", "opus"}:
    codec = "pcm"
buffer_ms = int(svc.get("buffer_ms") or 150)
static_delay_ms = int(svc.get("static_delay_ms") or 0)

# Sendspin deliberately does not select a hardware device here. The explicit
# "PipeWire Sound Server" ALSA PCM is provided by pipewire-alsa and therefore
# enters PipeWire's default sink, mupibox_audio_bus, just like every provider.
# This avoids relying on the ambiguous ALSA "default" PCM.

primary_mac = str(wifi.get("primary_mac") or "").strip().lower()
if re.fullmatch(r"[0-9a-f]{2}(?::[0-9a-f]{2}){5}", primary_mac):
    client_id = primary_mac
else:
    try:
        machine_id = open("/etc/machine-id", encoding="ascii").read().strip()
    except OSError:
        machine_id = hostname
    client_id = str(uuid.uuid5(uuid.NAMESPACE_DNS, "mupibox-sendspin:" + machine_id))

# JSON string literals are valid YAML double-quoted scalars and avoid shell/YAML
# injection for user-controlled names.
q = json.dumps
lines = [
    f"name: {q(name)}",
    f"client_id: {q(client_id)}",
    f"buffer_ms: {buffer_ms}",
    f"static_delay_ms: {static_delay_ms}",
    f"audio_device: {q('PipeWire Sound Server')}",
    f"preferred_codec: {q(codec)}",
    "buffer_capacity: 1048576",
    "max_sample_rate: 48000",
    "max_bit_depth: 16",
    f"product_name: {q('MuPiBox NG')}",
    f"manufacturer: {q('MuPiBox')}",
    "no_reconnect: false",
]
with open(config_path, "w", encoding="utf-8") as handle:
    handle.write("\n".join(lines) + "\n")
os.chmod(config_path, 0o600)
engine = svc.get("engine") or "go"
if engine not in ("go", "cpp"):
    raise SystemExit("Unknown Sendspin engine")
print(("cpp" if engine == "cpp" else "enabled") if bool(svc.get("enabled")) else "disabled")
PY
)"

if [[ "$state" == "cpp" ]]; then
  exec /usr/bin/python3 "$ROOT/scripts/run-sendspin-cpp-lab.py"
fi

if [[ "$state" != "enabled" ]]; then
  echo "MuPiBox Sendspin service is disabled in box settings."
  exit 0
fi

exec "$BIN" --daemon --config "$CONFIG"