#!/usr/bin/env bash
# Standalone experimental migration; no changes to the Classic application.
# Run on a dedicated Classic Raspberry Pi with an external bootable backup.
set -euo pipefail
export LC_ALL=C
mode="${1:---download}"
# Set both when a release is published. The hash is pinned here on purpose,
# independently of the downloaded archive.
release_url="https://releases.mupibox.de/releases/1.2.1-test.6/mupibox-ng-1.2.1-test.6-linux-arm64.tar.gz"
release_sha256="ae7285e2b4d22ed25d00d8dae816129b1961643ed48169830cd6c58a1a94ea44"
state=/var/lib/mupibox-classic-migration
self="$(realpath "$0")"
die(){ echo "ERROR: $*" >&2; exit 1; }
as_root(){ [[ $EUID -eq 0 ]] || die "Run as root."; }
healthy(){ curl -fsS --max-time 5 http://127.0.0.1:8090/api/health >/dev/null && systemctl is-active --quiet mupibox-ng.service; }
write_phase(){ printf '%s\n' "$1" > "$state/phase.new"; mv "$state/phase.new" "$state/phase"; sync; }
confirm(){ local answer; [[ -t 0 ]] || die "Interactive confirmation required."; read -r -p "$1 [$2]: " answer; [[ "$answer" == "$2" ]] || die "Cancelled."; }
lock_migration(){
    install -d -m 0700 /run/mupibox-classic-migration
    exec 9>/run/mupibox-classic-migration/lock
    flock -n 9 || die "Another migration is active."
}
recover_before_install(){
    local rc="$1" phase unit enabled active failed=0
    phase="$(cat "$state/phase" 2>/dev/null || true)"
    case "$phase" in
      stopping-classic|backup)
        echo "Reverting pre-install Classic service changes..." >&2
        for unit in mupi_startstop.service mupi_goodbye.service; do
            if [[ -f "/run/systemd/system/$unit.d/99-classic-migration.conf" ]]; then
                unlink "/run/systemd/system/$unit.d/99-classic-migration.conf" || failed=1
            fi
        done
        systemctl daemon-reload || failed=1
        /boot/dietpi/dietpi-autostart "$(cat "$state/old-autostart")" || failed=1
        local backup_run
        backup_run="$(cat "$state/backup-dir")"
        restore_classic_cron "$backup_run" || failed=1
        while read -r unit enabled active; do
            [[ -n "$unit" ]] || continue
            case "$enabled" in enabled) systemctl enable "$unit" || failed=1 ;; enabled-runtime) systemctl enable --runtime "$unit" || failed=1 ;; esac
            [[ "$active" != active ]] || systemctl start "$unit" || failed=1
        done < "$backup_run/classic-unit-state.txt"
        if ((failed)); then write_phase recovery-needed; else write_phase cancelled; fi
        echo "Classic service recovery attempted; check services and reboot if the kiosk needs restarting." >&2
        ;;
      preparing) write_phase cancelled ;;
      *) echo "System changes have begun; use the external offline recovery helper on a separate computer if recovery is needed. The live OS disk is never overwritten." >&2 ;;
    esac
    echo "Migration interrupted (exit $rc); inspect $state/phase." >&2
}
suspend_classic_cron(){
    local backup_run="$1" user original filtered
    command -v crontab >/dev/null || return 0
    for user in root dietpi; do
        original="$backup_run/crontab-$user.original"
        filtered="$backup_run/crontab-$user.filtered"
        if crontab -u "$user" -l > "$original" 2>/dev/null; then
            awk '/^[[:space:]]*#/ {print; next} !/\/usr\/local\/bin\/mupibox\//' "$original" > "$filtered"
            if ! cmp -s "$original" "$filtered"; then crontab -u "$user" "$filtered"; fi
        else rm -f -- "$original"; fi
    done
}
restore_classic_cron(){
    local backup_run="$1" user original filtered current
    command -v crontab >/dev/null || return 0
    for user in root dietpi; do
        original="$backup_run/crontab-$user.original"
        filtered="$backup_run/crontab-$user.filtered"
        [[ -f "$original" && -f "$filtered" ]] || continue
        current="$(mktemp "$state/.cron-XXXXXXXX")" || return 1
        if crontab -u "$user" -l > "$current" 2>/dev/null && cmp -s "$current" "$filtered"; then
            crontab -u "$user" "$original" || { rm -f -- "$current"; return 1; }
        elif ! cmp -s "$current" "$original"; then
            echo "Crontab for $user changed independently; restore Classic jobs manually from $original" >&2
            rm -f -- "$current"; return 1
        fi
        rm -f -- "$current"
    done
}
download_migration(){
    as_root
    [[ -n "$release_url" && "$release_sha256" =~ ^[0-9a-f]{64}$ ]] || die "No published release is set in this script; use --migrate with a release archive."
    [[ $# -le 4 ]] || die "Usage: $self --download [BACKUP_DIR SD_IMAGE [--no-media] [hardware-profile]]"
    [[ $# -ne 1 ]] || die "Specify both backup directory and SD image."
    bash "$self" --check
    local backup image
    if [[ $# -eq 0 ]]; then
        [[ -t 0 ]] || die "Interactive terminal required, or specify backup directory and SD image."
        read -r -p "External backup directory: " backup
        read -r -p "Path to independently boot-verified raw Classic SD image: " image
        set -- "$backup" "$image"
    fi
    backup="$(realpath -e "$1")"; image="$(realpath -e "$2")"
    [[ -d "$backup" && -f "$image" && -s "$image" ]] || die "External backup directory or image missing."
    [[ "$(stat -c %d "$backup")" != "$(stat -c %d /)" && "$(stat -c %d "$image")" == "$(stat -c %d "$backup")" ]] || die "Backup and image must be on the same separate mounted filesystem."
    [[ ! -e "$state" && ! -L "$state" ]] || die "Existing migration state; use --status."
    local option
    for option in "${@:3}"; do
        case "$option" in --no-media|generic|waveshare-5-dsi|waveshare-4.3-dsi) ;; *) die "Invalid migration option: $option";; esac
    done
    local artifact="${release_url##*/}" sha="$release_sha256" url="$release_url" tmp
    command -v wget >/dev/null || die "wget required."
    # Download to the external disk, not RAM or the system disk; pin the hash
    # independently of the downloaded archive. No unverified installer is run.
    umask 077
    tmp="$(mktemp -d "$backup/.mupibox-download-XXXXXXXX")"
    [[ "$(stat -c '%u:%a' "$tmp")" == 0:700 ]] || die "External filesystem must support root-owned private directories."
    trap "rm -f -- $(printf '%q' "$tmp/$artifact"); rmdir -- $(printf '%q' "$tmp")" EXIT
    wget --https-only --timeout=30 --tries=3 -O "$tmp/$artifact" "$url"
    printf '%s  %s\n' "$sha" "$tmp/$artifact" | sha256sum -c -
    bash "$self" --migrate "$tmp/$artifact" "$sha" "$backup" "$image" "${@:3}"
    rm -f -- "$tmp/$artifact"; rmdir -- "$tmp"
    trap - EXIT
}
migrate(){
    as_root
    [[ $# -ge 4 && $# -le 6 ]] || die "Usage: $self --migrate RELEASE.tar.gz SHA256 EXTERNAL_BACKUP_DIR OFFLINE_SD_IMAGE [--no-media] [generic|waveshare-5-dsi|waveshare-4.3-dsi]"
    local copy_media=1 hardware=generic
    for option in "${@:5}"; do
        case "$option" in --no-media) copy_media=0;; generic|waveshare-5-dsi|waveshare-4.3-dsi) hardware="$option";; *) die "Invalid migration option: $option";; esac
    done
    local artifact sha backup image root member unit status active backup_run
    artifact="$(realpath -e "$1")"; sha="$2"; backup="$(realpath -e "$3")"; image="$(realpath -e "$4")"
    [[ -f "$artifact" && "$sha" =~ ^[0-9a-f]{64}$ && -d "$backup" && -f "$image" && -s "$image" ]] || die "Missing artifact, SHA256, backup directory or SD image."
    [[ "$(stat -c %d "$backup")" != "$(stat -c %d /)" && "$(stat -c %d "$image")" == "$(stat -c %d "$backup")" ]] || die "Backups and the offline SD image must be on a separate mounted filesystem."
    bash "$self" --check
    lock_migration
    [[ ! -e "$state" && ! -L "$state" ]] || die "Existing migration state; do not overwrite. Review $state/phase."
    [[ -x /boot/dietpi/dietpi-autostart && -r /boot/dietpi/.dietpi-autostart_index ]] || die "DietPi autostart command or state missing."
    local old_autostart
    old_autostart="$(cat /boot/dietpi/.dietpi-autostart_index)"
    [[ "$old_autostart" =~ ^[0-9]+$ ]] || die "Unknown DietPi autostart setting."
    [[ ! -e /var/lib/mupibox-ng && ! -e /srv/mupibox/music && ! -L /srv/mupibox/music ]] || die "Existing NG data or media directory; refusing fresh migration."
    for cmd in python3 tar sha256sum runuser curl dpkg-query systemctl ss findmnt; do command -v "$cmd" >/dev/null || die "Missing command: $cmd"; done
    [[ "$(sha256sum "$artifact" | cut -d' ' -f1)" == "$sha" ]] || die "Release checksum mismatch."
    # Require the matching migration-aware installer and converter before
    # taking any Classic service offline. Extract only trusted exact members.
    root="$(tar -tzf "$artifact" | awk -F/ 'NR==1 {print $1}')"
    [[ "$root" =~ ^mupibox-ng-[A-Za-z0-9._-]+-linux-arm64$ ]] || die "Invalid release layout."
    for member in scripts/install-from-release.sh scripts/restore-classic-image.py bin/mupibox-classic-migrate; do
        tar -tzf "$artifact" "$root/$member" >/dev/null || die "Artifact is not migration-enabled."
    done
    # Estimate duplicate local media and installer scratch space on disk.
    python3 - "$artifact" "$backup" "$copy_media" <<'PY2'
import os,sys,tarfile,shutil,stat
artifact,backup,copy_media=sys.argv[1:]
def tree_size(root):
    total=0
    if not os.path.isdir(root): return total
    device=os.stat(root).st_dev
    for d,dirs,files in os.walk(root,followlinks=False):
        dirs[:]=[n for n in dirs if not os.path.islink(os.path.join(d,n)) and os.stat(os.path.join(d,n)).st_dev==device]
        for f in files:
            p=os.path.join(d,f)
            s=os.lstat(p)
            if stat.S_ISREG(s.st_mode) and s.st_dev==device: total+=s.st_size
    return total
media=tree_size('/home/dietpi/MuPiBox/media') if copy_media=='1' else 0
metadata=tree_size('/home/dietpi/.mupibox/data')+tree_size('/etc/mupibox')
with tarfile.open(artifact,'r:gz') as t: unpacked=sum(m.size for m in t if m.isfile())
reserve=2*1024**3
if shutil.disk_usage('/var/lib').free < media+unpacked*2+os.path.getsize(artifact)*2+reserve:
    raise SystemExit('Not enough local storage for migration; keep Classic unchanged.')
if shutil.disk_usage(backup).free < media+metadata+reserve:
    raise SystemExit('Not enough external backup storage.')
PY2
    echo "EXPERIMENTAL: compatible content, profiles, local progress, basic settings and NFC mappings."
    echo "Every user of a shared Classic box becomes an NG profile with their own library, play time and quiet hours."
    echo "Provider logins, profile PINs and hardware-specific settings must be set up again in NG."
    echo "Hardware profile: $hardware; copy local media: $copy_media"
    echo "Dedicated Classic appliance only; use wired networking/local console and mains power."
    echo "The existing SD image is checksum-verified, not boot-tested."
    confirm "Confirm that your external offline SD image is verified, and you accept a partial migration" MIGRATE
    # Ask for the new NG password before touching Classic; never pass secrets
    # as command arguments, environment variables, or persist plaintext.
    local new_password repeat_password
    read -r -s -p "New NG admin password (at least 12 ASCII characters, letters and digits): " new_password; echo
    read -r -s -p "Repeat NG admin password: " repeat_password; echo
    [[ "$new_password" == "$repeat_password" && ${#new_password} -ge 12 && ${#new_password} -le 128 && "$new_password" =~ [A-Za-z] && "$new_password" =~ [0-9] && "$new_password" =~ ^[[:print:]]+$ ]] || die "Password does not meet the migration policy or does not match."
    unset repeat_password
    umask 077
    install -d -m 0700 "$state"
    backup_run="$(mktemp -d "$backup/mupibox-classic-XXXXXXXX")"
    chmod 0700 "$backup_run"
    [[ "$(stat -c %a "$backup_run")" == 700 ]] || die "External backup filesystem must support private permissions."
    printf '%s\n' "$backup_run" > "$state/backup-dir"
    printf '%s\n' "$image" > "$state/sd-image"
    cat /proc/sys/kernel/random/boot_id > "$state/boot-id"
    write_phase preparing
    trap 'rc=$?; if ((rc)); then recover_before_install "$rc"; fi' EXIT
    # Keep artifact and temporary files off DietPi tmpfs, and ensure the
    # verified source cannot be swapped out between checks and installation.
    install -m 0600 "$artifact" "$state/release.tar.gz"
    [[ "$(sha256sum "$state/release.tar.gz" | cut -d' ' -f1)" == "$sha" ]] || die "Copied artifact checksum mismatch."
    echo "Recording recovery image checksum (read-only)."
    sha256sum "$image" > "$backup_run/sd-image.sha256"
    tar -xOzf "$state/release.tar.gz" "$root/scripts/restore-classic-image.py" > "$backup_run/restore-classic-image.py"
    chmod 0700 "$backup_run/restore-classic-image.py"
    # Check the image signature and recorded hash before stopping any service.
    python3 "$backup_run/restore-classic-image.py" --verify-only "$image" "$(awk 'NR==1{print $1}' "$backup_run/sd-image.sha256")"
    tar -xOzf "$state/release.tar.gz" "$root/scripts/install-from-release.sh" > "$state/installer.sh"
    tar -xOzf "$state/release.tar.gz" "$root/bin/mupibox-classic-migrate" > "$state/converter"
    chmod 0700 "$state/installer.sh" "$state/converter"
    grep -q 'MUPIBOX_MIGRATION_STAGE' "$state/installer.sh" || die "Installer lacks the deferred migration stage."
    "$state/converter" -h >/dev/null 2>&1 || die "Converter cannot run on this device."
    dpkg-query -W -f='${Package} ${Version}\n' > "$backup_run/packages.txt"
    apt-mark showmanual > "$backup_run/manual-packages.txt"
    systemctl list-unit-files --no-pager > "$backup_run/unit-files.txt"
    # Record known Classic units only; do not touch unrelated PM2/web services
    # unless this dedicated appliance was explicitly confirmed above.
    local -a units=()
    while read -r unit status; do
        [[ "$unit" =~ ^mupi_[a-zA-Z0-9_-]+\.(service|timer|socket)$ ]] || continue
        units+=("$unit")
    done < <(systemctl list-unit-files 'mupi_*' --no-legend --no-pager)
    for unit in pm2-dietpi.service lighttpd.service; do
        [[ "$(systemctl show -p LoadState --value "$unit")" == loaded ]] && units+=("$unit")
    done
    printf '%s\n' "${units[@]}" > "$state/classic-units"
    for unit in "${units[@]}"; do
        status="$(systemctl is-enabled "$unit" 2>/dev/null || true)"
        active="$(systemctl is-active "$unit" 2>/dev/null || true)"
        printf '%s %s %s\n' "$unit" "$status" "$active"
    done > "$backup_run/classic-unit-state.txt"
    cp -a /etc/mupibox "$backup_run/config"
    for member in /boot/dietpi.txt /boot/config.txt /boot/firmware/config.txt /boot/cmdline.txt /boot/firmware/cmdline.txt /etc/samba/smb.conf /boot/dietpi/.dietpi-autostart_index; do
        if [[ -f "$member" ]]; then mkdir -p "$backup_run/system$(dirname "$member")"; cp -a "$member" "$backup_run/system$member"; fi
    done
    for unit in mupi_startstop.service mupi_goodbye.service; do
        [[ ! -e "/run/systemd/system/$unit.d/99-classic-migration.conf" && ! -L "/run/systemd/system/$unit.d/99-classic-migration.conf" ]] || die "Existing migration override."
    done
    printf '%s\n' "$old_autostart" > "$state/old-autostart"
    write_phase stopping-classic
    suspend_classic_cron "$backup_run"
    # Prevent Classic shutdown/splash callbacks during a controlled stop.
    for unit in mupi_startstop.service mupi_goodbye.service; do
        if [[ "$(systemctl show -p LoadState --value "$unit")" == loaded ]]; then
            install -d -m 0755 "/run/systemd/system/$unit.d"
            [[ ! -e "/run/systemd/system/$unit.d/99-classic-migration.conf" ]] || die "Existing migration override."
            printf '[Service]\nExecStop=\n' > "/run/systemd/system/$unit.d/99-classic-migration.conf"
        fi
    done
    systemctl daemon-reload
    # Stop timers before services to prevent reactivation.
    for unit in "${units[@]}"; do [[ "$unit" != *.timer && "$unit" != *.socket ]] || systemctl disable --now "$unit"; done
    for unit in "${units[@]}"; do [[ "$unit" != *.service ]] || systemctl disable --now "$unit"; done
    # Disable the Classic kiosk for the next boot. Do not kill unrelated X
    # sessions; the NG UI will be started by systemd on the next boot.
    /boot/dietpi/dietpi-autostart 0
    if ss -H -ltn | awk '$4 ~ /:(80|443|8090|8200|5005)$/ {found=1} END{exit !found}'; then die "Classic/NG ports still occupied; inspect listeners before proceeding."; fi
    write_phase backup
    # Snapshot the stopped Classic library, media and personal metadata.
    # No symlinked media or mounted NAS trees are followed. The external
    # offline image is the authoritative full recovery copy.
    python3 - "$backup_run" "$copy_media" <<'PY2'
import os,stat,sys,zipfile
from pathlib import Path
base=Path(sys.argv[1])
copy_media=sys.argv[2]=="1"
current=Path('/home/dietpi/.mupibox/data/library/data.json')
legacy=Path('/home/dietpi/.mupibox/Sonos-Kids-Controller-master/server/config/data.json')
lib=current if current.is_file() else legacy
if not lib.is_file(): raise SystemExit('Classic library disappeared')
target=base/'classic-live.zip'
media=Path('/home/dietpi/MuPiBox/media')
with zipfile.ZipFile(target,'x',compression=zipfile.ZIP_STORED,allowZip64=True) as z:
    z.write('/etc/mupibox/mupiboxconfig.json','etc/mupibox/mupiboxconfig.json')
    z.write(lib,str(lib).lstrip('/'))
    if lib==legacy:
        for name in ['resume.json','heard.json','hidden-covers.json']:
            p=legacy.parent/name
            if p.is_file() and not p.is_symlink(): z.write(p,str(p).lstrip('/'))
    roots=[Path('/home/dietpi/.mupibox/data')]
    if copy_media: roots.insert(0,media)
    for start in roots:
        if not start.is_dir() or start.is_symlink(): continue
        device=start.stat().st_dev
        for d,dirs,files in os.walk(start,followlinks=False):
            dirs[:]=[n for n in dirs if not Path(d,n).is_symlink() and Path(d,n).stat().st_dev==device]
            for name in files:
                p=Path(d,name)
                st=p.lstat()
                if not stat.S_ISREG(st.st_mode) or st.st_dev!=device: continue
                if p==lib or (start!=media and p==current): continue
                z.write(p,str(p).lstrip('/'))
os.chmod(target,0o600)
with zipfile.ZipFile(target) as z:
    if z.testzip() is not None: raise SystemExit('External backup CRC check failed')
PY2
    sha256sum "$backup_run/classic-live.zip" > "$backup_run/classic-live.zip.sha256"
    "$state/converter" -validate-offline "$backup_run/classic-live.zip" > "$backup_run/migration-report.json"
    cat "$backup_run/migration-report.json"
    confirm "Continue with the reported partial conversion and install NG" INSTALL
    write_phase installing
    install -d -m 0700 "$state/tmp"
    (umask 022; TMPDIR="$state/tmp" MUPIBOX_MIGRATION_STAGE=1 bash "$state/installer.sh" "$state/release.tar.gz" "$sha" test "$hardware")
    if systemctl is-active --quiet mupibox-ng.service; then die "NG unexpectedly started before import."; fi
    write_phase importing
    mkdir -m 0700 "$backup_run/profiles"
    printf '%s' "$new_password" | "$state/converter" -profile-export-dir "$backup_run/profiles" -admin-password-stdin -allow-partial -apply-db /var/lib/mupibox-ng/mupibox.db -media-root /srv/mupibox/music "$backup_run/classic-live.zip" > "$backup_run/import-report.json"
    unset new_password
    # Raw pending records remain on the external backup, not in NG's runtime tree.
    if [[ -f /var/lib/mupibox-ng/classic-profile-migration.json ]]; then
        rm -- /var/lib/mupibox-ng/classic-profile-migration.json
    fi
    chown -R mupibox:mupibox /var/lib/mupibox-ng /srv/mupibox/music
    python3 - <<'PY2'
import json,os
p='/var/lib/mupibox-ng/updates/status.json'
with open(p) as f: status=json.load(f)
status.update(state='complete',stage='complete',message='Classic migration complete; reboot and verify',progress=100)
tmp='/var/lib/mupibox-classic-migration/status.json'
with open(tmp,'x') as f: json.dump(status,f)
os.chmod(tmp,0o644)
os.replace(tmp,p)
PY2
    # Stage NG boot. No public backend until the old services are stopped.
    systemctl enable mupibox-system-agent.service mupibox-ng.service mupibox-web-port80.socket mupibox-ui.service mupibox-splash.service mupibox-sendspin.service mupibox-shutdown-sound.service mupibox-ui-watchdog.timer
    systemctl start mupibox-system-agent.service mupibox-ng.service
    for _ in {1..30}; do healthy && break; sleep 2; done
    healthy || die "NG health check failed. Classic data has not been removed."
    systemctl start mupibox-web-port80.socket

    write_phase awaiting-boot
    echo "NG installed and data imported. Reboot manually, then check audio, display, touch, network and all imported contents."
    echo "After acceptance run: sudo bash $self --finalize"
    echo "External backup: $backup_run"
}
finalize(){
    as_root; lock_migration
    [[ -f "$state/phase" ]] || die "No migration awaiting boot acceptance."
    case "$(cat "$state/phase")" in awaiting-boot|finalizing) ;; *) die "No migration awaiting boot acceptance.";; esac
    [[ "$(cat /proc/sys/kernel/random/boot_id)" != "$(cat "$state/boot-id")" ]] || die "A real reboot is required before cleanup."
    healthy || die "NG health check failed."
    systemctl is-active --quiet mupibox-web-port80.socket || die "NG port 80 is not active."
    local unit old dest fragment user cronfile enabled
    while read -r unit; do
        [[ -n "$unit" ]] || continue
        if systemctl is-active --quiet "$unit"; then die "Classic service still running: $unit"; fi
    done < "$state/classic-units"
    confirm "Confirm NG audio/display/network and migrated contents work; nonconverted data remains in the external backup" CLEANUP
    write_phase finalizing
    install -d -m 0700 "$state/quarantine"
    # Only known Classic program paths; 5.0 may contain mixed program and
    # user data. Quarantine rather than delete those paths. Never move a mount
    # or follow a symlink, and never move NG or shared data directories.
    local -a paths=(/usr/local/bin/mupibox /home/dietpi/.mupibox/server /home/dietpi/.mupibox/player /home/dietpi/.mupibox/Sonos-Kids-Controller-master /home/dietpi/.mupibox/spotifycontroller-main /opt/mupibox-tidal)
    while read -r unit; do
        [[ "$unit" =~ ^mupi_[a-zA-Z0-9_-]+\.(service|timer|socket)$ ]] || continue
        enabled="$(systemctl is-enabled "$unit" 2>/dev/null || true)"
        case "$enabled" in enabled|enabled-runtime|linked|linked-runtime) systemctl disable "$unit" || die "Cannot disable $unit";; esac
        # Do not move an existing /dev/null mask on a resumed cleanup.
        [[ "$(readlink "/etc/systemd/system/$unit" 2>/dev/null || true)" == /dev/null ]] || paths+=("/etc/systemd/system/$unit")
        paths+=("/etc/systemd/system/$unit.d")
    done < "$state/classic-units"
    # Preflight all paths before moving any. Reject nested mounts and cross-device
    # moves; never copy or remove a NAS or another filesystem by accident.
    python3 - "$state/quarantine" "${paths[@]}" <<'PY2'
import os,re,sys
from pathlib import Path
q=Path(sys.argv[1]); dev=q.stat().st_dev
with open('/proc/self/mountinfo') as f:
    mounts=[re.sub(r'\\([0-7]{3})',lambda m:chr(int(m[1],8)),line.split()[4]) for line in f]
for raw in sys.argv[2:]:
    p=Path(raw)
    if not os.path.lexists(p): continue
    if p.is_symlink():
        if p.parent.resolve()!=p.parent: raise SystemExit(f'Unsafe symlink parent: {p}')
    elif p.resolve()!=p or any(m==raw or m.startswith(raw+'/') for m in mounts):
        raise SystemExit(f'Unsafe path or nested mount: {p}')
    if p.lstat().st_dev!=dev: raise SystemExit(f'Cross-device quarantine refused: {p}')
    if os.path.lexists(q/str(p).lstrip('/')): raise SystemExit(f'Quarantine destination exists: {p}')
PY2
    for old in "${paths[@]}"; do
        [[ -e "$old" || -L "$old" ]] || continue
        dest="$state/quarantine$old"
        mkdir -p "$(dirname "$dest")"
        mv -T -- "$old" "$dest"
    done
    # Remove only Classic jobs from user crontabs. Preserve unrelated entries.
    for user in root dietpi; do
        command -v crontab >/dev/null || break
        cronfile="$state/quarantine/crontab-$user"
        if crontab -u "$user" -l > "$cronfile.current" 2>/dev/null; then
            [[ -e "$cronfile" ]] || cp -p -- "$cronfile.current" "$cronfile"
            awk '/^[[:space:]]*#/ {print; next} !/\/usr\/local\/bin\/mupibox\//' "$cronfile.current" > "$cronfile.filtered"
            if ! cmp -s "$cronfile.current" "$cronfile.filtered"; then crontab -u "$user" "$cronfile.filtered"; fi
        fi
        rm -f -- "$cronfile.current" "$cronfile.filtered"
    done
    systemctl daemon-reload
    # Ensure any surviving vendor Classic units cannot be started again.
    while read -r unit; do
        [[ "$unit" =~ ^mupi_[a-zA-Z0-9_-]+\.(service|timer|socket)$ ]] || continue
        fragment="$(systemctl show -p FragmentPath --value "$unit")"
        if [[ -n "$fragment" ]] && [[ "$(systemctl is-enabled "$unit" 2>/dev/null || true)" != masked ]]; then
            systemctl mask "$unit" || die "Cannot mask surviving Classic unit: $unit"
        fi
        if systemctl is-active --quiet "$unit"; then die "Classic service still running: $unit"; fi
    done < "$state/classic-units"
    healthy || die "NG health check after Classic removal failed."
    write_phase finalized
    echo "Classic application removed from active paths; Classic-specific services removed or masked."
    echo "Private quarantine retained for recovery, including possible legacy user data."
    echo "To archive and remove the local quarantine: sudo bash $self --purge-classic"
    echo "Shared packages/services are not blindly deleted. Run $self --cleanup-plan for review."

}
purge_classic(){
    as_root; lock_migration
    [[ -f "$state/phase" && "$(cat "$state/phase")" == finalized ]] || die "Finalize and verify NG first."
    healthy || die "NG health check failed."
    local q="$state/quarantine" backup_run image archive temp hash
    [[ -d "$q" && ! -L "$q" ]] || die "No local Classic quarantine."
    backup_run="$(cat "$state/backup-dir")"; image="$(cat "$state/sd-image")"
    [[ -d "$backup_run" && ! -L "$backup_run" && -f "$image" && ! -L "$image" ]] || die "Reconnect the original private external backup."
    [[ "$(realpath -e "$backup_run")" == "$backup_run" && "$(stat -c '%u:%a' "$backup_run")" == 0:700 ]] || die "Backup directory must be root-owned and private."
    [[ "$(stat -c %d "$backup_run")" != "$(stat -c %d /)" && "$(stat -c %d "$image")" == "$(stat -c %d "$backup_run")" ]] || die "Original external backup filesystem required."
    # Reject even same-device bind mounts below the quarantine.
    python3 - "$q" <<'PY2'
import re,sys
from pathlib import Path
q=Path(sys.argv[1])
if q.resolve()!=q: raise SystemExit('Unsafe quarantine path')
with open('/proc/self/mountinfo') as f:
    for line in f:
        m=re.sub(r'\\([0-7]{3})',lambda a:chr(int(a[1],8)),line.split()[4])
        if m==str(q) or m.startswith(str(q)+'/'): raise SystemExit('Mounted filesystem inside quarantine: '+m)
PY2
    archive="$backup_run/classic-quarantine.tar"
    [[ ! -e "$archive" && ! -L "$archive" && ! -e "$archive.sha256" && ! -L "$archive.sha256" ]] || die "A quarantine archive already exists; review it before proceeding."
    confirm "Archive all quarantined Classic files to the external backup, verify the archive, then remove the local quarantine (including legacy application files); keep all personal media/data outside quarantine" REMOVE-CLASSIC
    # Verify the original full image and the live data backup again before deleting.
    (cd "$backup_run"; sha256sum -c sd-image.sha256; sha256sum -c classic-live.zip.sha256)
    umask 077
    temp="$(mktemp "$backup_run/.classic-quarantine-XXXXXXXX")"
    trap "rm -f -- $(printf '%q' "$temp")" EXIT
    tar --one-file-system -cf "$temp" -C "$state" quarantine
    tar --compare -f "$temp" -C "$state"
    hash="$(sha256sum "$temp" | cut -d' ' -f1)"
    mv -T -- "$temp" "$archive"
    printf '%s  %s\n' "$hash" "classic-quarantine.tar" > "$archive.sha256"
    sync
    (cd "$backup_run"; sha256sum -c classic-quarantine.tar.sha256)
    healthy || die "NG health check failed; keeping local quarantine."
    rm -rf --one-file-system -- "$q"
    trap - EXIT
    healthy || die "NG health check after cleanup failed."
    echo "Classic quarantine removed from the local disk. Verified recovery archive: $archive"
}
purge_packages(){
    as_root; lock_migration
    [[ -f "$state/phase" && "$(cat "$state/phase")" == finalized ]] || die "Finalize and verify the migration first."
    healthy || die "NG health check failed."
    [[ $# -gt 0 ]] || die "Specify exact Classic-only packages after reviewing --cleanup-plan."
    local pkg simulation removed
    for pkg in "$@"; do
        case "$pkg" in chromium|chromium-browser|nodejs|npm|xdotool|feh|x11-utils) ;; *) die "Package is outside the narrow cleanup allowlist: $pkg";; esac
        [[ "$(dpkg-query -W -f='${Status}' "$pkg" 2>/dev/null || true)" == "install ok installed" ]] || die "Not installed: $pkg"
    done
    simulation="$(apt-get -s purge --no-auto-remove "$@")"
    printf '%s\n' "$simulation"
    if grep -Eq '^(Inst|Conf) ' <<<"$simulation"; then die "Simulation would install or reconfigure packages."; fi
    while read -r removed; do
        [[ -z "$removed" ]] && continue
        local allowed=0
        for pkg in "$@"; do [[ "$removed" != "$pkg" && "$removed" != "$pkg:arm64" ]] || allowed=1; done
        ((allowed)) || die "APT would remove an additional package: $removed"
    done < <(awk '/^(Remv|Purg) /{print $2}' <<<"$simulation")
    confirm "Remove only these reviewed packages; independent applications must not need them" PURGE
    apt-get purge --no-auto-remove "$@"
    healthy || die "NG health check failed after cleanup."
}

resolve_spotify(){
    as_root; lock_migration
    [[ $# -eq 2 ]] || die "Usage: $self --resolve-spotify CLASSIC_USER_ID SPOTIFY_ACCOUNT"
    [[ -f "$state/phase" ]] || die "No migration state."
    case "$(cat "$state/phase")" in awaiting-boot|finalized) ;; *) die "Finish the installation first.";; esac
    healthy || die "NG not healthy."
    local report backup_run
    backup_run="$(cat "$state/backup-dir")"
    report="$backup_run/profiles/profile-mapping.json"
    [[ -f "$report" ]] || die "Reconnect the private external backup first."
    echo "Open each affected Spotify album in NG before running this import."
    echo "Positions are stored for the profile of this Classic user. Select only the matching Spotify account."
    confirm "Import unambiguous checkpoints without replacing existing progress" RESUME
    systemctl stop mupibox-ng.service
    trap 'systemctl start mupibox-ng.service || echo "Restart NG manually." >&2' EXIT
    # Backup the current database with NG stopped; SQLite online snapshot
    # includes any remaining WAL content. The private file stays on backup.
    python3 - "$backup_run" <<'PY2'
import sqlite3,os,sys,datetime
p=os.path.join(sys.argv[1],"before-spotify-resume-"+datetime.datetime.now().strftime("%Y%m%d-%H%M%S-%f")+".db")
fd=os.open(p,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600);os.close(fd)
with sqlite3.connect("file:/var/lib/mupibox-ng/mupibox.db?mode=ro",uri=True) as src, sqlite3.connect(p) as dst: src.backup(dst)
PY2
    "$state/converter" -allow-partial -apply-db /var/lib/mupibox-ng/mupibox.db -resolve-spotify-report "$report" -classic-user "$1" -spotify-account "$2"
    chown mupibox:mupibox /var/lib/mupibox-ng/mupibox.db
    systemctl start mupibox-ng.service
    trap - EXIT
    for _ in {1..30}; do healthy && break; sleep 2; done
    healthy || die "NG health check failed after resume import."
}
self_test(){
    local converter="${MUPIBOX_MIGRATION_CONVERTER:-$(dirname "$self")/../bin/mupibox-classic-migrate}"
    [[ -x "$converter" ]] || die "Set MUPIBOX_MIGRATION_CONVERTER to a built trusted converter."
    local tmp
    tmp="$(mktemp -d)"
    # Capture the quoted temporary path now, before the function scope unwinds.
    # shellcheck disable=SC2064
    trap "rm -rf -- $(printf '%q' "$tmp")" EXIT
    chmod 0700 "$tmp"
    python3 - "$tmp" <<'PY2'
import sys,zipfile,json,pathlib
root=pathlib.Path(sys.argv[1])
for kind in ['empty','metadata','media','users']:
    with zipfile.ZipFile(root/(kind+'.zip'),'x') as z:
        z.writestr('etc/mupibox/mupiboxconfig.json',json.dumps({'mupibox':{'maxVolume':'45','startVolume':'25'},'timeout':{'idlePiShutdown':'20','idleDisplayOff':'5'}}))
        library=[] if kind=='empty' else [{'type':'radio','id':'https://example.invalid/radio','title':'Test Radio','category':'music'}]
        z.writestr('home/dietpi/.mupibox/data/library/data.json',json.dumps(library))
        if kind=='users':
            data='home/dietpi/.mupibox/data/users/'
            z.writestr(data+'users.json',json.dumps({'version':1,'enabled':True,'current':'one','users':[{'id':'one','name':'One'},{'id':'two','name':'Two'}]}))
            z.writestr(data+'two/library/data.json',json.dumps([{'type':'radio','id':'https://example.invalid/two','title':'Second Radio','category':'music'}]))
        if kind=='media':z.writestr('home/dietpi/MuPiBox/media/music/Test/01.mp3',b'fixture-not-real-audio')
PY2
    for kind in empty metadata media users; do
        mkdir -m 0700 "$tmp/$kind" "$tmp/$kind-db" "$tmp/$kind-export"
        "$converter" -validate-offline "$tmp/$kind.zip" > "$tmp/$kind-report.json"
        printf '%s' 'SelfTestPassword42' | "$converter" -profile-export-dir "$tmp/$kind-export" -admin-password-stdin -allow-partial -apply-db "$tmp/$kind-db/target.db" -media-root "$tmp/$kind" "$tmp/$kind.zip" >/dev/null
    done
    python3 - "$tmp" <<'PY2'
import pathlib,sqlite3,json,sys
root=pathlib.Path(sys.argv[1])
for kind in ['empty','metadata','media','users']:
    with sqlite3.connect(root/(kind+'-db')/'target.db') as db:
        assert db.execute('pragma integrity_check').fetchone()==('ok',)
        settings=json.loads(db.execute("select value from settings where key='box.settings'").fetchone()[0])
        assert settings['audio']['max_volume']==45 and settings['audio']['startup_volume']==25
        assert db.execute("select value from settings where key='admin.password_hash'").fetchone()[0].startswith('pbkdf2-sha256$')
        assert db.execute('select count(*) from radio_stations').fetchone()[0]=={'empty':0,'users':2}.get(kind,1)
        row=db.execute("select value from settings where key='parental.runtime'").fetchone()
        profiles=(json.loads(row[0]).get('profiles') or {}) if row else {}
        assert sorted(profiles)==(['one','two'] if kind=='users' else [])
        assert all(p['library_restricted'] and len(p['library_rows'])==1 for p in profiles.values())
        print(kind+': OK')
assert (root/'media/music/Test/01.mp3').read_bytes()==b'fixture-not-real-audio'
assert not any((root/'empty').iterdir())
assert not any((root/'metadata').iterdir())
PY2
    echo "Self-test passed. No live system files or services changed."
    rm -rf -- "$tmp"
    trap - EXIT
}
case "$mode" in
  --download) if [[ $# -gt 0 ]]; then shift; fi; download_migration "$@"; exit ;;
  --resolve-spotify) shift; resolve_spotify "$@"; exit ;;
  --status) as_root; [[ -f "$state/phase" ]] || die "No migration state."; cat "$state/phase"; exit ;;
  --rollback)
    as_root; lock_migration
    [[ -f "$state/phase" ]] || die "No migration state."
    case "$(cat "$state/phase")" in
      stopping-classic|backup) confirm "Restore previous Classic services" ROLLBACK; recover_before_install 1 ;;
      *) die "Full recovery requires the external SD image on a separate recovery computer. Use the saved restore-classic-image.py and sd-image.sha256." ;;
    esac
    exit ;;
  --self-test) [[ $# -eq 1 ]] || die "Unexpected arguments"; self_test; exit ;;
  --help|-h)
    echo "Usage: $0 [--download [BACKUP_DIR SD_IMAGE [--no-media] [hardware-profile]]] | --check | --status | --rollback | --resolve-spotify USER ACCOUNT | --self-test | --prepare CLASSIC.zip NG.zip | --migrate RELEASE SHA256 BACKUP_DIR SD_IMAGE [--no-media] [hardware-profile] | --finalize | --purge-classic | --cleanup-plan | --purge-packages PACKAGE..."
    exit 0 ;;
  --migrate) shift; migrate "$@"; exit ;;
  --finalize) [[ $# -eq 1 ]] || die "Unexpected arguments"; finalize; exit ;;
  --purge-classic) [[ $# -eq 1 ]] || die "Unexpected arguments"; purge_classic; exit ;;
  --purge-packages) shift; purge_packages "$@"; exit ;;
  --check) ;;
  --cleanup-plan) ;;
  --prepare)
    [[ $# -eq 3 ]] || { echo "Usage: $0 --prepare CLASSIC.zip NEW-NG.zip" >&2; exit 2; }
    [[ -n "${MUPIBOX_MIGRATION_CONVERTER:-}" ]] || { echo "Set MUPIBOX_MIGRATION_CONVERTER to the trusted mupibox-classic-migrate binary." >&2; exit 2; }
    [[ -x "$MUPIBOX_MIGRATION_CONVERTER" ]] || { echo "Converter is not executable." >&2; exit 2; }
    # The converter never touches installed software or live data.
    exec "$MUPIBOX_MIGRATION_CONVERTER" -allow-partial -include-media -output "$3" "$2"
    ;;
  *) echo "Usage: $0 [--check | --cleanup-plan | --prepare CLASSIC.zip NEW-NG.zip | --migrate RELEASE SHA256 BACKUP_DIR SD_IMAGE | --finalize | --purge-packages PACKAGE...]" >&2; exit 2 ;;
esac
[[ $# -le 1 ]] || { echo "Unexpected arguments" >&2; exit 2; }
# Cleanup is inventory only; these packages might also belong to a user's
# independent software. Never turn this list into an unconditional apt purge.
packages=(chromium chromium-browser nodejs npm xdotool feh x11-utils)
if [[ "$mode" == --cleanup-plan ]]; then
    candidates=()
    for pkg in "${packages[@]}"; do
        if [[ "$(dpkg-query -W -f='${Status}' "$pkg" 2>/dev/null || true)" == "install ok installed" ]]; then candidates+=("$pkg"); fi
    done
    echo "Potential Classic-only packages (not approved for removal):"
    if (("${#candidates[@]}")); then
        printf '%s\n' "${candidates[@]}"
        echo "APT simulation only:"
        apt-get -s purge --no-auto-remove "${candidates[@]}"
    else
        echo "None found."
    fi
    echo "No packages have been changed. Do not execute this plan without dependency and user-service review."
    exit 0
fi
blocked=0
fail(){ printf 'BLOCKED: %s\n' "$*" >&2; blocked=1; }
classic_config=/etc/mupibox/mupiboxconfig.json
legacy_lib=/home/dietpi/.mupibox/Sonos-Kids-Controller-master/server/config/data.json
current_lib=/home/dietpi/.mupibox/data/library/data.json
printf 'Architecture: %s\n' "$(dpkg --print-architecture)"
[[ "$(dpkg --print-architecture)" == arm64 ]] || fail "NG requires a 64-bit ARM system."
container="$(systemd-detect-virt --container 2>/dev/null || true)"
[[ -z "$container" || "$container" == none ]] || fail "Container installations are unsupported."
model="$(tr -d '\000' 2>/dev/null </proc/device-tree/model || true)"
printf 'Hardware: %s\n' "${model:-unknown}"
[[ "${model,,}" == *"raspberry pi"* ]] || fail "Raspberry Pi hardware required."
if [[ -r /boot/dietpi/.version ]]; then
    major="$(sed -n 's/^G_DIETPI_VERSION_CORE=//p' /boot/dietpi/.version | head -1)"
    minor="$(sed -n 's/^G_DIETPI_VERSION_SUB=//p' /boot/dietpi/.version | head -1)"
    printf 'DietPi: %s.%s\n' "$major" "$minor"
    if [[ ! "$major" =~ ^[0-9]+$ || ! "$minor" =~ ^[0-9]+$ ]] || ((10#$major < 10 || (10#$major == 10 && 10#$minor < 7))); then fail "DietPi 10.7+ required."; fi
else
    fail "DietPi version could not be verified."
fi
[[ -f "$classic_config" ]] || fail "Classic configuration not found."
[[ -f "$current_lib" || -f "$legacy_lib" ]] || fail "Classic library not found."
[[ ! -e /opt/mupibox-release/current && ! -e /etc/mupibox-ng/config.json ]] || fail "Existing NG installation detected; use its Restore function instead."
printf '\nLocal media usage and free space (no files copied):\n'
if [[ -d /home/dietpi/MuPiBox/media ]]; then
    du -shx /home/dietpi/MuPiBox/media
    df -h /home/dietpi/MuPiBox/media /
fi
printf '\nClassic unit inventory (no services stopped):\n'
systemctl list-unit-files 'mupi_*' 'pm2-dietpi.service' --no-pager || fail "Unable to inventory Classic services."
printf '\nRelevant listeners:\n'
ss -ltn | awk 'NR==1 || $4 ~ /:(80|443|5005|8090|8200)$/'
printf '\nPreflight only. No packages, services, configuration or media have been changed.\n'
if ((blocked)); then exit 1; fi
echo "Basic checks passed; experimental migration requires explicit confirmation."
