#!/usr/bin/env bash
# Keep Spotify Soloist current without touching the user's API key or pairing data.
# Spotify publishes a stable per-architecture archive and Soloist builds expire
# 90 days after their embedded build timestamp.
set -euo pipefail

MODE="${1:-auto}"
case "$MODE" in
    auto|force) ;;
    *) echo "usage: $0 [auto|force]" >&2; exit 2 ;;
esac

# The unit also has an ExecCondition, but check again for manual calls and
# before contacting Spotify. Missing/invalid persisted consent fails closed.
spotify_allowed() {
    /opt/mupibox-release/current/bin/mupibox -config /etc/mupibox-ng/config.json -check-spotify >/dev/null 2>&1
}
spotify_allowed || exit 0

TARGET="/usr/local/lib/mupibox-ng/soloist"
STATE_DIR="/var/lib/mupibox-ng/spotify"
STATUS_FILE="$STATE_DIR/soloist-update-status.json"
LOCK_FILE="/run/mupibox-soloist-update.lock"
URL="https://soloist-builds.spotifycdn.com/soloist_release_arm64.tar.gz"
LIFETIME_DAYS=90
AUTO_WINDOW_DAYS=14
# Minimum tested release build: Soloist 2.0.0.21 (2026-12-11).
# Keep newer builds; the rolling Spotify archive is not redistributed.
MINIMUM_BUILD=1796947288
LIFETIME_SECONDS=$((LIFETIME_DAYS * 86400))

install -d -m 0750 -o mupibox -g mupibox "$STATE_DIR"
exec 9>"$LOCK_FILE"
if ! flock -n 9; then
    exit 0
fi

json_status() {
    local state="$1" message="$2" installed_version="${3:-}" latest_version="${4:-}" last_check="${5:-}"
    local installed_build="${6:-0}" latest_build="${7:-0}" updated="${8:-false}"
    local now expiry=0 remaining=0 build_date="" expires_at=""
    now="$(date -u +%s)"
    if [[ "$installed_build" =~ ^[0-9]+$ ]] && (( installed_build > 0 )); then
        expiry=$((installed_build + LIFETIME_SECONDS))
        remaining=$(((expiry - now) / 86400))
        build_date="$(date -u -d "@$installed_build" +%Y-%m-%dT%H:%M:%SZ)"
        expires_at="$(date -u -d "@$expiry" +%Y-%m-%dT%H:%M:%SZ)"
    fi
    STATUS_STATE="$state" STATUS_MESSAGE="$message" STATUS_INSTALLED_VERSION="$installed_version" \
    STATUS_LATEST_VERSION="$latest_version" STATUS_LAST_CHECK="$last_check" \
    STATUS_INSTALLED_BUILD="$installed_build" STATUS_LATEST_BUILD="$latest_build" \
    STATUS_BUILD_DATE="$build_date" STATUS_EXPIRES_AT="$expires_at" \
    STATUS_DAYS_REMAINING="$remaining" STATUS_UPDATED="$updated" \
    STATUS_AUTO_WINDOW="$AUTO_WINDOW_DAYS" python3 - "$STATUS_FILE" <<'PY'
import json, os, pathlib, sys, tempfile
path = pathlib.Path(sys.argv[1])
data = {
    "state": os.environ["STATUS_STATE"],
    "message": os.environ["STATUS_MESSAGE"],
    "installed_version": os.environ["STATUS_INSTALLED_VERSION"],
    "installed_build": int(os.environ["STATUS_INSTALLED_BUILD"] or 0),
    "build_date": os.environ["STATUS_BUILD_DATE"],
    "expires_at": os.environ["STATUS_EXPIRES_AT"],
    "days_remaining": int(os.environ["STATUS_DAYS_REMAINING"] or 0),
    "latest_version": os.environ["STATUS_LATEST_VERSION"],
    "latest_build": int(os.environ["STATUS_LATEST_BUILD"] or 0),
    "last_check": os.environ["STATUS_LAST_CHECK"],
    "updated": os.environ["STATUS_UPDATED"].lower() == "true",
    "auto_update": True,
    "auto_window_days": int(os.environ["STATUS_AUTO_WINDOW"]),
}
path.parent.mkdir(parents=True, exist_ok=True)
fd, tmp = tempfile.mkstemp(prefix=".soloist-update-", suffix=".json", dir=str(path.parent))
try:
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False, separators=(",", ":"))
        f.write("\n")
    os.chmod(tmp, 0o640)
    try:
        import grp
        os.chown(tmp, 0, grp.getgrnam("mupibox").gr_gid)
    except (KeyError, PermissionError):
        pass
    os.replace(tmp, path)
