#!/usr/bin/env bash
# Fresh-install path for a clean DietPi system using a published release
# artifact instead of a private Git checkout (Phase 11 Alpha-distribution
# round). Reuses install-dietpi.sh's dependency list and directory/service
# setup approach; the one thing it cannot reuse is install-dietpi.sh's own
# "build from a checked-out Go module" step, since a release-artifact
# install has no Go toolchain and no checkout at all -- binaries are
# already built, inside the artifact.
#
# Download+verify here is deliberately a small, self-contained shell
# routine (mirroring install-go-librespot.sh's existing pattern) rather
# than delegating to cmd/mupibox-updater: at first-install time there is
# no mupibox-updater binary on the device yet to delegate to. Every
# *subsequent* update goes through the real engine (mupi-update / Admin ->
# System -> Updates), which is exactly where the shared logic lives.
set -euo pipefail

if [[ ${EUID:-$(id -u)} -ne 0 ]]; then
    echo "Run as root: sudo bash install-from-release.sh <artifact-url-or-path> <sha256>" >&2
    exit 1
fi

ARTIFACT_SOURCE="${1:?usage: install-from-release.sh <artifact-url-or-local-path> <sha256> [channel] [hardware-profile]}"
EXPECTED_SHA256="${2:?usage: install-from-release.sh <artifact-url-or-local-path> <sha256> [channel] [hardware-profile]}"
[[ "$EXPECTED_SHA256" =~ ^[0-9a-f]{64}$ ]] || { echo "A trusted SHA-256 checksum is required." >&2; exit 2; }
CHANNEL="${3:-development}"
HARDWARE_PROFILE="${4:-generic}"
case "$CHANNEL" in
    stable|alpha|test|development) ;;
    *) echo "Invalid channel '$CHANNEL'." >&2; exit 2 ;;
esac
case "$HARDWARE_PROFILE" in
    generic|waveshare-5-dsi|waveshare-4.3-dsi) ;;
    *) echo "Invalid hardware profile '$HARDWARE_PROFILE'." >&2; exit 2 ;;
esac

STATE_DIR="/var/lib/mupibox-ng/updates"
TARGET_VERSION=""
FINAL_REBOOT_REQUIRED=0
MIGRATION_STAGE="${MUPIBOX_MIGRATION_STAGE:-0}"
[[ "$MIGRATION_STAGE" == 0 || "$MIGRATION_STAGE" == 1 ]] || exit 2
BOOTSTRAP_DISPLAY_PID="${MUPIBOX_BOOTSTRAP_DISPLAY_PID:-}"
BOOTSTRAP_DIR="${MUPIBOX_BOOTSTRAP_DIR:-}"
GRAPHICAL_DISPLAY_ACTIVE=0
install -d -m 0755 "$STATE_DIR"

