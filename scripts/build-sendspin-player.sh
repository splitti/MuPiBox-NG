#!/usr/bin/env bash
# Build the MuPiBox-specific Sendspin player from a pinned upstream source.
# Downstream changes: cubic gain (mpv parity), reports of volume 0 and unmute,
# monotonic clock/scheduler fixes,
# an idle player that releases its audio device and stops searching for servers,
# and audio that stays in order with the stream/start and stream/clear messages.
# Public ARM64 releases bundle the result; no compiler is needed on a user's Pi.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="$(realpath -m "${1:?usage: build-sendspin-player.sh <binary> <notices>}")"
NOTICES="$(realpath -m "${2:?missing notices destination}")"
readonly UPSTREAM_VERSION=v1.8.2
readonly UPSTREAM_COMMIT=830294f67f2a19607a7cdab0e11a3a3f71bd2749
readonly VERSION=v1.8.2-mupibox.7
readonly PATCH="$ROOT/patches/sendspin-v1.8.2-mupibox-volume.patch"
readonly CLOCK_PATCH="$ROOT/patches/sendspin-v1.8.2-mupibox-clock.patch"
readonly DISCOVERY_PATCH="$ROOT/patches/sendspin-v1.8.2-mupibox-discovery.patch"
readonly DEPENDENCY_PATCH="$ROOT/patches/sendspin-v1.8.2-mupibox-dependencies.patch"
readonly IDLE_PATCH="$ROOT/patches/sendspin-v1.8.2-mupibox-idle.patch"
readonly ORDER_PATCH="$ROOT/patches/sendspin-v1.8.2-mupibox-order.patch"
# Use the same patched Go toolchain as the main NG build, rather than the
# older default toolchain in the upstream dependency's go.mod.
want_go="$(awk '$1 == "toolchain" { print $2 }' "$ROOT/go.mod")"
have_go="$(cd "$ROOT" && go env GOVERSION)"
if [[ -n "$want_go" && "$(printf '%s\n%s\n' "$want_go" "$have_go" | sort -V | head -n1)" != "$want_go" ]]; then
    echo "Go $have_go is older than the NG toolchain $want_go" >&2
    exit 1
fi
export GOTOOLCHAIN="$have_go"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

git -c advice.detachedHead=false clone --quiet --depth 1 --branch "$UPSTREAM_VERSION" https://github.com/Sendspin/sendspin-go.git "$tmp/source"
cd "$tmp/source"
[[ "$(git rev-parse HEAD)" == "$UPSTREAM_COMMIT" ]] || { echo "Unexpected Sendspin source commit" >&2; exit 1; }
git apply --check "$PATCH"
git apply "$PATCH"
git apply --check "$CLOCK_PATCH"
git apply "$CLOCK_PATCH"
git apply --check "$DISCOVERY_PATCH"
git apply "$DISCOVERY_PATCH"
git apply --check "$DEPENDENCY_PATCH"
git apply "$DEPENDENCY_PATCH"
git apply --check "$IDLE_PATCH"
git apply "$IDLE_PATCH"
git apply --check "$ORDER_PATCH"
git apply "$ORDER_PATCH"
go mod verify
GOFLAGS= go test -mod=readonly ./pkg/discovery

# The actual upstream PCM gain function and its downstream regression tests.
GOFLAGS= go test -mod=readonly ./pkg/audio/output/volume.go ./pkg/audio/output/volume_test.go
GOFLAGS= go test -mod=readonly -run PlayerState ./pkg/protocol
GOFLAGS= go test -mod=readonly ./pkg/sync
# Uses miniaudio's silent device, so no sound hardware is needed.
GOFLAGS= go test -mod=readonly -run 'Idle|StaysOpen|StaysClosed' ./pkg/audio/output
GOFLAGS= go test -mod=readonly ./pkg/sendspin/scheduler.go ./pkg/sendspin/constants.go ./pkg/sendspin/scheduler_test.go

# Link against Bookworm's minimum supported ARM64 libopus ABI. Packages are
# extracted into a temporary build-only sysroot, never installed on the host
# and never shipped; the target uses its distribution's security-updated libopus0.
readonly OPUS_BASE=https://deb.debian.org/debian/pool/main/o/opus
fetch_deb() {
    local name="$1" sha="$2"
    curl -fsSL --retry 3 --connect-timeout 15 "$OPUS_BASE/$name" -o "$tmp/$name"
    printf '%s  %s\n' "$sha" "$tmp/$name" | sha256sum -c -
    dpkg-deb -x "$tmp/$name" "$tmp/sysroot"
}
fetch_deb libopus-dev_1.3.1-3_arm64.deb 2d55c5f4a0e965f6bd71ed1bb6951ec477b996f65b3830930fe04f2b2fbe6dd7
fetch_deb libopus0_1.3.1-3_arm64.deb a7efb06da15cc7f1ffff62bfdd77ba43f2a2065b8b59185ad1d14031c5a9e354
export PKG_CONFIG_LIBDIR="$tmp/sysroot/usr/lib/aarch64-linux-gnu/pkgconfig"
export PKG_CONFIG_SYSROOT_DIR="$tmp/sysroot"
unset PKG_CONFIG_PATH
export GOOS=linux GOARCH=arm64 CGO_ENABLED=1 GOFLAGS=
if [[ "$(uname -m)" == aarch64 ]]; then
    export CC=gcc
