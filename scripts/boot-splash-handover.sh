#!/bin/sh
# Show the MuPiBox splash once vc4 KMS owns the display and keep it visible
# until the Qt UI takes over.
set -eu

DEFAULT_IMAGE="/opt/mupibox-release/current/ui/qtquick/assets/mupibox-startscreen.jpg"
IMAGE="${1:-/var/lib/mupibox-ng/boot-splash.jpg}"
[ -r "$IMAGE" ] || IMAGE="$DEFAULT_IMAGE"
[ -r "$IMAGE" ] || exit 0
[ -e /dev/tty1 ] || exit 0

# Kernel-timestamped marks for boot measurements (dmesg | grep MUPIBOX_SPLASH).
# stdout is the screen (tty1), so nothing may be printed there.
mark() { echo "MUPIBOX_SPLASH_MARK $1" >/dev/kmsg 2>/dev/null || true; }

fb_name() { cat /sys/class/graphics/fb0/name 2>/dev/null || true; }

# Normally systemd-modules-load has already pulled these in from
# /etc/modules-load.d/mupibox-display.conf. Trigger them here as a fallback for
# upgraded systems so KMS starts binding as early as possible.
modprobe vc4 >/dev/null 2>&1 || true
modprobe v3d >/dev/null 2>&1 || true

# Paint only once, on the final vc4 KMS framebuffer. Painting the firmware
# framebuffer (simplefb) first showed the splash about a second earlier, but
# the vc4 takeover blanks it again, and a splash that flashes, goes black and
# comes back looks broken. The screen stays black until KMS is there (6.6 s
# into the kernel on a Pi 4 with the 7" display).
i=0
while [ ! -e /dev/fb0 ] && [ "$i" -lt 60 ]; do
    i=$((i + 1))
    sleep 0.05
done
[ -e /dev/fb0 ] || exit 0

# Hold the image for a second so Qt EGLFS can take over without a black
# frame. The hold runs in the background: the UI waits for this service, and
# Main.qml shows the same image while the app loads.
paint() {
    /usr/bin/fbi -T 1 -d /dev/fb0 --noverbose --nointeractive -a -t 1 -1 "$IMAGE" </dev/tty1 >/dev/null 2>&1 &
    mark "painted-$1"
}

# Wait for vc4 KMS to replace simplefb.
i=0
while [ "$i" -lt 200 ]; do
    [ "$(fb_name)" = "vc4drmfb" ] && break
    i=$((i + 1))
    sleep 0.05
done

if [ "$(fb_name)" = "vc4drmfb" ]; then
    paint kms
else
    # No KMS after 10 s (display without vc4): one paint on what is there.
    paint "$(fb_name)"
fi

exit 0
