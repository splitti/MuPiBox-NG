#!/usr/bin/env bash
# Synchronize release-owned systemd units/drop-ins after activating a release.
set -euo pipefail

if [[ ${EUID:-$(id -u)} -ne 0 ]]; then
    echo "Run as root." >&2
    exit 1
fi

ROOT="${1:-/opt/mupibox-release/current}"
[[ -d "$ROOT/deploy" ]] || { echo "Missing release deploy directory: $ROOT/deploy" >&2; exit 1; }

# MODE:
#   (empty)           terminal updater and deploy: restart what the sync needs.
#   --reboot-pending  Admin update engine before its confirmation reboot: host
#                     preparation only; no restarts, no dependency sync (boot
#                     confirmation triggers that after the reboot).
#   --post-boot       after a confirmed Admin update (also the bridge for boxes
#                     whose older updater did not run this script): host
#                     preparation and dependency sync; restart a service only
#                     when a change here requires it.
MODE="${2:-}"
case "$MODE" in
    ""|--reboot-pending|--post-boot) ;;
    *) echo "Unknown mode: $MODE" >&2; exit 1 ;;
esac
echo "MuPiBox: runtime sync ${MODE:-(terminal)} for $ROOT"

# Keep the SSH console installed after every signed release update, including
# the post-boot sync and the recovery bridge from older updater versions.
# This never starts services or polls the network.
if [[ -f "$ROOT/scripts/install-shell-profile.sh" ]]; then
    bash "$ROOT/scripts/install-shell-profile.sh"
fi

# Install before the confirmation reboot as well as after it. The standalone
# wrapper remains usable even if an older release is restored.
if [[ -f "$ROOT/scripts/install-wpa-guard.sh" ]]; then
    bash "$ROOT/scripts/install-wpa-guard.sh" install || echo "WARNING: WLAN roaming guard installation failed" >&2
fi

# systemctl enable reloads all units in PID 1 (up to 1.4 s on a Pi 4); only
# enable what is not enabled yet.
ensure_enabled() {
    local unit="$1" now="${2:-}"
    [[ -f "/etc/systemd/system/$unit" ]] || return 0
    if [[ "$(systemctl is-enabled "$unit" 2>/dev/null || true)" != "enabled" ]]; then
        echo "MuPiBox: enabling $unit"
        systemctl enable $now "$unit" >/dev/null 2>&1 || true
    elif [[ -n "$now" ]]; then
        systemctl is-active --quiet "$unit" || systemctl start "$unit" >/dev/null 2>&1 || true
    fi
}

# The former DietPi Dashboard compatibility proxy was owned by MuPiBox,
# not by DietPi. Retire only our proxy unit on upgrade; never uninstall a
# Dashboard that an administrator installed separately.
legacy_dashboard_proxy=/etc/systemd/system/mupibox-dietpi-http-proxy.service
if [[ -f "$legacy_dashboard_proxy" ]]; then
    systemctl disable --now mupibox-dietpi-http-proxy.service >/dev/null 2>&1 || true
    rm -f "$legacy_dashboard_proxy"
    echo "MuPiBox: removed obsolete DietPi Dashboard compatibility proxy."
    systemctl daemon-reload
fi

# Install a file only when it differs, so an unchanged release causes no
# daemon-reload. Never truncate the live unit: post-boot sync runs AFTER the
# update has been confirmed, so failure here would otherwise strand the box
# without rollback. Copy to a unique sibling, verify and atomically rename.
units_changed=0
install_if_changed() {
    local src="$1" dest="$2" tmp
    if [[ ! -s "$src" ]]; then
        echo "ERROR: refusing to install empty/missing runtime file: $src" >&2
        return 1
    fi
    case "$dest" in
        *.service|*.timer|*.socket)
            if ! grep -q '^\[Unit\]' "$src"; then
                echo "ERROR: refusing invalid systemd unit without [Unit]: $src" >&2
                return 1
            fi ;;
    esac
    if ! cmp -s "$src" "$dest"; then
        tmp="$(mktemp "${dest}.tmp.XXXXXXXX")" || return 1
        if ! install -m 0644 "$src" "$tmp" || ! cmp -s "$src" "$tmp"; then
            echo "ERROR: runtime file copy failed or verification mismatch: $src" >&2
            rm -f -- "$tmp"
            return 1
        fi
        # Persist the full contents before the new inode becomes visible.
        if ! sync -f "$tmp"; then
            rm -f -- "$tmp"
            return 1
        fi
        if ! mv -f -- "$tmp" "$dest"; then
            rm -f -- "$tmp"
            return 1
        fi
        units_changed=1
    fi
}

