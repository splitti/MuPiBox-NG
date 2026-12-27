#!/usr/bin/env bash
# Build the core executables from this source snapshot. Never installs or signs.
set -euo pipefail
umask 022
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$root"
arch="${1:-$(go env GOHOSTARCH)}"
out="${2:?usage: scripts/build-source.sh <amd64|arm64> <new output directory>}"
case "$arch" in amd64|arm64) ;; *) echo "Unsupported architecture" >&2; exit 2;; esac
out="$(realpath -m -- "$out")"
[[ ! -e "$out" && ! -L "$out" && -d "$(dirname "$out")" ]] || { echo "Output must be a new directory in an existing parent" >&2; exit 2; }
[[ "$out" != "$root" && "$root" != "$out/"* ]] || { echo "Refusing repository replacement" >&2; exit 2; }
want="$(awk '$1=="toolchain" {print $2}' go.mod)"
have="$(go env GOVERSION)"
[[ "$want" =~ ^go[0-9]+\.[0-9]+\.[0-9]+$ && "$(printf '%s\n%s\n' "$want" "$have" | sort -V | head -1)" == "$want" ]] || { echo "Go toolchain must be at least $want" >&2; exit 2; }
version="$(tr -d '\r\n' <VERSION)"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][A-Za-z0-9.-]+)?$ ]] || { echo "Invalid VERSION" >&2; exit 2; }
[[ -z "$(go env GOFLAGS)" ]] || { echo "Clear GOFLAGS for an auditable build" >&2; exit 2; }
export GOOS=linux GOARCH="$arch" CGO_ENABLED=1
if [[ "$arch" != "$(go env GOHOSTARCH)" ]]; then
    case "$arch" in arm64) export CC=aarch64-linux-gnu-gcc;; amd64) export CC=x86_64-linux-gnu-gcc;; esac
fi
command -v "${CC:-cc}" >/dev/null || { echo "Required C compiler not found" >&2; exit 2; }
stage="$(mktemp -d -- "$(dirname "$out")/.mupi-build.XXXXXXXX")"
trap 'rm -rf -- "$stage"' EXIT
for cmd in mupibox mupibox-system-agent mupibox-updater mupi-update mupibox-boot-confirm mupibox-classic-migrate; do
    cgo=0
    [[ "$cmd" != mupibox ]] || cgo=1
    CGO_ENABLED="$cgo" go build -buildvcs=false -trimpath -ldflags "-X main.version=$version" -o "$stage/$cmd" "./cmd/$cmd"
done
# A module of its own: its dependencies stay out of the programs above.
(cd cmd/mupibox-acme && CGO_ENABLED=0 go build -mod=readonly -buildvcs=false -trimpath -ldflags "-s -w -X main.version=$version" -o "$stage/mupibox-acme" .)
printf '%s\n' "$version" > "$stage/VERSION"
if git rev-parse --verify HEAD >/dev/null 2>&1; then
    git rev-parse HEAD > "$stage/SOURCE_COMMIT"
    if [[ -n "$(git status --porcelain)" ]]; then printf '%s\n' 'dirty source tree; not an official release' > "$stage/BUILD_STATUS"; fi
fi
(cd "$stage"; sha256sum mupibox mupibox-system-agent mupibox-updater mupi-update mupibox-boot-confirm mupibox-classic-migrate mupibox-acme > SHA256SUMS)
[[ ! -e "$out" && ! -L "$out" ]] || { echo "Output already exists" >&2; exit 2; }
mv -T -- "$stage" "$out"
trap - EXIT
echo "Core executables built for linux/$arch. Not an installable or signed device release."
