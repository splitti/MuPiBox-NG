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

# 800x480 for a monitor that does not offer it: 60 Hz with the line rate of VGA
# (31.5 kHz), which nearly every monitor locks on to.
panel_line="33.264 800 840 968 1056 480 490 492 525 -hsync -vsync"

# The Qt mode for size $3 on the output in directory $1, if its partner in $2
# mirrors it. A DSI panel has one fixed size, so HDMI has to follow it.
mirror_mode() {
    if grep -qx "$3" "$1/modes" 2>/dev/null; then
        echo "$3"
        return 0
    fi
    case "$3 ${1##*/} ${2##*/}" in
        "800x480 "*-HDMI-A-[0-9]" "*-DSI-[0-9]) grep -qx "$3" "$2/modes" 2>/dev/null && echo "$panel_line" ;;
        *) return 1 ;;
    esac
}

# The size both screens can show: the first of the chosen one if possible.
mirror_size() {
    for size in $(cat "$1/modes" 2>/dev/null) 800x480; do
        case "$size" in *i) continue ;; esac
        mirror_mode "$1" "$2" "$size" >/dev/null && mirror_mode "$2" "$1" "$size" >/dev/null && { echo "$size"; return 0; }
    done
    return 1
}

configure() {
    rm -f "$conf"
    [ -r "$pref" ] || return 0
    read -r mode chosen _ < "$pref" || [ -n "$mode" ] || return 0
    case "$mode" in single|mirror) ;; *) return 0 ;; esac
    case "$chosen" in HDMI-A-[0-9]|DSI-[0-9]|DP-[0-9]) ;; *) return 0 ;; esac
    main=$(connector_dir "$chosen") || return 0
    size=
    main_mode=
    outputs=
    index=0
    panel=
    for d in "$drm"/card*-*; do
        [ "$(cat "$d/status" 2>/dev/null)" = connected ] || continue
        other=${d##*/}
        other=${other#card*-}
        [ "$other" = "$chosen" ] && continue
        case "$other" in HDMI-A-[0-9]|DSI-[0-9]|DP-[0-9]) ;; *) continue ;; esac
        index=$((index + 1))
        # Mirroring shows the same picture, so both need the same resolution.
        if [ "$mode" = mirror ] && [ -z "$size" ] && size=$(mirror_size "$main" "$d"); then
            main_mode="\"mode\":\"$(mirror_mode "$main" "$d" "$size")\","
            # The chosen screen follows this one. A DSI panel then sets the
            # size for every other screen as well, not only for the chosen one.
            panel=$d
        fi
        if [ -n "$size" ] && { other_mode=$(mirror_mode "$d" "$main" "$size") || other_mode=$(mirror_mode "$d" "$panel" "$size"); }; then
            entry="{\"name\":\"$(qt_name "$other")\",\"mode\":\"$other_mode\",\"clones\":\"$(qt_name "$chosen")\",\"virtualIndex\":$index}"
        else
            entry="{\"name\":\"$(qt_name "$other")\",\"mode\":\"off\"}"
        fi
        outputs="$outputs,$entry"
    done
    [ "$index" -gt 0 ] || return 0
    printf '{"outputs":[{"name":"%s",%s"primary":true,"virtualIndex":0}%s]}\n' "$(qt_name "$chosen")" "$main_mode" "$outputs" > "$conf" || return 0
    export QT_QPA_EGLFS_KMS_CONFIG="$conf"
}

configure
exec "$@"
