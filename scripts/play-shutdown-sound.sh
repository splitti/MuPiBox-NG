#!/usr/bin/env bash
# Block an orderly shutdown or reboot until MuPiBox has finished its configured
# shutdown sound. This service is intentionally active for the whole boot so it
# also catches KEY_POWER/gpio-shutdown, logind and manual power transitions.
set -u

# Do not turn an ordinary service stop/update into a shutdown sound. During
# a real machine shutdown or reboot, systemd reports the global state as
# "stopping". This is more reliable than looking for a particular target job:
# by the time ExecStop runs, poweroff.target/reboot.target may already have
# moved through the job queue on fast systems.
if [[ "${MUPIBOX_FORCE_SHUTDOWN_SOUND:-0}" != "1" ]]; then
    system_state="$(systemctl is-system-running 2>/dev/null || true)"
    if [[ "$system_state" != "stopping" ]]; then
        jobs="$(systemctl list-jobs --no-legend --no-pager 2>/dev/null || true)"
        if ! grep -Eq '(^|[[:space:]])(poweroff|halt|reboot)\.target[[:space:]]+start([[:space:]]|$)' <<<"$jobs"; then
            exit 0
        fi
    fi
fi

# The endpoint is local-only and returns only after the sound process exits
# and the short PipeWire/hardware drain grace has elapsed. Its own 25 s playback
# bound plus curl's 28 s deadline keeps shutdown fail-safe even if a user
# uploaded a broken or unexpectedly long clip.
if ! curl --silent --show-error --fail --max-time 28 \
    --request POST http://127.0.0.1:8090/api/internal/system-sound/shutdown-blocking \
    >/dev/null; then
    echo 'MuPiBox: shutdown sound guard could not complete; continuing power transition.' >&2
fi
exit 0