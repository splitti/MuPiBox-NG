#!/bin/sh
# Keep optional boot services off the interactive startup path.
# Return immediately once the UI reported ready in this boot: the backend
# then creates the marker below (tmpfs, cleared at every boot, preserved
# across backend restarts). Testing for the file starts no process. A
# backend without the marker still logs MUPIBOX_UI_READY; the journal is
# read once a second as a fallback instead of ten times a second.
# Never block recovery indefinitely if the UI is broken.
set -eu

marker="${MUPIBOX_UI_READY_FILE:-/run/mupibox-ng/ui-ready}"
i=0
while [ "$i" -lt 50 ]; do
    if [ -e "$marker" ]; then
        exit 0
    fi
    if [ $((i % 10)) -eq 0 ] && journalctl -b -u mupibox-ng.service --no-pager -n 120 2>/dev/null | grep -q 'MUPIBOX_UI_READY'; then
        exit 0
    fi
    i=$((i + 1))
    sleep 0.1
done

exit 0
