#!/bin/sh
# Hold mupibox-ui.service back until the KMS/DRM display driver (vc4) has
# registered its connectors. On Raspberry Pi the early framebuffer is the
# firmware simplefb; vc4-drm takes over a moment later. Starting Qt EGLFS before
# that races the display handover (black screen / hang, seen on hardware).
# card0 may be the render-only v3d node, so wait for a real connector directory
# (/sys/class/drm/card*-*) instead of a fixed card number.
# Never block boot indefinitely: after ~15 s return 1. Used as an
# ExecCondition this cleanly skips the UI on a headless box without marking the
# service failed or triggering Restart=always.
i=0
while [ "$i" -lt 150 ]; do
    for c in /sys/class/drm/card*-*; do
        [ -e "$c/status" ] || continue
        [ "$(cat "$c/status" 2>/dev/null)" = "connected" ] && exit 0
    done
    i=$((i + 1))
    sleep 0.1
done
echo "wait-drm-ready: no DRM connector after 15 s, skipping touchscreen UI" >&2
exit 1
