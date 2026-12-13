#!/usr/bin/env bash
# Installs the Piper TTS engine (OHF-Voice/piper1-gpl, PyPI package
# "piper-tts", GPL-3.0-or-later -- see THIRD_PARTY_NOTICES.md) into a
# dedicated venv under /usr/local/lib/mupibox-ng, run as its own subprocess
# (internal/tts/piper_warm.go + piper_worker.py, stdin/stdout JSON
# protocol) -- never linked into the mupibox Go binary.
#
# rhasspy/piper (the old project, self-contained binary releases, MIT) was
# archived 2025-10-06; development moved to OHF-Voice/piper1-gpl, which
# ships only as a Python package invoked as "python3 -m piper", not a
# standalone binary, and is GPL-3.0-or-later (embeds espeak-ng, also GPL).
# A venv keeps piper-tts and its dependencies (onnxruntime, ...) isolated
# from the system Python (required on Debian/DietPi 12+ due to PEP 668
# "externally managed environment") and from MuPiBox-NG's own Go toolchain.
#
# Version is pinned deliberately (Phase 11 licensing round, owner
# decision): normal installs/updates must not silently pick up a newer
# Piper release -- a Piper upgrade is its own explicit, versioned change.
# Override only for a deliberate, reviewed upgrade.
#
# This only installs the engine; voices are handled separately by
# scripts/install-tts-voices.sh. Idempotent: safe to re-run.
set -euo pipefail

if [[ ${EUID:-$(id -u)} -ne 0 ]]; then
    echo "Run as root: sudo bash scripts/install-piper-engine.sh" >&2
    exit 1
fi

# 1.8.0 is the version currently hardware-tested for MuPiBox NG
# (github.com/OHF-Voice/piper1-gpl, GPL-3.0-or-later).
PIPER_TTS_VERSION="${MUPIBOX_PIPER_TTS_VERSION:-1.8.0}"
VENV_DIR="${MUPIBOX_PIPER_VENV:-/usr/local/lib/mupibox-ng/piper-venv}"

if ! command -v python3 >/dev/null 2>&1; then
    echo "python3 is required but not found." >&2
    exit 1
fi

PYTHON_VERSION="$(python3 -c 'import sys; print(f"{sys.version_info.major}.{sys.version_info.minor}")')"
if ! python3 -c 'import venv' >/dev/null 2>&1; then
    if apt-cache show "python${PYTHON_VERSION}-venv" >/dev/null 2>&1; then
        DEBIAN_FRONTEND=noninteractive apt-get install -y "python${PYTHON_VERSION}-venv"
    else
        DEBIAN_FRONTEND=noninteractive apt-get install -y python3-venv
    fi
fi

install -d -m 0755 "$(dirname "$VENV_DIR")"
# A failed earlier venv creation can leave bin/python3 behind without pip
# (for example when python3-venv was missing). Treat that as incomplete
# state and recreate it so rerunning this installer is genuinely idempotent.
if [[ ! -x "$VENV_DIR/bin/python3" || ! -x "$VENV_DIR/bin/pip" ]]; then
    rm -rf "$VENV_DIR"
    python3 -m venv "$VENV_DIR"
fi

"$VENV_DIR/bin/pip" install --quiet --upgrade pip
"$VENV_DIR/bin/pip" install --quiet "piper-tts==${PIPER_TTS_VERSION}"

VERSION="$("$VENV_DIR/bin/python3" -c "import importlib.metadata as m; print(m.version('piper-tts'))")"
if [[ "$VERSION" != "$PIPER_TTS_VERSION" ]]; then
    echo "piper-tts installed as $VERSION but $PIPER_TTS_VERSION was requested -- pin mismatch, check pip's resolver output above." >&2
    exit 1
fi
echo "piper-tts $VERSION (pinned) installed at $VENV_DIR"
echo "Set tts_piper_python to $VENV_DIR/bin/python3 in config.json (this is already the built-in default)."
