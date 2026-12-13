#!/usr/bin/env bash
# Public MuPiBox bootstrap for a clean DietPi/Debian ARM64 installation.
# Usage:
#   curl -fsSL https://releases.mupibox.de/installer/install.sh | sudo bash -s -- [auto|stable|alpha|test|development] [generic|waveshare-5-dsi|waveshare-4.3-dsi]
#
# Trust chain:
#   HTTPS bootstrap -> embedded Ed25519 public key -> signed channel manifest
#   -> artifact SHA256 -> installer from the verified artifact.
set -euo pipefail

BASE_URL="${MUPIBOX_RELEASE_BASE:-https://releases.mupibox.de}"
CHANNEL="${1:-auto}"
HARDWARE_PROFILE="${2:-generic}"
STATE_DIR="/var/lib/mupibox-ng/updates"
INSTALL_LOG="/var/lib/mupibox-ng/install.log"

if [[ ${EUID:-$(id -u)} -ne 0 ]]; then
    echo "Run as root (for example: curl ... | sudo bash)." >&2
    exit 1
fi
case "$CHANNEL" in
    auto|stable|alpha|test|development) ;;
    *) echo "Invalid channel '$CHANNEL' (use auto, stable, alpha, test or development)." >&2; exit 2 ;;
esac
case "$HARDWARE_PROFILE" in
    generic|waveshare-5-dsi|waveshare-4.3-dsi) ;;
    *) echo "Invalid hardware profile '$HARDWARE_PROFILE' (use generic, waveshare-5-dsi or waveshare-4.3-dsi)." >&2; exit 2 ;;
esac
if [[ "$(dpkg --print-architecture 2>/dev/null || true)" != "arm64" ]]; then
    echo "MuPiBox requires a 64-bit ARM (arm64) DietPi/Debian installation." >&2
    exit 2
fi

# DietPi commonly keeps /var/log in RAM. Keep the complete first-install log
# below /var/lib so it survives a reboot or power loss and can be diagnosed
# even when installation stopped before the MuPiBox services were installed.
if [[ "${MUPIBOX_INSTALL_LOG_ACTIVE:-0}" != "1" ]]; then
    install -d -m 0755 /var/lib/mupibox-ng
    export MUPIBOX_INSTALL_LOG_ACTIVE=1
    exec > >(tee -a "$INSTALL_LOG") 2>&1
fi

apt_get_retry() {
    local attempt max_attempts=4
    for attempt in $(seq 1 "$max_attempts"); do
        if apt-get -o Acquire::Retries=5 -o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30 "$@"; then
            return 0
        fi
        if (( attempt == max_attempts )); then
            echo "ERROR: apt-get $* failed after $max_attempts attempts." >&2
            return 1
        fi
        echo "WARNING: apt-get $* failed (attempt $attempt/$max_attempts); retrying in $((attempt * 3))s..." >&2
        sleep "$((attempt * 3))"
    done
}

tty_notice() {
    local line1="$1" line2="${2:-}"
    [[ -w /dev/tty1 ]] || return 0
    chvt 1 >/dev/null 2>&1 || true
    {
        printf '\033[2J\033[H\033[?25l'
        printf '\n\n          MuPiBox NG Installation\n'
        printf '          =======================\n\n'
        printf '          %s\n' "$line1"
        [[ -n "$line2" ]] && printf '\n          %s\n' "$line2"
        printf '\n\n          Please do not power off.\n'
    } >/dev/tty1 2>/dev/null || true
}

write_bootstrap_status() {
    local stage="$1" message="$2" progress="$3"
    install -d -m 0755 "$STATE_DIR"
    cat >"$STATE_DIR/status.json.tmp" <<JSON
{
  "state": "running",
  "stage": "$stage",
  "channel": "$CHANNEL",
  "message": "$message",
  "progress": $progress
}
JSON
    mv "$STATE_DIR/status.json.tmp" "$STATE_DIR/status.json"
    chmod 0644 "$STATE_DIR/status.json"
    tty_notice "$message" "$progress % complete"
}

https_clock_check() {
    curl -fsSI --max-time 6 "$BASE_URL/" >/dev/null 2>&1
}