# Keep the unprivileged appliance user in the device-access groups required by
# the runtime. In particular /dev/gpiochip* is root:gpio 0660 on DietPi/RPi,
# so GPIO buttons cannot work unless mupibox is a supplementary gpio member.
mupibox_groups_changed=0
# RC522 uses SPI0 CE0/CE1; keep the optional bus disabled until the owner
# explicitly enables SPI in the Raspberry Pi boot configuration.
if ! getent group spi >/dev/null; then
    groupadd --system spi
fi
# PN532 readers may sit on I2C1; see deploy/92-mupibox-pn532-i2c.rules.
if ! getent group i2c >/dev/null; then
    groupadd --system i2c
fi
if getent passwd mupibox >/dev/null; then
    for group in audio video render input tty dialout netdev bluetooth gpio spi i2c cdrom; do
        getent group "$group" >/dev/null || continue
        if ! id -nG mupibox | tr ' ' '\n' | grep -qx "$group"; then
            usermod -a -G "$group" mupibox
            echo "MuPiBox: added mupibox to group $group"
            mupibox_groups_changed=1
        fi
    done
fi

# Reconcile RC522 SPI access on updates as well as first installs. Only our
# optional SPI0 device nodes are affected; do not enable or probe the bus.
if [[ -f "$ROOT/deploy/91-mupibox-rc522-spi.rules" ]]; then
    install -d -m 0755 /etc/udev/rules.d
    rc522_rule=/etc/udev/rules.d/91-mupibox-rc522-spi.rules
    if ! cmp -s "$ROOT/deploy/91-mupibox-rc522-spi.rules" "$rc522_rule"; then
        install -m 0644 "$ROOT/deploy/91-mupibox-rc522-spi.rules" "$rc522_rule"
        if command -v udevadm >/dev/null 2>&1; then
            udevadm control --reload-rules >/dev/null 2>&1 || true
            udevadm trigger --subsystem-match=spidev >/dev/null 2>&1 || true
        fi
        echo "MuPiBox: RC522 SPI access rules installed."
    fi
fi

# Keys of Bluetooth devices must not reach the host's power key handling.
if [[ -f "$ROOT/deploy/69-mupibox-bt-input.rules" ]]; then
    install -d -m 0755 /etc/udev/rules.d
    bt_rule=/etc/udev/rules.d/69-mupibox-bt-input.rules
    rm -f /etc/udev/rules.d/93-mupibox-bt-input.rules   # 1.2.0 test builds: had no effect
    if ! cmp -s "$ROOT/deploy/69-mupibox-bt-input.rules" "$bt_rule"; then
        install -m 0644 "$ROOT/deploy/69-mupibox-bt-input.rules" "$bt_rule"
        if command -v udevadm >/dev/null 2>&1; then
            udevadm control --reload-rules >/dev/null 2>&1 || true
            udevadm trigger --subsystem-match=input >/dev/null 2>&1 || true
        fi
        echo "MuPiBox: Bluetooth input rules installed."
    fi
fi

# The /dev/i2c-1 node needs the i2c-dev module; loading it enables no bus.
if [[ -f "$ROOT/deploy/92-mupibox-pn532-i2c.rules" ]]; then
    install -d -m 0755 /etc/udev/rules.d /etc/modules-load.d
    i2c_rule=/etc/udev/rules.d/92-mupibox-pn532-i2c.rules
    if ! cmp -s "$ROOT/deploy/92-mupibox-pn532-i2c.rules" "$i2c_rule"; then
        install -m 0644 "$ROOT/deploy/92-mupibox-pn532-i2c.rules" "$i2c_rule"
        echo i2c-dev > /etc/modules-load.d/mupibox-pn532-i2c.conf
        modprobe i2c-dev >/dev/null 2>&1 || true
        if command -v udevadm >/dev/null 2>&1; then
            udevadm control --reload-rules >/dev/null 2>&1 || true
            udevadm trigger --subsystem-match=i2c-dev >/dev/null 2>&1 || true
        fi
        echo "MuPiBox: PN532 I2C access rules installed."
    fi
fi