finally:
    try:
        os.unlink(tmp)
    except FileNotFoundError:
        pass
PY
}

version_of() {
    "$1" --version 2>&1 | head -n1
}

build_of() {
    local version="$1"
    if [[ "$version" =~ build[[:space:]]+([0-9]+) ]]; then
        printf '%s\n' "${BASH_REMATCH[1]}"
    else
        return 1
    fi
}

installed_version=""
installed_build=0
if [[ -x "$TARGET" ]]; then
    installed_version="$(version_of "$TARGET")"
    installed_build="$(build_of "$installed_version" || true)"
    if [[ ! "$installed_build" =~ ^[0-9]+$ ]] || (( installed_build <= 0 )); then
        json_status "failed" "Installierte Soloist-Version enthält keinen gültigen Build-Zeitstempel." "$installed_version" "" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" 0 0 false
        exit 1
    fi
fi

now="$(date -u +%s)"
if (( installed_build > 0 )); then
    expires=$((installed_build + LIFETIME_SECONDS))
    remaining=$(((expires - now) / 86400))
else
    remaining=0
fi

if [[ "$MODE" == "auto" ]] && (( installed_build >= MINIMUM_BUILD && remaining > AUTO_WINDOW_DAYS )); then
    json_status "waiting" "Automatische Aktualisierung beginnt $AUTO_WINDOW_DAYS Tage vor Ablauf." "$installed_version" "" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$installed_build" 0 false
    exit 0
fi

# Automatic maintenance should be invisible during normal listening. If
# Soloist is actively playing and there is still more than one day left,
# postpone until the next timer run instead of interrupting the user.
if [[ "$MODE" == "auto" ]] && (( remaining > 1 )) && systemctl is-active --quiet mupibox-soloist.service 2>/dev/null; then
    playback_json="$("$TARGET" ctl -w 127.0.0.1:9090 now --json 2>/dev/null || true)"
    if [[ -n "$playback_json" ]] && PLAYBACK_JSON="$playback_json" python3 - <<'PY'
import json, os, sys
try:
    state = json.loads(os.environ.get("PLAYBACK_JSON", "{}")).get("status", "")
except Exception:
    state = ""
sys.exit(0 if state in {"playing", "buffering"} else 1)
PY
    then
        json_status "deferred_playing" "Wiedergabe ist aktiv; das Update wird automatisch später erneut versucht." "$installed_version" "" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$installed_build" 0 false
        exit 0
    fi
fi

checked_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
latest_version=""
latest_build=0
on_unexpected_error() {
    local rc=$?
    trap - ERR
    json_status "failed" "Soloist-Aktualisierung ist unerwartet fehlgeschlagen (Exit $rc)." "$installed_version" "$latest_version" "$checked_at" "$installed_build" "$latest_build" false || true
    exit "$rc"
}
trap on_unexpected_error ERR

json_status "checking" "Neue Soloist-Version wird direkt bei Spotify geprüft." "$installed_version" "" "$checked_at" "$installed_build" 0 false

tmp="$(mktemp -d)"
cleanup() { rm -rf "$tmp"; }
trap cleanup EXIT