stop_bootstrap_display() {
    if [[ -n "$BOOTSTRAP_DISPLAY_PID" ]]; then
        kill -TERM "$BOOTSTRAP_DISPLAY_PID" >/dev/null 2>&1 || true
        wait "$BOOTSTRAP_DISPLAY_PID" 2>/dev/null || true
        BOOTSTRAP_DISPLAY_PID=""
    fi
    if [[ -n "$BOOTSTRAP_DIR" && "$BOOTSTRAP_DIR" == /tmp/* ]]; then
        rm -rf "$BOOTSTRAP_DIR" >/dev/null 2>&1 || true
        BOOTSTRAP_DIR=""
    fi
}

write_status() {
    local stage="$1" message="$2" state="${3:-running}" progress="${4:--1}"
    local target_line=""
    if [[ -n "$TARGET_VERSION" ]]; then
        target_line="  \"target_version\": \"$TARGET_VERSION\","
    fi
    cat >"$STATE_DIR/status.json.tmp" <<JSON
{
  "state": "$state",
  "stage": "$stage",
$target_line
  "channel": "$CHANNEL",
  "message": "$message",
  "progress": $progress
}
JSON
    mv "$STATE_DIR/status.json.tmp" "$STATE_DIR/status.json"
    chmod 0644 "$STATE_DIR/status.json"
    if [[ "$MIGRATION_STAGE" == 0 && "$GRAPHICAL_DISPLAY_ACTIVE" != "1" && -w /dev/tty1 ]]; then
        local shown_progress="$progress"
        [[ "$shown_progress" =~ ^[0-9]+$ ]] || shown_progress=0
        (( shown_progress < 0 )) && shown_progress=0
        (( shown_progress > 100 )) && shown_progress=100
        chvt 1 >/dev/null 2>&1 || true
        {
            printf '\033[2J\033[H\033[?25l'
            printf '\n\n          MuPiBox NG Installation\n'
            printf '          =======================\n\n'
            printf '          %s\n\n' "$message"
            printf '          Progress: %3d%%\n' "$shown_progress"
            if [[ "$state" == "failed" ]]; then
                printf '\n          Installation aborted. Details are available in the installation log.\n'
            elif [[ "$state" == "complete" ]]; then
                printf '\n          Installation complete.\n'
            else
                printf '\n          Please do not power off.\n'
            fi
        } >/dev/tty1 2>/dev/null || true
    fi
}

on_install_error() {
    local code=$?
    write_status "failed" "installation failed (exit $code)" "failed" 100 || true
    exit "$code"
}
trap on_install_error ERR

deb_arch="$(dpkg --print-architecture)"
if [[ "$deb_arch" != "arm64" ]]; then
    echo "MuPiBox-NG targets Raspberry Pi 3/4/5, 64-bit (arm64) only; this host reports '$deb_arch'." >&2
    exit 1
fi

if [[ -e /opt/mupibox-release/current || -L /opt/mupibox-release/current ]]; then
    echo "Existing MuPiBox installation found. Use the updater." >&2
    exit 1
fi
write_status "preparing" "preflight" "running" 25
echo "== 1/13 Preflight =="
if ! grep -qi dietpi /etc/os-release 2>/dev/null && ! grep -qi debian /etc/os-release 2>/dev/null; then
    echo "Warning: this does not look like DietPi/Debian. Continuing anyway (best effort)." >&2
fi
# Wi-Fi is managed through DietPi's own network stack (DietPi >= 10.7); keep the
# minimum in sync with scripts/dietpi-network-preflight.sh (the full check and
# the Wi-Fi country setup run from the extracted release below).
if [[ -f /boot/dietpi/.version ]]; then
    dietpi_core="$(sed -n 's/^G_DIETPI_VERSION_CORE=//p' /boot/dietpi/.version | head -n1)"
    dietpi_sub="$(sed -n 's/^G_DIETPI_VERSION_SUB=//p' /boot/dietpi/.version | head -n1)"
    if [[ ! "$dietpi_core" =~ ^[0-9]+$ || ! "$dietpi_sub" =~ ^[0-9]+$ ]] || (( 10#$dietpi_core < 10 || (10#$dietpi_core == 10 && 10#$dietpi_sub < 7) )); then
        echo "MuPiBox-NG requires DietPi 10.7 or newer (found ${dietpi_core:-?}.${dietpi_sub:-?}). Please run 'dietpi-update' first." >&2
        exit 1
    fi
fi
free_kb="$(df --output=avail -k / | tail -1)"
if [[ "$free_kb" -lt 1048576 ]]; then
    echo "Less than 1 GiB free on /. Free up space before installing." >&2
    exit 1
fi

write_status "preparing" "installing OS dependencies" "running" 30
echo "== 2/13 OS dependencies =="
export DEBIAN_FRONTEND=noninteractive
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
apt_get_retry update
# Kept in sync with install-dietpi.sh's package list, minus build-essential/
# pkg-config/git (no build happens here -- binaries are already in the
# artifact).
apt_get_retry install -y \
    ca-certificates curl iproute2 util-linux dbus libpam-systemd \
    mpv alsa-utils fbi ffmpeg cdparanoia v4l-utils wpasupplicant bluez libspa-0.2-bluetooth rfkill samba wsdd2 cifs-utils rclone fuse3 avahi-daemon libnss-mdns \
    qmlscene-qt6 qml6-module-qtquick qml6-module-qtquick-window qml6-module-qtqml \
    qml6-module-qtquick-controls qml6-module-qtquick-templates qml6-module-qt5compat-graphicaleffects \
    qt6-qpa-plugins libqt6opengl6 libgl1-mesa-dri libegl1 libgbm1 \
    fonts-dejavu-core fonts-terminus python3 python3-venv
if apt-cache show pi-bluetooth >/dev/null 2>&1; then
    apt_get_retry install -y pi-bluetooth
fi

# gpio-shutdown uses KEY_POWER, which DietPi's default masked systemd-logind
# otherwise never consumes. Keep physical MuPiHAT shutdown usable on direct
# installs as well as on automated DietPi images.
systemctl unmask systemd-logind.service >/dev/null 2>&1 || true
systemctl start systemd-logind.service >/dev/null 2>&1 || true

# Fresh Raspberry Pi 3/4 boxes default to the onboard 3.5 mm jack until the
# user selects another system sound card in Admin. Pi 5 has no analogue jack
# and is therefore deliberately excluded. Preserve any sound card the user
# already selected before installing MuPiBox.
if [[ -x /boot/dietpi/func/dietpi-set_hardware && -f /boot/dietpi/.hw_model && -f /boot/dietpi.txt ]]; then
    rpi_model="$(sed -n 's/^G_HW_MODEL=//p' /boot/dietpi/.hw_model | head -n1)"
    current_soundcard="$(sed -n 's/^CONFIG_SOUNDCARD=//p' /boot/dietpi.txt | head -n1 | tr -d "\"'")"
    if [[ "$rpi_model" =~ ^[0-9]+$ ]] && (( 10#$rpi_model > 0 && 10#$rpi_model < 10 && 10#$rpi_model != 5 )) &&
       [[ -z "$current_soundcard" || "$current_soundcard" == "none" ]]; then
        echo "MuPiBox: selecting Raspberry Pi 3.5 mm jack as the default system audio output."
        set +e
        /boot/dietpi/func/dietpi-set_hardware soundcard rpi-bcm2835-3.5mm
        soundcard_rc=$?
        set -e
        applied_soundcard="$(sed -n 's/^CONFIG_SOUNDCARD=//p' /boot/dietpi.txt | head -n1 | tr -d "\"'")"
        if [[ "$applied_soundcard" != "rpi-bcm2835-3.5mm" ]]; then
            echo "WARNING: DietPi could not configure the Raspberry Pi 3.5 mm output (exit $soundcard_rc)." >&2
        else
            FINAL_REBOOT_REQUIRED=1
        fi
    fi
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
EARLY_SPLASH_PID=""
# Keep tty1 available for the live text progress screen throughout a fresh
# install. A framebuffer splash here would hide the status updates below.

write_status "downloading" "acquiring release artifact" "running" 40
echo "== 3/13 Acquiring release artifact =="
ARTIFACT="$TMP/artifact.tar.gz"
if [[ "$ARTIFACT_SOURCE" == file://* ]]; then
    cp "${ARTIFACT_SOURCE#file://}" "$ARTIFACT"
elif [[ -f "$ARTIFACT_SOURCE" ]]; then
    cp "$ARTIFACT_SOURCE" "$ARTIFACT"
else
    [[ "$ARTIFACT_SOURCE" == https://* ]] || { echo "Only HTTPS or a local artifact is supported." >&2; exit 2; }
    curl --proto '=https' --proto-redir '=https' -fL --connect-timeout 20 --max-time 900 --retry 3 "$ARTIFACT_SOURCE" -o "$ARTIFACT"
fi

write_status "verifying" "verifying checksum" "running" 44
echo "== 4/13 Verifying checksum =="
actual_sha256="$(sha256sum "$ARTIFACT" | cut -d' ' -f1)"
if [[ "$actual_sha256" != "$EXPECTED_SHA256" ]]; then
    echo "Checksum mismatch: expected $EXPECTED_SHA256, got $actual_sha256 -- refusing to install." >&2
    exit 1
fi

write_status "staging" "extracting release" "running" 47
echo "== 5/13 Extracting =="
EXTRACT_DIR="$TMP/extracted"
mkdir -p "$EXTRACT_DIR"
# The checksum must originate from the verified official manifest. Even a
# correctly hashed archive must not escape its private staging directory.
python3 - "$ARTIFACT" "$EXTRACT_DIR" <<'PY_SAFE_RELEASE'
import os, sys, tarfile, shutil
from pathlib import Path
archive, dest = map(Path, sys.argv[1:])
assert dest.is_dir() and not dest.is_symlink() and not any(dest.iterdir())
root = None
seen = set()
total = 0
with tarfile.open(archive, "r|gz") as t:
    for m in t:
        parts = m.name.rstrip("/").split("/")
        if any(x in ("", ".", "..") or "\\" in x for x in parts):
            raise ValueError("Unsafe release path")
        if root is None:
            root = parts[0]
            if not root.startswith("mupibox-ng-"):
                raise ValueError("Unexpected release root")
        if parts[0] != root or tuple(parts) in seen:
            raise ValueError("Duplicate or mixed-root release member")
        seen.add(tuple(parts))
        total += m.size
        if len(seen) > 10000 or m.size < 0 or m.size > 256*1024*1024 or total > 1024*1024*1024:
            raise ValueError("Release expansion limit")
        target = dest.joinpath(*parts)
        if m.isdir():
            target.mkdir(parents=True, exist_ok=True)
        elif m.isfile() and len(parts)>1:
            target.parent.mkdir(parents=True, exist_ok=True)
            with target.open("xb") as f:
                shutil.copyfileobj(t.extractfile(m), f)
            target.chmod(m.mode & 0o755)
        else:
            raise ValueError("Unsupported release entry type")
if root is None or not (dest/root/"VERSION").is_file():
    raise ValueError("Missing release version")
for path, dirs, files in os.walk(dest):
    for name in dirs:
        (Path(path)/name).chmod(0o755)
PY_SAFE_RELEASE
PAYLOAD_DIR="$(find "$EXTRACT_DIR" -mindepth 1 -maxdepth 1 -type d | head -n1)"
if [[ -z "$PAYLOAD_DIR" || ! -f "$PAYLOAD_DIR/VERSION" ]]; then
    echo "Extracted artifact does not look like a MuPiBox-NG release (missing VERSION)." >&2
    exit 1
fi
VERSION="$(<"$PAYLOAD_DIR/VERSION")"
if [[ ! "$VERSION" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$ ]]; then
    echo "Unsafe release version '$VERSION'." >&2
    exit 1
fi
TARGET_VERSION="$VERSION"
write_status "staging" "release $VERSION verified and extracted" "running" 50
echo "Release version: $VERSION"

# shellcheck source=/dev/null
source "$PAYLOAD_DIR/scripts/dietpi-network-preflight.sh"
mupibox_require_dietpi_network || exit 1
if [[ "$MIGRATION_STAGE" == 1 ]]; then
    echo "Migration: preserving the current Wi-Fi country."
else
    mupibox_configure_wifi_country "${MUPIBOX_WIFI_COUNTRY:-}"
fi

# MuPiBox is an appliance UI, not a desktop session. Qt EGLFS requires the
# Raspberry Pi KMS/DRM stack, while tty1 must stay free of kernel/getty text.
bash "$PAYLOAD_DIR/scripts/configure-kms.sh"
if [[ "$HARDWARE_PROFILE" == "waveshare-5-dsi" ]]; then
    bash "$PAYLOAD_DIR/scripts/configure-waveshare-5-dsi.sh"
    FINAL_REBOOT_REQUIRED=1
elif [[ "$HARDWARE_PROFILE" == "waveshare-4.3-dsi" ]]; then
    bash "$PAYLOAD_DIR/scripts/configure-waveshare-4.3-dsi.sh"
    FINAL_REBOOT_REQUIRED=1
fi
bash "$PAYLOAD_DIR/scripts/configure-quiet-boot.sh"
if ! compgen -G '/sys/class/drm/card*-*' >/dev/null; then
    FINAL_REBOOT_REQUIRED=1
    echo "KMS/DRM is configured for the next boot; final reboot will activate the display stack."
fi

write_status "installing" "preparing persistent directories" "running" 55
echo "== 6/13 Persistent directories =="
if ! getent passwd mupibox >/dev/null; then
    useradd --system --home-dir /var/lib/mupibox-ng --shell /usr/sbin/nologin mupibox
fi
if ! getent group netdev >/dev/null; then
    groupadd --system netdev
fi
if ! getent group spi >/dev/null; then
    groupadd --system spi
fi
if ! getent group i2c >/dev/null; then
    groupadd --system i2c
fi
for group in audio video render input tty dialout netdev bluetooth gpio spi i2c cdrom; do
    if getent group "$group" >/dev/null; then
        usermod -a -G "$group" mupibox
    fi
done
if [[ -f "$PAYLOAD_DIR/deploy/91-mupibox-rc522-spi.rules" ]]; then
    install -D -m 0644 "$PAYLOAD_DIR/deploy/91-mupibox-rc522-spi.rules" /etc/udev/rules.d/91-mupibox-rc522-spi.rules
    udevadm control --reload-rules >/dev/null 2>&1 || true
fi
if [[ -f "$PAYLOAD_DIR/deploy/69-mupibox-bt-input.rules" ]]; then
    install -D -m 0644 "$PAYLOAD_DIR/deploy/69-mupibox-bt-input.rules" /etc/udev/rules.d/69-mupibox-bt-input.rules
    rm -f /etc/udev/rules.d/93-mupibox-bt-input.rules   # 1.2.0 test builds: had no effect
    udevadm control --reload-rules >/dev/null 2>&1 || true
    udevadm trigger --subsystem-match=input >/dev/null 2>&1 || true
fi
if [[ -f "$PAYLOAD_DIR/deploy/dhclient-additional" && -d /etc/dhcp ]]; then
    install -D -m 0644 "$PAYLOAD_DIR/deploy/dhclient-additional" /etc/dhcp/dhclient-enter-hooks.d/zz-mupibox-additional
fi
if [[ -f "$PAYLOAD_DIR/deploy/92-mupibox-pn532-i2c.rules" ]]; then
    install -D -m 0644 "$PAYLOAD_DIR/deploy/92-mupibox-pn532-i2c.rules" /etc/udev/rules.d/92-mupibox-pn532-i2c.rules
    install -d -m 0755 /etc/modules-load.d
    echo i2c-dev > /etc/modules-load.d/mupibox-pn532-i2c.conf
    modprobe i2c-dev >/dev/null 2>&1 || true
    udevadm control --reload-rules >/dev/null 2>&1 || true
    udevadm trigger --subsystem-match=i2c-dev >/dev/null 2>&1 || true
fi
install -d -m 0755 -o mupibox -g mupibox /usr/local/lib/mupibox-ng /srv/mupibox/music
install -d -m 0775 -o mupibox -g mupibox /srv/mupibox/CommunityApps
install -d -m 0775 -o mupibox -g mupibox /srv/mupibox/music/Fotos
install -d -m 0775 -o mupibox -g mupibox /srv/mupibox/coloringpages /srv/mupibox/sounds /srv/mupibox/screencast
if [[ -d "$PAYLOAD_DIR/system-sounds" ]]; then
    find "$PAYLOAD_DIR/system-sounds" -maxdepth 1 -type f \( -iname '*.wav' -o -iname '*.mp3' -o -iname '*.ogg' -o -iname '*.flac' \) \
        -exec install -m 0664 -o mupibox -g mupibox {} /srv/mupibox/sounds/ \;
fi
install -d -m 0770 -o root -g mupibox /var/lib/mupibox-ng/mounts/nas
install -d -m 0750 -o root -g mupibox /etc/mupibox-ng
install -d -m 0750 -o mupibox -g mupibox /var/lib/mupibox-ng /var/lib/mupibox-ng/backups
install -d -m 0770 -o mupibox -g mupibox /var/lib/mupibox-ng/updates
mupibox_remove_legacy_wifi_state

write_status "installing" "activating release layout" "running" 60
echo "== 7/13 Users/permissions (release layout) =="
RELEASE_ROOT="/opt/mupibox-release"
install -d -m 0755 -o root -g root "$RELEASE_ROOT/releases" "$RELEASE_ROOT/staging"
RELEASE_DIR="$RELEASE_ROOT/releases/$VERSION"
if [[ -e "$RELEASE_DIR" || -L "$RELEASE_DIR" || -e "$RELEASE_ROOT/current" || -L "$RELEASE_ROOT/current" ]]; then
    echo "Existing release layout found; use the supported updater instead of the fresh installer." >&2
    exit 1
fi
mkdir -p "$(dirname "$RELEASE_DIR")"
mv "$PAYLOAD_DIR" "$RELEASE_DIR"
ln -sfn "$RELEASE_DIR" "$RELEASE_ROOT/current.tmp"
mv -T "$RELEASE_ROOT/current.tmp" "$RELEASE_ROOT/current"
# Configure the lightweight NG SSH login on fresh DietPi installations.
if [[ "$MIGRATION_STAGE" == 0 && -f "$RELEASE_DIR/scripts/install-shell-profile.sh" ]]; then
    bash "$RELEASE_DIR/scripts/install-shell-profile.sh"
fi
bash "$RELEASE_DIR/scripts/sync-coloring-pages.sh" "$RELEASE_DIR"
if [ -f "$RELEASE_DIR/scripts/install-wpa-guard.sh" ]; then
    bash "$RELEASE_DIR/scripts/install-wpa-guard.sh" install || echo "WARNING: WLAN roaming guard installation failed" >&2
fi

write_status "installing" "installing system services" "running" 65
echo "== 8/13 systemd services =="
install -m 0755 "$RELEASE_DIR/bin/mupibox" /usr/local/lib/mupibox-ng/mupibox
install -m 0755 "$RELEASE_DIR/bin/mupibox-system-agent" /usr/local/lib/mupibox-ng/mupibox-system-agent
install -m 0755 "$RELEASE_DIR/scripts/wait-ui-ready.sh" /usr/local/lib/mupibox-ng/wait-ui-ready.sh
install -m 0755 "$RELEASE_DIR/scripts/wait-drm-ready.sh" /usr/local/lib/mupibox-ng/wait-drm-ready.sh
install -m 0755 "$RELEASE_DIR/scripts/mupibox-prefetch.py" /usr/local/lib/mupibox-ng/mupibox-prefetch
install -m 0755 "$RELEASE_DIR/scripts/boot-acceptance.sh" /usr/local/bin/mupibox-boot-acceptance
install -m 0755 "$RELEASE_DIR/bin/mupibox-updater" /usr/local/lib/mupibox-ng/mupibox-updater
install -m 0755 "$RELEASE_DIR/bin/mupi-update" /usr/local/lib/mupibox-ng/mupi-update
ln -sf /opt/mupibox-release/current/bin/mupi-update /usr/local/bin/mupi-update
install -m 0755 "$RELEASE_DIR/scripts/run-artifact-update.sh" /usr/local/lib/mupibox-ng/run-artifact-update.sh
install -d -m 0755 /usr/local/share/mupibox-ng/ui/assets
cp -r "$RELEASE_DIR/ui/qtquick/"* /usr/local/share/mupibox-ng/ui/
install -d -m 0755 /etc/systemd/system
install -d -m 0755 /etc/systemd/logind.conf.d
for unit in "$RELEASE_DIR"/deploy/*.service "$RELEASE_DIR"/deploy/*.socket "$RELEASE_DIR"/deploy/*.timer; do
    [[ -f "$unit" ]] && install -m 0644 "$unit" /etc/systemd/system/
done
install -m 0644 "$RELEASE_DIR/deploy/mupibox-artifact-update@.service" /etc/systemd/system/ 2>/dev/null || true
if [[ -f "$RELEASE_DIR/deploy/mupibox-samba-after-ui.conf" ]]; then
    install -d -m 0755 /etc/systemd/system/smbd.service.d /etc/systemd/system/nmbd.service.d
    install -m 0644 "$RELEASE_DIR/deploy/mupibox-samba-after-ui.conf" /etc/systemd/system/smbd.service.d/80-mupibox-after-ui.conf
    install -m 0644 "$RELEASE_DIR/deploy/mupibox-samba-after-ui.conf" /etc/systemd/system/nmbd.service.d/80-mupibox-after-ui.conf
fi
if [[ -f "$RELEASE_DIR/deploy/mupibox-wsdd2-after-ui.conf" ]] && command -v wsdd2 >/dev/null 2>&1; then
    install -d -m 0755 /etc/systemd/system/wsdd2.service.d
    install -m 0644 "$RELEASE_DIR/deploy/mupibox-wsdd2-after-ui.conf" /etc/systemd/system/wsdd2.service.d/80-mupibox-after-ui.conf
fi
if [[ -f "$RELEASE_DIR/deploy/mupibox-eeprom-after-ui.conf" ]]; then
    install -d -m 0755 /etc/systemd/system/rpi-eeprom-update.service.d
    install -m 0644 "$RELEASE_DIR/deploy/mupibox-eeprom-after-ui.conf" /etc/systemd/system/rpi-eeprom-update.service.d/80-mupibox-after-ui.conf
install -m 0644 "$RELEASE_DIR/deploy/mupibox-eeprom-check.timer" /etc/systemd/system/mupibox-eeprom-check.timer
fi
if [[ -f "$RELEASE_DIR/deploy/mupibox-bluetooth-after-ui.conf" ]]; then
    install -d -m 0755 /etc/systemd/system/bluetooth.service.d
    install -m 0644 "$RELEASE_DIR/deploy/mupibox-bluetooth-after-ui.conf" /etc/systemd/system/bluetooth.service.d/80-mupibox-after-ui.conf
fi
systemctl daemon-reload
bash "$RELEASE_DIR/scripts/configure-eeprom-check-timer.sh"

# Samba and Windows discovery are optional. Debian may auto-enable them when
# the packages are installed, so keep all three services out of the boot path
# until MuPiBox has an explicitly managed Samba configuration.
if ! grep -q '^# Managed by MuPiBox-NG' /etc/samba/smb.conf 2>/dev/null; then
    systemctl disable --now smbd.service nmbd.service wsdd2.service 2>/dev/null || true
fi

# Do not start Qt during the fragile DietPi bootstrap. At this point the
# release, Qt runtime, users/groups and systemd unit are all installed, so we
# can safely hand the remaining installation progress to the dedicated
# full-screen display. If it cannot stay active, the English tty1 progress
# remains the fallback.
cat >"$STATE_DIR/display-meta.json" <<JSON
{"theme":"${MUPIBOX_THEME:-modern-dark}","language":"${MUPIBOX_LANGUAGE:-en}","mode":"install"}
JSON
chmod 0644 "$STATE_DIR/display-meta.json"

if [[ "$MIGRATION_STAGE" == 1 ]]; then
    echo "Migration: leaving graphical services stopped until data import."
elif systemctl start mupibox-update-display.service >/dev/null 2>&1; then
    sleep 1
    if systemctl is-active --quiet mupibox-update-display.service; then
        GRAPHICAL_DISPLAY_ACTIVE=1
        echo "Graphical MuPiBox install display active."
    else
        echo "WARNING: graphical install display exited; continuing with tty1 progress." >&2
    fi
else
    echo "WARNING: graphical install display could not be started; continuing with tty1 progress." >&2
fi

write_status "migrating" "initializing configuration" "running" 72
echo "== 9/13 Database/config initialization =="
if [[ ! -e /etc/mupibox-ng/config.json ]]; then
    install -m 0640 -o root -g mupibox "$RELEASE_DIR/deploy/config.example.json" /etc/mupibox-ng/config.json
fi

write_status "installing" "installing optional runtime dependencies" "running" 74
echo "== 10/13 Runtime dependencies (Piper/go-librespot, best-effort) =="
write_status "installing" "installing Piper speech engine" "running" 76
bash "$RELEASE_DIR/scripts/install-piper-engine.sh" || echo "WARNING: Piper install failed; TTS will be unavailable until re-run." >&2
write_status "installing" "installing speech voices" "running" 80
bash "$RELEASE_DIR/scripts/install-tts-voices.sh" --mandatory-only || echo "WARNING: one or more mandatory TTS voices could not be installed; re-run install-tts-voices.sh --mandatory-only later." >&2
write_status "installing" "installing Spotify runtime" "running" 84
bash "$RELEASE_DIR/scripts/install-soloist.sh" || echo "WARNING: Spotify Soloist install failed; Spotify playback will be unavailable until re-run." >&2
write_status "installing" "installing Spotify metadata helper" "running" 87
bash "$RELEASE_DIR/scripts/install-go-librespot.sh" || echo "WARNING: go-librespot install failed; Spotify track lists fall back to the Web API." >&2
write_status "installing" "installing Sendspin player" "running" 88
bash "$RELEASE_DIR/scripts/install-sendspin-player.sh" || echo "WARNING: Sendspin player install failed; Music Assistant local playback will remain unavailable." >&2

# Runtime dependency setup may initialize/update the SQLite database as root
# (for example while synchronizing TTS voices). The service itself runs as the
# unprivileged mupibox user, so normalize ownership after all root-side setup.
chown -R mupibox:mupibox /var/lib/mupibox-ng

if [[ "$MIGRATION_STAGE" == 1 ]]; then
    write_status "migrating" "installation staged; awaiting Classic import" "running" 90
    echo "NG installation staged. The migration script owns service activation and reboot."
    exit 0
fi

write_status "restarting" "starting MuPiBox services" "running" 90
echo "== 11/13 Starting services =="
systemctl enable --now mupibox-web-port80.socket >/dev/null 2>&1 || echo "WARNING: public library on port 80 unavailable" >&2
systemctl enable mupibox-ui.service >/dev/null 2>&1 || true
systemctl enable --now mupibox-ui-watchdog.timer >/dev/null 2>&1 || true
systemctl enable mupibox-splash.service >/dev/null 2>&1 || true
systemctl enable mupibox-sendspin.service >/dev/null 2>&1 || true
systemctl enable --now mupibox-system-agent.service mupibox-ng.service 2>/dev/null || true
if [[ -f /etc/systemd/system/mupibox-shutdown-sound.service ]]; then
    systemctl enable --now mupibox-shutdown-sound.service >/dev/null 2>&1 || true
fi
# mupibox-prefetch*.service are shipped but intentionally NOT enabled: measured
# on Pi 4 they gave no net boot gain (SD bandwidth is already saturated).

write_status "health_check" "checking MuPiBox health" "running" 95
echo "== 12/13 Health check =="
sleep 2
if curl -fsS http://127.0.0.1:8090/api/health >/dev/null 2>&1; then
    echo "mupibox-ng is healthy."
else
    echo "WARNING: health check failed -- check 'systemctl status mupibox-ng' and 'journalctl -u mupibox-ng'." >&2
fi

echo "== 13/13 Next steps =="
write_status "complete" "installation complete" "complete" 100
sleep 1
trap - ERR
echo "Channel: $CHANNEL, version: $VERSION"
echo "Admin UI: http://$(hostname -I 2>/dev/null | awk '{print $1}'):8090/"
if [[ "$FINAL_REBOOT_REQUIRED" -eq 1 ]]; then
    echo "Rebooting now to activate pending Raspberry Pi hardware settings and the clean appliance boot."
    sync
    systemctl reboot --force --no-wall || /sbin/reboot -f
    exit 0
fi
stop_bootstrap_display
systemctl stop mupibox-update-display.service >/dev/null 2>&1 || true
if [[ -n "$EARLY_SPLASH_PID" ]]; then
    kill "$EARLY_SPLASH_PID" >/dev/null 2>&1 || true
    wait "$EARLY_SPLASH_PID" 2>/dev/null || true
    EARLY_SPLASH_PID=""
fi
systemctl start mupibox-ui.service
echo "Installation complete. Add music under /srv/mupibox/music, then continue setup in the Admin UI."