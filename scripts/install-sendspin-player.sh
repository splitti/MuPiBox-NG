#!/usr/bin/env bash
# The signed MuPiBox release carries its own Sendspin player. Keep it with
# that release, so upgrades and rollback select matching audio code.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly VERSION="v1.8.2-mupibox.6"
readonly BIN="$ROOT/bin/sendspin-player"
readonly VERSION_FILE="$ROOT/bin/sendspin-version"
readonly NOTICES="$ROOT/LICENSES/sendspin-dependencies.txt"

if [[ "$(uname -m)" != "aarch64" ]]; then
  echo "Sendspin player is only installed on arm64 MuPiBox devices (got $(uname -m))." >&2
  exit 1
fi

if [[ ! -x "$BIN" || ! -f "$VERSION_FILE" || "$(cat "$VERSION_FILE")" != "$VERSION" || ! -s "$NOTICES" ]]; then
  # Only developer source-checkout installs may build a missing binary.
  # Public releases must already contain the verified variant; never fall
  # back to the original (different-gain) upstream binary.
  if [[ -f "$ROOT/go.mod" && -x "$ROOT/scripts/build-sendspin-player.sh" ]]; then
    "$ROOT/scripts/build-sendspin-player.sh" "$BIN" "$NOTICES"
  else
    echo "Missing or incompatible bundled Sendspin player; repair the MuPiBox release." >&2
    exit 1
  fi
fi

export DEBIAN_FRONTEND=noninteractive
packages=()
if ! dpkg-query -W -f='${Status}' libopus0 2>/dev/null | grep -q '^install ok installed$'; then
  packages+=(libopus0)
fi
if ! dpkg-query -W -f='${Status}' libasound2 2>/dev/null | grep -q '^install ok installed$' &&
   ! dpkg-query -W -f='${Status}' libasound2t64 2>/dev/null | grep -q '^install ok installed$'; then
  if apt-cache show libasound2t64 2>/dev/null | grep -q '^Package: libasound2t64$'; then
    packages+=(libasound2t64)
  else
    packages+=(libasound2)
  fi
fi
# The optional C++ receiver links to OS-provided DNS-SD and PipeWire.
# Install only these ordinary distribution packages; never fetch executables
# from an upstream release or change the default selected engine.
if [[ -x "$ROOT/bin/sendspin-cpp-player" ]]; then
  if ! dpkg-query -W -f='${Status}' libavahi-compat-libdnssd1 2>/dev/null | grep -q '^install ok installed$'; then
    packages+=(libavahi-compat-libdnssd1)
  fi
  if ! dpkg-query -W -f='${Status}' libpipewire-0.3-0 2>/dev/null | grep -q '^install ok installed$' &&
     ! dpkg-query -W -f='${Status}' libpipewire-0.3-0t64 2>/dev/null | grep -q '^install ok installed$'; then
    if apt-cache show libpipewire-0.3-0t64 2>/dev/null | grep -q '^Package: libpipewire-0.3-0t64$'; then
      packages+=(libpipewire-0.3-0t64)
    else
      packages+=(libpipewire-0.3-0)
    fi
  fi
fi
if (( ${#packages[@]} )); then
  apt-get update -qq
  apt-get install -y --no-install-recommends "${packages[@]}"
fi
