#!/bin/sh
# Keep optional discovery services behind the MuPiBox backend startup path.
# Return as soon as the local health endpoint answers. Never block recovery
# indefinitely if the backend is unhealthy.
set -eu

i=0
while [ "$i" -lt 50 ]; do
    if curl -fsS --max-time 1 http://127.0.0.1:8090/api/health >/dev/null 2>&1; then
        exit 0
    fi
    i=$((i + 1))
    sleep 0.1
done

exit 0
