#!/usr/bin/env bash
# Install/update the optional Audible provider helper outside the immutable
# MuPiBox release tree. The helper is a separate process because the third-
# party audible Python package uses the non-public Audible API.
set -euo pipefail

ROOT="${1:-/opt/mupibox-release/current}"
SRC="$ROOT/providers/audible"
TARGET="/opt/audible-poc"
VENV="$TARGET/.venv"

[[ -f "$SRC/web_bridge.py" && -f "$SRC/requirements.txt" ]] || {
    echo "Audible provider payload missing under $SRC" >&2
    exit 1
}

install -d -m 0755 "$TARGET"
install -m 0755 "$SRC/web_bridge.py" "$TARGET/web_bridge.py"
install -m 0644 "$SRC/requirements.txt" "$TARGET/requirements.txt"

needs_install=1
if [[ -x "$VENV/bin/python" ]]; then
    if "$VENV/bin/python" - <<'PY' >/dev/null 2>&1
import audible
import cryptography
raise SystemExit(0 if getattr(audible, "__version__", "") == "0.12.0" else 1)
PY
    then
        needs_install=0
    fi
fi

if [[ "$needs_install" -eq 1 ]]; then
    if ! python3 -m venv "$VENV" >/dev/null 2>&1; then
        export DEBIAN_FRONTEND=noninteractive
        apt-get update
        apt-get install -y --no-install-recommends python3-venv
        python3 -m venv "$VENV"
    fi
    "$VENV/bin/pip" install --disable-pip-version-check -r "$TARGET/requirements.txt"
fi

"$VENV/bin/python" -m py_compile "$TARGET/web_bridge.py"
install -d -m 0700 -o mupibox -g mupibox /var/lib/mupibox-ng/audible
echo "Audible provider helper ready."
