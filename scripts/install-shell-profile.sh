#!/usr/bin/env bash
# Install optional interactive-shell helpers; preserves existing ~/.bashrc.
set -euo pipefail
[[ $EUID -eq 0 ]] || { echo 'Please run as root' >&2; exit 1; }
source_file="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/mupibox-ng-shell.bash"
target='/usr/local/share/mupibox-ng/shell-init.bash'
[[ -r $source_file ]] || { echo "Missing $source_file" >&2; exit 1; }
bash -n "$source_file"
install -d -m 755 /usr/local/share/mupibox-ng
install -m 644 "$source_file" "$target"
# A signed release's systemd updater uses ProtectHome=true; /root (and
# sometimes /home) is read-only inside its mount namespace. The optional SSH
# shell profile must never abort the *actual firmware update*. Install the
# shared, non-home script above, then skip user-home customization on failure.
for user in root dietpi; do
  entry=$(getent passwd "$user") || continue
  home=${entry#*:*:*:*:*:}
  home=${home%%:*}
  [[ -d "$home" && ! -L "$home" ]] || continue
  if ! runuser -u "$user" -- bash -s -- "$home" <<'PROFILE_USER'
set -eu
home="$1"
umask 077
if [[ -x /boot/dietpi/dietpi-login && ! -e "$home/.hushlogin" && ! -L "$home/.hushlogin" ]]; then
  (set -o noclobber; : > "$home/.hushlogin")
fi
rc="$home/.bashrc"
[[ ! -L "$rc" ]] || exit 0
if [[ ! -e "$rc" ]]; then (set -o noclobber; : > "$rc"); fi
[[ -f "$rc" && -O "$rc" ]] || exit 0
grep -Fq '# MuPiBox NG interactive shell' "$rc" && exit 0
backup="$rc.pre-mupibox-ng"
[[ ! -L "$backup" ]] || exit 0
if [[ ! -e "$backup" ]]; then cp -p --no-clobber "$rc" "$backup"; fi
cat >> "$rc" <<'BLOCK'

# MuPiBox NG interactive shell (installer-managed)
if [[ $- == *i* && -r /usr/local/share/mupibox-ng/shell-init.bash ]]; then
  source /usr/local/share/mupibox-ng/shell-init.bash
fi
BLOCK
PROFILE_USER
  then
    echo "MuPiBox: optional shell-profile skipped for $user" >&2
  fi
done
