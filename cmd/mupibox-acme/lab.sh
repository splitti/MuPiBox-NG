#!/usr/bin/env bash
# Complete certificate orders against a local CA, cut off from any network.
#   lab.sh <pebble binary> <pebble source directory>
# Pebble (Let's Encrypt's test CA) is not part of this repository:
#   go install github.com/letsencrypt/pebble/v2/cmd/pebble@v2.10.3
set -euo pipefail
export MUPIBOX_ACME_PEBBLE="$(realpath "$1")" MUPIBOX_ACME_PEBBLE_SOURCE="$(realpath "$2")"
cd "$(dirname "${BASH_SOURCE[0]}")"
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
go test -race -c -o "$work/lab.test" .
echo "nameserver 127.0.0.1" > "$work/resolv.conf"
unshare --net --mount bash -euc '
    ip link set lo up
    mount --bind "$1/resolv.conf" "$(realpath /etc/resolv.conf)"
    "$1/lab.test" -test.v -test.run "Lab" -test.timeout 10m
' lab "$work"
