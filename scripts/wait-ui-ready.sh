#!/bin/sh
# Keep optional boot services off the interactive startup path.
# Return immediately once the current boot logged MUPIBOX_UI_READY.
# Never block recovery indefinitely if the UI is broken.
set -eu

i=0
while [ "$i" -lt 50 ]; do
    if journalctl -b -u mupibox-ng.service --no-pager -n 120 2>/dev/null | grep -q 'MUPIBOX_UI_READY'; then
        exit 0
    fi
    i=$((i + 1))
    sleep 0.1
done

exit 0
