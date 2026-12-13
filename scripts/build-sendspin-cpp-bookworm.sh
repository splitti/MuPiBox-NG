#!/usr/bin/env bash
# Optional Sendspin C++ ARM64 build. No install or release side effects.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="$(realpath -m "${1:?output directory required}")"
test ! -e "$OUT"
source /etc/os-release
[[ "$ID" == debian && "$VERSION_ID" == 12 ]] || { echo "Build requires Debian 12" >&2; exit 1; }
case "$(uname -m)" in
 aarch64) cross=();;
 x86_64)
  cross=(-DCMAKE_SYSTEM_NAME=Linux -DCMAKE_SYSTEM_PROCESSOR=aarch64 -DCMAKE_C_COMPILER=aarch64-linux-gnu-gcc -DCMAKE_CXX_COMPILER=aarch64-linux-gnu-g++ -DCMAKE_FIND_ROOT_PATH=/usr/aarch64-linux-gnu -DCMAKE_FIND_ROOT_PATH_MODE_PROGRAM=NEVER)
  export PKG_CONFIG_LIBDIR=/usr/lib/aarch64-linux-gnu/pkgconfig:/usr/share/pkgconfig
  unset PKG_CONFIG_PATH
  ;;
 *) exit 1;;
esac
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
clone() {
 local name="$1" repo="$2" tag="$3" sha="$4"
 git -c advice.detachedHead=false clone --quiet --depth 1 --branch "$tag" "https://github.com/$repo.git" "$WORK/$name"
 [[ "$(git -C "$WORK/$name" rev-parse HEAD)" == "$sha" ]] || { echo "Unexpected source revision: $name" >&2; exit 1; }
 case "$name" in
  micro_flac) git -C "$WORK/$name" submodule update --init --recursive --depth 1 lib/micro-ogg-demuxer;;
  micro_opus) git -C "$WORK/$name" submodule update --init --recursive --depth 1 lib/opus lib/micro-ogg-demuxer;;
 esac
 git -C "$WORK/$name" rev-parse HEAD
 git -C "$WORK/$name" submodule status --recursive
}
{
 clone cli Sendspin/sendspin-cpp-cli v1.0.1 ee76f35f851a468e9eae01f22354a38a98d85129
 clone sendspin Sendspin/sendspin-cpp v0.10.0 a10289a838a0c3e777efdd73b8ad19506b8f2bc9
 clone arduinojson bblanchon/ArduinoJson v7.4.1 32520135092970120a5ac165cf45f48e658c421d
 clone micro_flac esphome-libs/micro-flac v0.3.1 d0cadb9ded5779d2de8f957530c77845c42770bd
 clone micro_opus esphome-libs/micro-opus v0.3.5 3e9ce44c56ab8007261d68c511f0162599542aa2
 clone ixwebsocket machinezone/IXWebSocket v12.0.1 64fae7676bd8fe31f7cb4bcde7a6841892dad65e
 clone noise_c esphome-libs/noise-c v0.1.13 a1e08809a1b8f65cd91765ba7d68a6d00648ad61
} > "$WORK/sources.txt"
git -C "$WORK/cli" apply --check "$ROOT/patches/sendspin-cpp-cli-v1.0.1-mupibox-volume.patch"
git -C "$WORK/cli" apply "$ROOT/patches/sendspin-cpp-cli-v1.0.1-mupibox-volume.patch"
git -C "$WORK/cli" apply --check "$ROOT/patches/sendspin-cpp-cli-v1.0.1-mupibox-live-volume.patch"
git -C "$WORK/cli" apply "$ROOT/patches/sendspin-cpp-cli-v1.0.1-mupibox-live-volume.patch"
g++ -std=c++17 -O2 -Wall -Wextra -Werror -I"$WORK/cli/src" "$ROOT/tests/sendspin_cpp_gain.cpp" "$WORK/cli/src/pcm_volume.cpp" "$WORK/cli/src/pcm_ring.cpp" -o "$WORK/gain-test"
for ceiling in 100 60 30 0; do MUPIBOX_SENDSPIN_MAX_VOLUME="$ceiling" "$WORK/gain-test" "$ceiling"; done
MUPIBOX_SENDSPIN_MAX_VOLUME=invalid "$WORK/gain-test" 0
cmake -S "$WORK/cli" -B "$WORK/build" "${cross[@]}" \
 -DCMAKE_BUILD_TYPE=Release -DSENDSPIN_CLI_BUILD_TESTS=OFF \
 -DSENDSPIN_CLI_WITH_TUI=OFF -DSENDSPIN_CLI_WITH_PORTAUDIO=OFF \
 -DSENDSPIN_CLI_WITH_ALSA=OFF -DSENDSPIN_CLI_WITH_PULSE=OFF \
 -DSENDSPIN_CLI_WITH_PIPEWIRE=ON -DSENDSPIN_CLI_WITH_MDNS=ON \
 -DSENDSPIN_GIT_TAG=a10289a838a0c3e777efdd73b8ad19506b8f2bc9 \
 -DFETCHCONTENT_FULLY_DISCONNECTED=ON \
 -DFETCHCONTENT_SOURCE_DIR_SENDSPIN="$WORK/sendspin" \
 -DFETCHCONTENT_SOURCE_DIR_ARDUINOJSON="$WORK/arduinojson" \
 -DFETCHCONTENT_SOURCE_DIR_MICRO_FLAC="$WORK/micro_flac" \
 -DFETCHCONTENT_SOURCE_DIR_MICRO_OPUS="$WORK/micro_opus" \
 -DFETCHCONTENT_SOURCE_DIR_IXWEBSOCKET="$WORK/ixwebsocket" \
 -DFETCHCONTENT_SOURCE_DIR_NOISE_C="$WORK/noise_c" 2>&1 | tee "$WORK/configure.log"