ensure_trusted_clock() {
    tty_notice "Checking system time ..." "Correct system time is required for secure downloads."
    write_bootstrap_status "preparing" "Synchronizing system time" 2

    # First give the normal OS time synchronisation a chance. DietPi images ship
    # with NTP enabled, but a fresh Pi without RTC can still boot with a stale
    # clock before the network is fully ready.
    if command -v timedatectl >/dev/null 2>&1; then
        timedatectl set-ntp true >/dev/null 2>&1 || true
    fi
    if command -v systemctl >/dev/null 2>&1; then
        systemctl restart systemd-timesyncd.service >/dev/null 2>&1 || true
    fi

    if https_clock_check; then
        return 0
    fi

    local _
    for _ in $(seq 1 20); do
        sleep 1
        https_clock_check && return 0
    done

    # NTP can be blocked or unavailable. As a last-resort clock bootstrap, use
    # only the unauthenticated HTTP Date header from our release host. No code
    # or manifest is ever accepted over HTTP: after setting the clock, HTTPS
    # certificate validation is retried and the release still needs its signed
    # manifest and SHA256 verification.
    local server_date=""
    server_date="$(curl -fsSI --max-time 6 http://releases.mupibox.de/ 2>/dev/null | sed -n 's/^[Dd]ate:[[:space:]]*//p' | tr -d '\r' | head -n1 || true)"
    if [[ -n "$server_date" ]]; then
        date -u -s "$server_date" >/dev/null 2>&1 || true
    fi

    if ! https_clock_check; then
        tty_notice "Secure connection could not be established." "Check the network and system time; installation was not continued insecurely."
        echo "MuPiBox could not establish a certificate-valid HTTPS connection after NTP/time recovery." >&2
        echo "Current time: $(date -Is 2>/dev/null || date)" >&2
        exit 3
    fi
}

on_bootstrap_error() {
    local code=$?
    trap - ERR
    write_bootstrap_status "failed" "Installation aborted (error $code)" 100 || true
    tty_notice "Installation aborted." "Error code $code - details are available in the terminal and installation log."
    exit "$code"
}
trap on_bootstrap_error ERR

tty_notice "Preparing installation ..." "Initializing system time and display."
install -d -m 0755 "$STATE_DIR"
write_bootstrap_status "preparing" "Preparing installation" 1

# curl is necessarily present when this script was piped from the documented
# command. Keep this fallback for DietPi custom-script and local-file launches.
if ! command -v curl >/dev/null || ! command -v openssl >/dev/null || ! command -v tar >/dev/null; then
    export DEBIAN_FRONTEND=noninteractive
    apt_get_retry update
    apt_get_retry install -y ca-certificates curl openssl tar
fi

ensure_trusted_clock

TMP="$(mktemp -d)"
CHANNEL_JSON="$TMP/channel.json"
CHANNEL_SIG="$TMP/channel.json.sig"
PUBLIC_KEY="$TMP/release-signing-public.pem"
ARTIFACT="$TMP/release.tar.gz"
INSTALLER="$TMP/install-from-release.sh"

cat >"$PUBLIC_KEY" <<'EOF'
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEAbAIFmKxqb+7U550Im5XrDvz7gDobK3j0Q9ITJKHM/gA=
-----END PUBLIC KEY-----
EOF

# DietPi first-run still owns the console here. Do not start Qt/EGLFS yet:
# on some fresh Raspberry Pi installs this can blank tty1 or terminate the
# first-run path. Keep a branded text progress screen visible until the normal
# MuPiBox UI takes over after installation.
write_bootstrap_status "preparing" "Preparing MuPiBox installer" 4
write_bootstrap_status "preparing" "Starting MuPiBox installation" 7
write_bootstrap_status "preparing" "Resolving release" 10

