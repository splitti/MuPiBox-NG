#!/bin/sh
set -eu

state=/var/lib/mupibox-ng/spotify
key_file="$state/soloist-api-key"
volume_file="$state/startup-volume"

[ -x /usr/local/lib/mupibox-ng/soloist ] || {
  echo "soloist binary is not installed" >&2
  exit 1
}
[ -s "$key_file" ] || {
  echo "Soloist API key is not configured" >&2
  exit 1
}

api_key=$(sed -n '1p' "$key_file")
# Respect the single MuPiBox volume policy even if the persisted startup
# file was written before a new, lower maximum volume was configured.
# This only affects the initial Soloist volume, not Connect transfer events.
volume=$(python3 - "$volume_file" <<'PY'
import json, sqlite3, sys
desired = 30
try:
    with open(sys.argv[1], encoding="utf-8") as f:
        desired = int(f.readline().strip())
except (FileNotFoundError, ValueError, OSError):
    pass
maximum = 100
try:
    connection = sqlite3.connect("file:/var/lib/mupibox-ng/mupibox.db?mode=ro", uri=True, timeout=2)
    try:
        row = connection.execute("SELECT value FROM settings WHERE key='box.settings'").fetchone()
        if row:
            audio = json.loads(row[0]).get("audio") or {}
            configured = audio.get("max_volume")
            if isinstance(configured, int) and 1 <= configured <= 100:
                maximum = configured
    finally:
        connection.close()
except (sqlite3.Error, OSError, ValueError, TypeError):
    pass
print(max(0, min(desired, maximum, 100)))
PY
)
# Never start Soloist with an empty or garbled volume (e.g. python3 missing).
case "$volume" in
  ''|*[!0-9]*) volume=30 ;;
esac

# Soloist keeps the key itself, so it does not appear in the process list.
# Releases without this command still need it as an argument.
set --
if ! printf '%s\n' "$api_key" | /usr/local/lib/mupibox-ng/soloist setup-api-key --data-dir "$state/soloist-data" >/dev/null 2>&1; then
  set -- --api-key "$api_key"
fi

exec /usr/local/lib/mupibox-ng/soloist \
  --device-name "$(hostname)" \
  "$@" \
  --data-dir "$state/soloist-data" \
  --cache-dir "$state/soloist-cache" \
  --cache-size 100 \
  --initial-volume "$volume" \
  --ws 127.0.0.1:9090