grep -q '^-- sendspin-cli audio backends: null, stdout, pipewire$' "$WORK/configure.log"
grep -E '^-- sendspin-cli mDNS: ' "$WORK/configure.log" | grep -qvE ': (none|off|disabled)$' || { echo 'Required DNS-SD backend missing' >&2; exit 1; }
cmake --build "$WORK/build" --parallel "${BUILD_JOBS:-2}" --target sendspin-cli
bin="$WORK/build/sendspin-cli"
readelf -h "$bin" | grep -q 'Machine:.*AArch64'
readelf -d "$bin" | grep -q 'NEEDED.*libdns_sd.so.1' || { echo "DNS-SD linkage missing" >&2; exit 1; }
max="$(readelf -V "$bin" | grep -o 'GLIBC_[0-9.]*' | sort -Vu | tail -1)"
[[ -n "$max" && "$(printf '%s\n' "$max" GLIBC_2.36 | sort -V | tail -1)" == GLIBC_2.36 ]]
if readelf -d "$bin" | grep -Eq 'RPATH|RUNPATH'; then echo 'Unexpected RPATH/RUNPATH' >&2; exit 1; fi
# Collect actual source revisions, dependency license files and build metadata.
# This is an inventory for private review, not a public redistribution clearance.
mkdir -p "$OUT"
install -m 0755 "$bin" "$OUT/sendspin-cpp-player"
install -m 0644 "$WORK/sources.txt" "$OUT/sources.txt"
printf '%s\n' "$max" > "$OUT/glibc-floor.txt"
readelf -d "$bin" > "$OUT/dynamic-dependencies.txt"
dpkg-query -W -f='${binary:Package}\t${Version}\n' > "$OUT/build-packages.tsv"
for dep in cli sendspin arduinojson micro_flac micro_opus ixwebsocket noise_c; do
  find "$WORK/$dep" -type f \( -iname 'license*' -o -iname 'copying*' -o -iname 'notice*' \) -not -path '*/.git/*' -print0 |
    while IFS= read -r -d '' f; do
      dest="$OUT/licenses/$dep/${f#"$WORK/$dep/"}"
      install -D -m 0644 "$f" "$dest"
    done
done
(cd "$OUT"; sha256sum sendspin-cpp-player > SHA256SUMS)