resolve_channel() {
    local candidate="$1"
    local candidate_json="$TMP/channel-$candidate.json"
    local candidate_sig="$TMP/channel-$candidate.json.sig"

    if ! curl -fsSL --retry 3 "$BASE_URL/channels/$candidate.json" -o "$candidate_json"; then
        return 1
    fi
    if ! curl -fsSL --retry 3 "$BASE_URL/channels/$candidate.json.sig" -o "$candidate_sig"; then
        echo "Channel '$candidate' exists but its signature is unavailable." >&2
        exit 3
    fi
    if ! openssl pkeyutl -verify -pubin -inkey "$PUBLIC_KEY" -rawin -in "$candidate_json" -sigfile "$candidate_sig" >/dev/null 2>&1; then
        write_bootstrap_status "failed" "Release signature verification failed" 100
        echo "Release manifest signature verification failed for '$candidate'; refusing installation." >&2
        exit 3
    fi

    # A signed channel document may intentionally contain null while that
    # maturity level has no published release yet. Presence/signature alone
    # must never make Auto stop there.
    candidate_artifact_url="$(sed -n 's/^[[:space:]]*"artifact_url":[[:space:]]*"\([^"]*\)".*/\1/p' "$candidate_json" | head -n1)"
    candidate_sha256="$(sed -n 's/^[[:space:]]*"sha256":[[:space:]]*"\([0-9A-Fa-f]*\)".*/\1/p' "$candidate_json" | head -n1)"
    candidate_version="$(sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' "$candidate_json" | head -n1)"
    if [[ "$candidate_artifact_url" != https://releases.mupibox.de/releases/* ||
          ! "$candidate_sha256" =~ ^[0-9A-Fa-f]{64}$ ||
          -z "$candidate_version" ]]; then
        return 1
    fi

    cp "$candidate_json" "$CHANNEL_JSON"
    cp "$candidate_sig" "$CHANNEL_SIG"
    CHANNEL="$candidate"
    return 0
}

if [[ "$CHANNEL" == "auto" ]]; then
    echo "MuPiBox: selecting highest available release (Stable > Alpha > Test > Development)..."
    selected=""
    for candidate in stable alpha test development; do
        if resolve_channel "$candidate"; then
            selected="$candidate"
            break
        fi
    done
    if [[ -z "$selected" ]]; then
        write_bootstrap_status "failed" "No release published" 100
        echo "No MuPiBox release is currently published on any supported channel." >&2
        exit 3
    fi
    echo "MuPiBox: Auto selected $CHANNEL."
else
    echo "MuPiBox: resolving $CHANNEL release..."
    if ! resolve_channel "$CHANNEL"; then
        write_bootstrap_status "failed" "No release published" 100
        echo "No MuPiBox release is currently published on channel '$CHANNEL'." >&2
        exit 3
    fi
fi

# Parse only after the signed bytes have been verified.
ARTIFACT_URL="$(sed -n 's/^[[:space:]]*"artifact_url":[[:space:]]*"\([^"]*\)".*/\1/p' "$CHANNEL_JSON" | head -n1)"
SHA256="$(sed -n 's/^[[:space:]]*"sha256":[[:space:]]*"\([0-9A-Fa-f]*\)".*/\1/p' "$CHANNEL_JSON" | head -n1)"
VERSION="$(sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' "$CHANNEL_JSON" | head -n1)"

[[ "$ARTIFACT_URL" == https://releases.mupibox.de/releases/* ]] || {
    write_bootstrap_status "failed" "No valid release published" 100
    echo "No valid MuPiBox artifact is published on channel '$CHANNEL'." >&2
    exit 3
}
[[ "$SHA256" =~ ^[0-9A-Fa-f]{64}$ ]] || {
    write_bootstrap_status "failed" "Invalid release checksum" 100
    echo "Published release has no valid SHA256; refusing installation." >&2
    exit 3
}

write_bootstrap_status "downloading" "Downloading MuPiBox $VERSION" 14
echo "MuPiBox: downloading ${VERSION:-release}..."
curl -fL --retry 3 "$ARTIFACT_URL" -o "$ARTIFACT"

write_bootstrap_status "verifying" "Verifying release" 20
ACTUAL_SHA256="$(sha256sum "$ARTIFACT" | awk '{print $1}')"
if [[ "${ACTUAL_SHA256,,}" != "${SHA256,,}" ]]; then
    write_bootstrap_status "failed" "Release checksum is invalid" 100
    echo "Release checksum verification failed; refusing installation." >&2
    exit 3
fi

# The installer itself comes from the verified artifact, not from a second
# unauthenticated download path.
INSTALLER_MEMBER="$(tar -tzf "$ARTIFACT" | awk '/\/scripts\/install-from-release\.sh$/ {print; exit}')"
[[ -n "$INSTALLER_MEMBER" ]] || {
    write_bootstrap_status "failed" "Release does not contain an installer" 100
    echo "Verified release does not contain install-from-release.sh." >&2
    exit 3
}
tar -xOzf "$ARTIFACT" "$INSTALLER_MEMBER" >"$INSTALLER"
chmod 0700 "$INSTALLER"

write_bootstrap_status "staging" "Installing verified release" 23
echo "MuPiBox: installing ${VERSION:-release} from $CHANNEL (hardware: $HARDWARE_PROFILE)..."

# The verified release installer is idempotent. Retry exit code 100, which is
# apt/dpkg's standard failure code and most often means a transient mirror or
# network download error on a fresh box. This also protects older immutable
# release artifacts which predate apt_get_retry() inside install-from-release.
installer_attempt=1
while true; do
    if "$INSTALLER" "$ARTIFACT" "$SHA256" "$CHANNEL" "$HARDWARE_PROFILE"; then
        exit 0
    else
        installer_rc=$?
    fi
    if [[ "$installer_rc" -ne 100 || "$installer_attempt" -ge 3 ]]; then
        exit "$installer_rc"
    fi
    echo "WARNING: release installer returned apt/dpkg error 100 (attempt $installer_attempt/3); retrying..." >&2
    write_bootstrap_status "staging" "Retrying package download" 23
    sleep "$((installer_attempt * 5))"
    installer_attempt=$((installer_attempt + 1))
done
