#!/usr/bin/env bash
# Run every ui/qtquick/tests/tst_*.qml on its own with Qt 6, without a display.
# Usage: run-qml-tests.sh [rounds]   (more than one round shows unstable tests)
# One process per file: a crash or hang in one file does not hide the others.
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.." || exit 2
rounds="${1:-1}"
[[ "$rounds" =~ ^[1-9][0-9]?$ ]] || { echo "usage: $0 [rounds]" >&2; exit 2; }
runner="${QMLTESTRUNNER:-/usr/lib/qt6/bin/qmltestrunner}"
[[ -x "$runner" ]] || { echo "qmltestrunner of Qt 6 not found: $runner" >&2; exit 2; }
export QT_QPA_PLATFORM=offscreen QT_QUICK_BACKEND=software QML_DISABLE_DISK_CACHE=1 LC_ALL=C.UTF-8
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
export XDG_RUNTIME_DIR="$work"
shopt -s nullglob
files=(ui/qtquick/tests/tst_*.qml)
((${#files[@]})) || { echo "no QML tests found" >&2; exit 2; }
failed=0
for ((round = 1; round <= rounds; round++)); do
    for file in "${files[@]}"; do
        timeout -k 5 120 "$runner" -input "$file" >"$work/log" 2>&1
        rc=$?
        # A file without a single test result has not tested anything.
        totals="$(grep -a '^Totals:' "$work/log" | tail -n 1)"
        if ((rc == 0)) && [[ "$totals" =~ ^Totals:\ [1-9] ]]; then
            echo "ok   $file (${totals#Totals: })"
            continue
        fi
        failed=$((failed + 1))
        echo "FAIL $file (round $round, exit $rc)"
        grep -aE '^(FAIL!|XPASS)|Loc:|Actual|Expected|not installed|Error' "$work/log" | head -n 40
    done
done
echo "qml: ${#files[@]} files, $rounds round(s), $failed failed"
((failed == 0))
