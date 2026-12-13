#!/usr/bin/env bash
# Ship the standard MuPi coloring templates to the persistent Samba directory.
# NEVER overwrite user additions, modified bundled pictures, or symlinks.
set -euo pipefail

ROOT="${1:-/opt/mupibox-release/current}"
TARGET="${2:-/srv/mupibox/coloringpages}"
SOURCE="$ROOT/coloring-pages"
# Source-checkout installations do not use the staged release tree.
if [[ ! -d "$SOURCE" && -d "$ROOT/assets/coloring-pages" ]]; then
    SOURCE="$ROOT/assets/coloring-pages"
fi
[[ -d "$SOURCE" ]] || { echo "Missing bundled coloring pages: $SOURCE" >&2; exit 1; }
install -d -m 0775 -o mupibox -g mupibox "$TARGET"

shopt -s nullglob
pages=("$SOURCE"/*.png "$SOURCE"/*.jpg "$SOURCE"/*.jpeg)
(("${#pages[@]}" > 0)) || { echo "No bundled coloring pages in $SOURCE" >&2; exit 1; }
added=0
for src in "${pages[@]}"; do
    dest="$TARGET/$(basename "$src")"
    # Also preserve broken symlinks: these still belong to the user.
    [[ -e "$dest" || -L "$dest" ]] && continue
    # Create a fully written, correctly owned inode before publishing it.
    # A hardlink succeeds only when the destination name does not yet exist.
    tmp="$(mktemp "$TARGET/.mupi-coloring.XXXXXXXX")"
    if ! install -m 0664 -o mupibox -g mupibox "$src" "$tmp"; then
        rm -f -- "$tmp"
        exit 1
    fi
    if ln -- "$tmp" "$dest" 2>/dev/null; then
        added=$((added + 1))
    elif [[ ! -e "$dest" && ! -L "$dest" ]]; then
        rm -f -- "$tmp"
        echo "Cannot install bundled coloring page: $dest" >&2
        exit 1
    fi
    rm -f -- "$tmp"
done
echo "MuPiBox: $added bundled coloring page(s) added to $TARGET (existing pictures preserved)"