# DHCP on an additional network adapter leaves the DNS servers alone.
if [[ -f "$ROOT/deploy/dhclient-additional" && -d /etc/dhcp ]]; then
    dhcp_hook=/etc/dhcp/dhclient-enter-hooks.d/zz-mupibox-additional
    if ! cmp -s "$ROOT/deploy/dhclient-additional" "$dhcp_hook"; then
        install -D -m 0644 "$ROOT/deploy/dhclient-additional" "$dhcp_hook"
        echo "MuPiBox: DHCP hook for additional network adapters installed."
    fi
fi

# Phase 43 NAS mounts live below a dedicated root owned by root:mupibox.
# The restricted system-agent intentionally lacks CAP_DAC_OVERRIDE, so this
# group-writable directory must exist before its sandbox is restarted.
install -d -m 0770 -o root -g mupibox /var/lib/mupibox-ng/mounts/nas
# The optional photo gallery uses one album folder per directory; create it on updates too.
install -d -m 0775 -o mupibox -g mupibox /srv/mupibox/music/Fotos
install -d -m 0775 -o mupibox -g mupibox /srv/mupibox/CommunityApps
# The unprivileged backend needs a pre-existing writable capture directory
# for PipeWire WAV and final MP4 muxing under ProtectSystem=strict.
# The installer already creates it on fresh devices; this covers upgrades.
install -d -m 0775 -o mupibox -g mupibox /srv/mupibox/screencast

# Keep Raspberry Pi KMS/render modules in the early modules-load phase. This
# prevents the visible simplefb -> vc4drmfb switch from happening after the
# appliance splash has already appeared.
install -d -m 0755 /etc/modules-load.d
cat >/etc/modules-load.d/mupibox-display.conf <<'EOF'
vc4
v3d
EOF
chmod 0644 /etc/modules-load.d/mupibox-display.conf

# Compatibility bridge for early MuPiBox-NG 4.3-inch DSI installs. Those
# profiles used the generic Raspberry 7-inch overlay, which can render the
# panel while leaving touch unavailable on some Waveshare revisions. The
# current dedicated 800x480 overlay includes the matching touchscreen node.
# Only migrate when our own legacy marker is present; never rewrite unrelated
# user display configuration during an update.
for boot_config in /boot/firmware/config.txt /boot/config.txt; do
    [[ -f "$boot_config" ]] || continue
    if grep -Fqx '# MuPiBox-NG: Waveshare 4.3-inch 800x480 DSI' "$boot_config" && \
       grep -Fqx 'dtoverlay=vc4-kms-dsi-7inch' "$boot_config" && \
       [[ -x "$ROOT/scripts/configure-waveshare-4.3-dsi.sh" ]]; then
        sh "$ROOT/scripts/configure-waveshare-4.3-dsi.sh"
        echo "MuPiBox: migrated legacy Waveshare 4.3-inch DSI overlay; reboot required for touch."
    fi
    break
done

install -d -m 0755 /etc/systemd/system /etc/mupibox-ng
# The system agent writes the standby power-button drop-in here (listed in
# its ReadWritePaths, which systemd only honours for existing paths).
logind_dir_created=0
if [[ ! -d /etc/systemd/logind.conf.d ]]; then
    install -d -m 0755 /etc/systemd/logind.conf.d
    echo "MuPiBox: created /etc/systemd/logind.conf.d"
    logind_dir_created=1
