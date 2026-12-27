#!/bin/sh
# Starts the touchscreen UI, on the output the parents chose (NG#27).
# Without a choice, or if the chosen screen is not connected, nothing changes:
# a wrong entry must never leave the box without a picture.
pref=${MUPIBOX_DISPLAY_PREF:-/var/lib/mupibox-ng/display-output}
conf=${MUPIBOX_KMS_CONFIG:-/run/mupibox-ui/kms.json}
drm=${MUPIBOX_DRM:-/sys/class/drm}

connector_dir() {
    for d in "$drm"/card*-"$1"; do
        [ "$(cat "$d/status" 2>/dev/null)" = connected ] && { echo "$d"; return 0; }
    done
    return 1
}

# Qt writes HDMI-A-1 as HDMI1 and DSI-1 as DSI1.
qt_name() { echo "$1" | sed 's/-A-/-/; s/-//'; }

configure() {
    rm -f "$conf"
    [ -r "$pref" ] || return 0
    read -r mode chosen _ < "$pref" || [ -n "$mode" ] || return 0
    case "$mode" in single|mirror) ;; *) return 0 ;; esac
    case "$chosen" in HDMI-A-[0-9]|DSI-[0-9]|DP-[0-9]) ;; *) return 0 ;; esac
    main=$(connector_dir "$chosen") || return 0
    size=$(head -n 1 "$main/modes" 2>/dev/null)
    outputs="{\"name\":\"$(qt_name "$chosen")\",\"primary\":true,\"virtualIndex\":0}"
    index=0
    for d in "$drm"/card*-*; do
        [ "$(cat "$d/status" 2>/dev/null)" = connected ] || continue
        other=${d##*/}
        other=${other#card*-}
        [ "$other" = "$chosen" ] && continue
        case "$other" in HDMI-A-[0-9]|DSI-[0-9]|DP-[0-9]) ;; *) continue ;; esac
        index=$((index + 1))
        # Mirroring shows the same picture, so both need the same resolution.
        if [ "$mode" = mirror ] && [ -n "$size" ] && grep -qx "$size" "$d/modes" 2>/dev/null; then
            entry="{\"name\":\"$(qt_name "$other")\",\"mode\":\"$size\",\"clones\":\"$(qt_name "$chosen")\",\"virtualIndex\":$index}"
        else
            entry="{\"name\":\"$(qt_name "$other")\",\"mode\":\"off\"}"
        fi
        outputs="$outputs,$entry"
    done
    [ "$index" -gt 0 ] || return 0
    printf '{"outputs":[%s]}\n' "$outputs" > "$conf" || return 0
    export QT_QPA_EGLFS_KMS_CONFIG="$conf"
}

configure
exec "$@"
