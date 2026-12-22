#!/usr/bin/env bash
# Runs every standalone test file of one kind, one process per file, and
# fails if any file fails or none is found. New test files are picked up
# without editing the workflow.
#
#   run-test-files.sh node     touch UI, web admin and script tests (Node)
#   run-test-files.sh python   script, packaging and CLA gate tests
#   run-test-files.sh syntax   bash -n and Python parse of all shipped scripts
set -u
cd "$(dirname "$0")/../.." || exit 2
shopt -s nullglob

kind="${1:-}"
case "$kind" in
node)
	files=(ui/qtquick/tests/*.js ui/qtquick/tests/*.cjs webui/tests/*.js webui/tests/*.cjs scripts/tests/*.js)
	run() { node --test "$1"; }
	;;
python)
	files=(scripts/tests/test_*.py scripts/test_*.py tests/test_*.py .github/scripts/test_*.py)
	run() { python3 -B "$1"; }
	;;
syntax)
	files=(scripts/*.sh scripts/*.bash scripts/*.py scripts/tests/*.py tests/*.py .github/scripts/*.py .github/scripts/*.sh)
	run() {
		case "$1" in
		*.py) python3 -B -c 'import ast, sys; ast.parse(open(sys.argv[1], "rb").read(), sys.argv[1])' "$1" ;;
		*) bash -n "$1" ;;
		esac
	}
	;;
*)
	echo "usage: $0 node|python|syntax" >&2
	exit 2
	;;
esac

ran=0
failed=()
for file in "${files[@]}"; do
	case "$file" in
	*/bench_*) continue ;; # benchmarks, not tests
	esac
	run "$file"
	rc=$?
	ran=$((ran + 1))
	if [ "$rc" -ne 0 ]; then
		failed+=("$file")
		echo "::error file=$file::$kind check failed (exit $rc)"
	fi
done

echo "$kind: $ran files, ${#failed[@]} failed"
for file in "${failed[@]}"; do
	echo "  FAIL $file"
done
[ "$ran" -gt 0 ] && [ "${#failed[@]}" -eq 0 ]