spotify_allowed || exit 0
curl -fL --retry 3 --connect-timeout 15 --max-time 180 "$URL" -o "$tmp/soloist.tar.gz"
member="$(tar -tzf "$tmp/soloist.tar.gz" | awk '$0 ~ /(^|\/)soloist$/ && !found {print; found=1}')"
if [[ -z "$member" ]]; then
    json_status "failed" "Spotify-Archiv enthält keine Soloist-Binary." "$installed_version" "" "$checked_at" "$installed_build" 0 false
    exit 1
fi
tar -C "$tmp" -xzf "$tmp/soloist.tar.gz" "$member"
downloaded="$tmp/$member"
chmod 0755 "$downloaded"

latest_version="$(version_of "$downloaded")"
if [[ "$latest_version" != *"(linux/aarch64)"* ]]; then
    json_status "failed" "Geladene Soloist-Binary ist nicht linux/aarch64." "$installed_version" "$latest_version" "$checked_at" "$installed_build" 0 false
    exit 1
fi
latest_build="$(build_of "$latest_version" || true)"
if [[ ! "$latest_build" =~ ^[0-9]+$ ]] || (( latest_build <= 0 )); then
    json_status "failed" "Geladene Soloist-Version enthält keinen gültigen Build-Zeitstempel." "$installed_version" "$latest_version" "$checked_at" "$installed_build" 0 false
    exit 1
fi

if (( installed_build > 0 && latest_build <= installed_build )); then
    if (( now >= installed_build + LIFETIME_SECONDS )); then
        json_status "failed" "Installierter Soloist-Build ist abgelaufen und Spotify bietet noch keinen neueren Build an." "$installed_version" "$latest_version" "$checked_at" "$installed_build" "$latest_build" false
        exit 1
    fi
    json_status "up_to_date" "Soloist ist aktuell." "$installed_version" "$latest_version" "$checked_at" "$installed_build" "$latest_build" false
    exit 0
fi

spotify_allowed || exit 0
json_status "updating" "Neue Soloist-Version wird installiert." "$installed_version" "$latest_version" "$checked_at" "$installed_build" "$latest_build" false

backup=""
if [[ -x "$TARGET" ]]; then
    backup="$tmp/soloist.previous"
    cp -a "$TARGET" "$backup"
fi

was_active=false
if systemctl is-active --quiet mupibox-soloist.service 2>/dev/null; then
    was_active=true
    systemctl stop mupibox-soloist.service
fi

install -d -m 0755 "$(dirname "$TARGET")"
install -m 0755 "$downloaded" "$TARGET.new"
mv -f "$TARGET.new" "$TARGET"

should_run=false
if [[ "$(cat "$STATE_DIR/playback-backend" 2>/dev/null || true)" == "soloist" && -s "$STATE_DIR/soloist-api-key" ]]; then
    should_run=true
fi

restart_failed=false
if [[ "$should_run" == true || "$was_active" == true ]]; then
    if ! systemctl restart mupibox-soloist.service; then
        restart_failed=true
    else
        sleep 2
        systemctl is-active --quiet mupibox-soloist.service || restart_failed=true
    fi
fi

if [[ "$restart_failed" == true ]]; then
    if [[ -n "$backup" && -x "$backup" ]]; then
        install -m 0755 "$backup" "$TARGET.new"
        mv -f "$TARGET.new" "$TARGET"
        if [[ "$should_run" == true || "$was_active" == true ]]; then
            systemctl restart mupibox-soloist.service || true
        fi
    fi
    json_status "failed" "Neue Soloist-Version startete nicht; vorherige Binary wurde wiederhergestellt." "$installed_version" "$latest_version" "$checked_at" "$installed_build" "$latest_build" false
    exit 1
fi

installed_version="$(version_of "$TARGET")"
installed_build="$(build_of "$installed_version")"
json_status "updated" "Soloist wurde automatisch aktualisiert." "$installed_version" "$latest_version" "$checked_at" "$installed_build" "$latest_build" true