fi
for unit in "$ROOT"/deploy/*.service "$ROOT"/deploy/*.timer "$ROOT"/deploy/*.socket; do
    [[ -f "$unit" ]] && install_if_changed "$unit" "/etc/systemd/system/$(basename "$unit")"
done

if [[ -f "$ROOT/deploy/mupibox-samba-after-ui.conf" ]]; then
    install -d -m 0755 /etc/systemd/system/smbd.service.d /etc/systemd/system/nmbd.service.d
    install_if_changed "$ROOT/deploy/mupibox-samba-after-ui.conf" /etc/systemd/system/smbd.service.d/80-mupibox-after-ui.conf
    install_if_changed "$ROOT/deploy/mupibox-samba-after-ui.conf" /etc/systemd/system/nmbd.service.d/80-mupibox-after-ui.conf
fi
if [[ -f "$ROOT/deploy/mupibox-wsdd2-after-ui.conf" ]] && command -v wsdd2 >/dev/null 2>&1; then
    install -d -m 0755 /etc/systemd/system/wsdd2.service.d
    install_if_changed "$ROOT/deploy/mupibox-wsdd2-after-ui.conf" /etc/systemd/system/wsdd2.service.d/80-mupibox-after-ui.conf
fi
if [[ -f "$ROOT/deploy/mupibox-eeprom-after-ui.conf" ]]; then
    install -d -m 0755 /etc/systemd/system/rpi-eeprom-update.service.d
    install_if_changed "$ROOT/deploy/mupibox-eeprom-after-ui.conf" /etc/systemd/system/rpi-eeprom-update.service.d/80-mupibox-after-ui.conf
fi
if [[ -f "$ROOT/deploy/mupibox-bluetooth-after-ui.conf" ]]; then
    install -d -m 0755 /etc/systemd/system/bluetooth.service.d
    install_if_changed "$ROOT/deploy/mupibox-bluetooth-after-ui.conf" /etc/systemd/system/bluetooth.service.d/80-mupibox-after-ui.conf
fi

# keyboard-setup.service loads the console keymap for a local text console.
# A MuPiBox has none (touch UI with its own keyboard, SSH for administration),
# and the unit cost ~0.3 s in early boot on a Pi 4. "systemctl unmask
# keyboard-setup.service" restores it.
if [[ "$(systemctl is-enabled keyboard-setup.service 2>/dev/null || true)" != "masked" ]] &&
    systemctl cat keyboard-setup.service >/dev/null 2>&1; then
    echo "MuPiBox: masking keyboard-setup.service"
    systemctl mask keyboard-setup.service >/dev/null 2>&1 || true
fi

if [[ "$units_changed" -eq 1 || -z "$MODE" ]]; then
    systemctl daemon-reload
fi
# The distribution's rpi-eeprom-update.service used to run in the critical
# boot path. Keep its firmware check, but schedule it after the interactive
# MuPiBox UI is ready instead.
if [[ -x "$ROOT/scripts/configure-eeprom-check-timer.sh" ]]; then
    bash "$ROOT/scripts/configure-eeprom-check-timer.sh"
fi
ensure_enabled mupibox-sendspin.service
# The Sendspin watchdog timer follows mupibox-sendspin.service (Wants= there,
# BindsTo= in the timer) instead of running on every box. Its timers.target
# link is neither created nor removed here: earlier releases need it after a
# rollback, and an administrator's choice stays as it is. A timer still
# running from an earlier release while Sendspin is off is stopped.
if ! systemctl is-active --quiet mupibox-sendspin.service; then
    systemctl stop mupibox-sendspin-watchdog.timer >/dev/null 2>&1 || true
fi
ensure_enabled mupibox-shutdown-sound.service --now

# Unit sandbox changes only take effect for newly started processes. Restart
# the restricted system agent after installing target-release units so
# update-specific ReadWritePaths and other hardening changes become active
# immediately, including when this sync is invoked by the terminal updater.
# After a confirmed Admin update the running agent already has the new unit;
# it only needs a restart when a ReadWritePaths directory appeared just now.
case "$MODE" in
    "") systemctl try-restart mupibox-system-agent.service >/dev/null 2>&1 || true ;;
    --post-boot)
        if [[ "$logind_dir_created" -eq 1 ]]; then
            systemctl try-restart mupibox-system-agent.service >/dev/null 2>&1 || true
        fi ;;
esac

# The proven appliance boot path uses the early framebuffer splash and
# hands it over to KMS before Qt EGLFS starts.
ensure_enabled mupibox-splash.service

# SRV-002: an existing install updating to a release that first introduces
# this timer needs it explicitly enabled once -- a plain file install does
# not enable a unit. enable --now is safe to repeat on every later update too
# (systemctl enable on an already-enabled unit, and --now on an already-active
# timer, are both no-ops).
ensure_enabled mupibox-ui-watchdog.timer --now
# Public :80 is socket-activated; it does not grant CAP_NET_BIND_SERVICE
# to the main backend. Port conflicts must not take down :8090.
ensure_enabled mupibox-web-port80.socket --now
if ! systemctl is-active --quiet mupibox-web-port80.socket; then
    echo "WARNING: MuPiBox public library on port 80 unavailable (port occupied or socket failed)." >&2
fi

# Keep the stable updater wrapper current even if Soloist has not yet been
# provisioned. The consent-controlled timer downloads it directly from Spotify.
if [[ -x "$ROOT/scripts/update-soloist.sh" ]]; then
    install -d -m 0755 /usr/local/lib/mupibox-ng
    install -m 0755 "$ROOT/scripts/update-soloist.sh" /usr/local/lib/mupibox-ng/update-soloist.sh
fi
# Spotify enablement is owned by the backend and its persisted consent.
# On upgrades also remove legacy boot enablement before the next start.
if ! "$ROOT/bin/mupibox" -config /etc/mupibox-ng/config.json -check-spotify >/dev/null 2>&1; then
    for unit in mupibox-soloist-update.timer mupibox-spotify.service mupibox-soloist.service; do
        if [[ "$(systemctl is-enabled "$unit" 2>/dev/null || true)" == enabled* ]]; then
            systemctl disable --now "$unit" >/dev/null 2>&1 || true
        elif systemctl is-active --quiet "$unit"; then
            systemctl stop "$unit" >/dev/null 2>&1 || true
        fi
    done
    systemctl stop mupibox-soloist-update@auto.service mupibox-soloist-update@force.service >/dev/null 2>&1 || true
fi

# The wrapper of an older installed release runs this target release's sync
# script after activation. That makes this the compatibility bridge for new
# runtime dependencies introduced by an update (for example Piper voices).
runtime_dependencies_synced=0
rtkit_was_active=0
rtkit_newly_active=0
if [[ "$MODE" != "--reboot-pending" && -x "$ROOT/scripts/sync-runtime-dependencies.sh" ]]; then
    if systemctl is-active --quiet rtkit-daemon.service; then
        rtkit_was_active=1
    fi
    bash "$ROOT/scripts/sync-runtime-dependencies.sh" "$ROOT" || true
    runtime_dependencies_synced=1
    if [[ "$rtkit_was_active" -eq 0 ]] && systemctl is-active --quiet rtkit-daemon.service; then
        rtkit_newly_active=1
    fi
fi

# Supplementary groups are captured when a process starts. If this sync added a
# device-access group such as gpio, restart the backend so it receives the new
# group immediately. Runtime dependency updates need the same restart because
# some components are discovered only at process start.
# PipeWire is now the appliance-wide audio transport, not a Soloist-only
# dependency. Start the server/session manager and recreate the virtual bus
# before restarting providers/backend so every playback path sees the same
# stable sink from its first audio open.
for unit in mupibox-pipewire.service mupibox-wireplumber.service mupibox-audio-bus.service; do
    ensure_enabled "$unit"
done

# A reboot follows (--reboot-pending), or the box has just booted with the
# new release (--post-boot): nothing to restart but what a change requires.
if [[ -n "$MODE" ]]; then
    if [[ "$MODE" == "--post-boot" && ( "$mupibox_groups_changed" -eq 1 || "$logind_dir_created" -eq 1 ) ]]; then
        echo "MuPiBox: restarting the backend for new groups / the standby drop-in directory"
        systemctl try-restart mupibox-ng.service >/dev/null 2>&1 || true
    fi
    if [[ "$MODE" == "--post-boot" && "$rtkit_newly_active" -eq 1 ]]; then
        # A running Sendspin client may have initialized its audio loop
        # before RTKit was available. Reconnect only during update sync.
        systemctl try-restart mupibox-sendspin.service || echo "WARNING: Sendspin RTKit reconnect failed." >&2
    fi
    echo "MuPiBox: runtime sync done"
    exit 0
fi

systemctl restart mupibox-pipewire.service >/dev/null 2>&1 || true
systemctl restart mupibox-wireplumber.service >/dev/null 2>&1 || true
systemctl restart mupibox-audio-bus.service >/dev/null 2>&1 || true

if [[ "$runtime_dependencies_synced" -eq 1 || "$mupibox_groups_changed" -eq 1 ]]; then
    systemctl try-restart mupibox-ng.service >/dev/null 2>&1 || true
fi
if [[ "$runtime_dependencies_synced" -eq 1 ]]; then
    systemctl try-restart mupibox-soloist.service >/dev/null 2>&1 || true
    systemctl try-restart mupibox-spotify.service >/dev/null 2>&1 || true
    systemctl restart mupibox-sendspin.service >/dev/null 2>&1 || true
fi
echo "MuPiBox: runtime sync done"
