#!/usr/bin/env bash
# Build the isolated community Qt runner with Debian 12's target Qt ABI.
# Works on native ARM64 or an isolated AMD64 Bookworm cross-build environment.
# No package installation, root access requirement, or device modifications.
set -euo pipefail
umask 022
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
out="$(realpath -m "${1:?usage: build-qt-guest-runner.sh <new output directory>}")"
source /etc/os-release
[[ "$ID" == debian && "$VERSION_ID" == 12 ]] || { echo "Use a Debian 12 build environment." >&2; exit 1; }
[[ ! -e "$out" && ! -L "$out" && -d "$(dirname "$out")" && "$out" != "$root" && "$out" != "$root/"* ]] || exit 2
for cmd in cmake c++ readelf sha256sum; do command -v "$cmd" >/dev/null || { echo "Required tool missing: $cmd" >&2; exit 2; }; done
case "$(uname -m)" in
 aarch64) cross=();;
 x86_64)
  cross=(-DCMAKE_SYSTEM_NAME=Linux -DCMAKE_SYSTEM_PROCESSOR=aarch64
    -DCMAKE_CXX_COMPILER=aarch64-linux-gnu-g++
    -DQt6_DIR=/usr/lib/aarch64-linux-gnu/cmake/Qt6
    -DQT_HOST_PATH=/usr -DQT_HOST_PATH_CMAKE_DIR=/usr/lib/x86_64-linux-gnu/cmake
    -DCMAKE_FIND_ROOT_PATH_MODE_PROGRAM=NEVER);;
 *) echo "Unsupported build host" >&2; exit 2;;
esac
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
cmake -S "$root/tools/mupi-notes-qt-community/guest-runner" -B "$tmp/build" "${cross[@]}" \
  -DCMAKE_BUILD_TYPE=Release -DMUPIBOX_QT_GUEST_TEST_HOOKS=OFF
cmake --build "$tmp/build" --parallel 1 --target mupi-qt-guest-runner
bin="$tmp/build/mupi-qt-guest-runner"
readelf -h "$bin" | grep -q 'Machine:.*AArch64'
max="$(readelf -V "$bin" | grep -o 'GLIBC_[0-9.]*' | sort -Vu | tail -1)"
[[ -n "$max" && "$(printf '%s\n' "$max" GLIBC_2.36 | sort -V | tail -1)" == GLIBC_2.36 ]] || { echo "Unsupported glibc ABI: $max" >&2; exit 1; }
if readelf -d "$bin" | grep -Eq 'RPATH|RUNPATH'; then echo "Unexpected library search path" >&2; exit 1; fi
mkdir -m 755 "$out"
install -m 755 "$bin" "$out/mupi-qt-guest-runner"
(cd "$out"; sha256sum mupi-qt-guest-runner > SHA256SUMS)
echo "Guest runner built. Device Qt ABI and sandbox acceptance still required."