else
    export CC=aarch64-linux-gnu-gcc
fi
export CGO_LDFLAGS="-Wl,-rpath-link,$tmp/sysroot/usr/lib/aarch64-linux-gnu"
go build -p 2 -mod=readonly -tags=nolibopusfile -trimpath -buildvcs=false \
    -ldflags "-X github.com/Sendspin/sendspin-go/internal/version.Version=$VERSION -s -w" \
    -o "$tmp/sendspin-player" .
go mod verify
# DietPi Bookworm uses glibc 2.36. Refuse a binary that would only run on
# Trixie, or one that accidentally carries a build-host library search path.
glibc_max="$(readelf -V "$tmp/sendspin-player" | grep -o 'GLIBC_[0-9.]*' | sort -Vu | tail -n1)"
[[ -n "$glibc_max" && "$(printf '%s\n%s\n' "$glibc_max" GLIBC_2.36 | sort -V | tail -n1)" == GLIBC_2.36 ]] || {
    echo "Sendspin requires unsupported glibc: $glibc_max" >&2
    exit 1
}
if readelf -d "$tmp/sendspin-player" | grep -E 'RPATH|RUNPATH' >/dev/null; then
    echo "Sendspin has a build-host library search path" >&2
    exit 1
fi

# Reproduce the licenses/notices of the actual linked Go dependency modules.
go list -mod=readonly -tags=nolibopusfile -deps -f '{{with .Module}}{{.Path}}{{"\t"}}{{.Version}}{{"\t"}}{{.Dir}}{{end}}' . | sort -u > "$tmp/modules"
{
    printf 'Sendspin %s, downstream MuPiBox volume, clock, discovery, idle and order patches\nUpstream commit: %s\n\n' "$UPSTREAM_VERSION" "$UPSTREAM_COMMIT"
    cat LICENSE
    if [[ -f NOTICE ]]; then cat NOTICE; fi
    while IFS=$'\t' read -r module version directory; do
        [[ -n "$module" && "$module" != github.com/Sendspin/sendspin-go ]] || continue
        printf '\n\n===== %s %s =====\n' "$module" "$version"
        found=0
        for file in "$directory"/LICENSE* "$directory"/COPYING* "$directory"/NOTICE* "$directory"/UNLICENSE*; do
            [[ -f "$file" ]] || continue
            printf '\n--- %s ---\n' "$(basename "$file")"
            cat "$file"
            found=1
        done
        [[ "$found" == 1 ]] || { echo "No license found for $module" >&2; exit 1; }
    done < "$tmp/modules"
} > "$tmp/notices"
mkdir -p "$(dirname "$OUT")" "$(dirname "$NOTICES")"
install -m 0755 "$tmp/sendspin-player" "$OUT"
install -m 0644 "$tmp/notices" "$NOTICES"
printf '%s\n' "$VERSION" > "$(dirname "$OUT")/sendspin-version"

# Optional package-builder receipt. This is a local integrity/provenance record,
# not a signature or proof of a trusted build machine.
if [[ "$(basename "$OUT")" == sendspin-player && "$NOTICES" == "$(dirname "$OUT")/sendspin-dependencies.txt" ]]; then
    python3 - "$ROOT" "$(dirname "$OUT")" "$UPSTREAM_COMMIT" "$VERSION" "$have_go" <<'PY_RECEIPT'
import hashlib,json,sys
from pathlib import Path
root,out=map(Path,sys.argv[1:3])
commit,version,toolchain=sys.argv[3:]
inputs=["scripts/build-sendspin-player.sh"]+["patches/sendspin-v1.8.2-mupibox-"+p+".patch" for p in ("volume","clock","discovery","dependencies","idle","order")]
def digest(path):
    with path.open("rb") as f:return hashlib.file_digest(f,"sha256").hexdigest()
(out/"sendspin-build.json").write_text(json.dumps({"schema":1,"upstream_commit":commit,"version":version,"toolchain":toolchain,"inputs":{p:digest(root/p) for p in inputs},"outputs":{p:digest(out/p) for p in ("sendspin-player","sendspin-version","sendspin-dependencies.txt")}},indent=2,sort_keys=True)+"\n")
PY_RECEIPT
fi
