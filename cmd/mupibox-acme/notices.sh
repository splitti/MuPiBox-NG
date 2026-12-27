#!/usr/bin/env bash
# Rewrite LICENSES/mupibox-acme-dependencies.txt from the modules that are
# really compiled in. notices_test.go fails when it is out of date.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
out=../../LICENSES/mupibox-acme-dependencies.txt
{
    echo "Third-party modules compiled into mupibox-acme, the optional certificate helper."
    echo "All are used unmodified. Source code, also for the modules under the Mozilla"
    echo "Public License 2.0: https://proxy.golang.org/<module>/@v/<version>.zip"
    GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go list -mod=readonly -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}{{"\t"}}{{.Version}}{{"\t"}}{{.Dir}}{{end}}{{end}}' . | LC_ALL=C sort -u |
    while IFS=$'\t' read -r module version dir; do
        printf '\n===== %s %s =====\n\n' "$module" "$version"
        found=0
        # Also below the top: some modules contain adopted code.
        while IFS= read -r file; do
            found=1
            tr -d '\r' < "$file"
            echo
        done < <(find "$dir" -type f \( -name 'LICENSE*' -o -name 'LICENCE*' -o -name 'COPYING*' -o -name 'NOTICE*' \) -not -path '*/testdata/*' | LC_ALL=C sort)
        [[ $found == 1 ]] || { echo "no license file: $module" >&2; exit 1; }
    done
} > "$out.new"
mv "$out.new" "$out"
