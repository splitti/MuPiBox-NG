# MuPiBox NG interactive console. No network requests or background processes on login.
case $- in *i*) ;; *) return 0 ;; esac
[[ -n ${MUPI_NG_SHELL_LOADED:-} ]] && return 0
MUPI_NG_SHELL_LOADED=1

mupi__colors() {
  M_RESET='' M_ORANGE='' M_GREEN='' M_WARN='' M_RED='' M_MUTED='' M_BOLD='' M_CYAN=''
  if [[ -t 1 && ${TERM:-dumb} != dumb && -z ${NO_COLOR+x} ]]; then
    M_RESET=$'\033[0m'; M_ORANGE=$'\033[38;5;214m'
    M_GREEN=$'\033[38;5;78m'; M_WARN=$'\033[38;5;221m'
    M_RED=$'\033[38;5;203m'; M_MUTED=$'\033[38;5;245m'
    M_BOLD=$'\033[1m'; M_CYAN=$'\033[38;5;117m'
  fi
}

mupi__heading() { printf '\n  %s%s%s\n' "$M_CYAN" "$1" "$M_RESET"; }
mupi__row() { printf '  %s%-14s%s %s\n' "$M_MUTED" "$1" "$M_RESET" "$2"; }

mupi__service() {
  local state
  state=$(systemctl is-active "$1" 2>/dev/null) || :
  if [[ $state == active ]]; then
    printf '%sONLINE%s' "$M_GREEN" "$M_RESET"
  else
    printf '%s%s%s' "$M_RED" "${state:-unknown}" "$M_RESET"
  fi
}

mupi__bar() {
  local percent=$1 used fill rest color=$M_GREEN i
  [[ $percent =~ ^[0-9]+$ ]] || percent=0
  (( percent > 100 )) && percent=100
  (( percent >= 90 )) && color=$M_RED
  (( percent >= 75 && percent < 90 )) && color=$M_WARN
  used=$((percent * 14 / 100))
  fill='' rest=''
  for ((i=0; i<used; i++)); do fill+='■'; done
  for ((i=used; i<14; i++)); do rest+='·'; done
  printf '%s%s%s%s' "$color" "$fill" "$M_MUTED" "$rest"
  printf '%s' "$M_RESET"
}

mupi__version() {
  if [[ -r /opt/mupibox-release/current/VERSION ]]; then
    IFS= read -r REPLY < /opt/mupibox-release/current/VERSION || :
    printf '%s' "$REPLY"
  elif [[ -r /opt/mupibox-ng/VERSION ]]; then
    IFS= read -r REPLY < /opt/mupibox-ng/VERSION || :
    printf '%s' "$REPLY"
  else
    printf 'unknown'
  fi
}

mupi__dietpi_upgrade() {
  local k v major='' minor='' patch='' available=''
  [[ -r /boot/dietpi/.version && -s /run/dietpi/.update_available ]] || return 0
  while IFS='=' read -r k v; do
    case $k in
      G_DIETPI_VERSION_CORE) major=$v ;;
      G_DIETPI_VERSION_SUB) minor=$v ;;
      G_DIETPI_VERSION_RC) patch=$v ;;
    esac
  done < /boot/dietpi/.version
  IFS= read -r available < /run/dietpi/.update_available || :
  if [[ $major =~ ^[0-9]+$ && $minor =~ ^[0-9]+$ && $patch =~ ^[0-9]+$ && $available =~ ^[0-9]+[.][0-9]+[.][0-9]+$ && "$major.$minor.$patch" != "$available" ]]; then
    mupi__row 'DietPi update' "$M_WARN$major.$minor.$patch  →  $available available$M_RESET"
  fi
}

mupi-info() {
  mupi__colors
  local model='Unknown Raspberry Pi' os='Linux' version ip='not available'
  local up_s=0 days hours mins load1='-' load5='-' load15='-' rest
  local temp_n='' temp='n/a' throttle='' total=0 available=0 memory_used=0 mem_pct=0
  local key val _fs disk_total disk_used _disk_free disk_pct _disk_mnt disk_n=0
  [[ ! -r /etc/os-release ]] || { . /etc/os-release; os=${PRETTY_NAME:-Linux}; }
  [[ ! -r /proc/device-tree/model ]] || { IFS= read -r -d '' model < /proc/device-tree/model || :; }
  version=$(mupi__version)
  read -r ip rest < <(hostname -I 2>/dev/null) || :
  ip=${ip:-not available}
  read -r up_s _ < /proc/uptime || :
  up_s=${up_s%%.*}; [[ $up_s =~ ^[0-9]+$ ]] || up_s=0
  days=$((up_s/86400)); hours=$((up_s%86400/3600)); mins=$((up_s%3600/60))
  read -r load1 load5 load15 _ < /proc/loadavg || :
  while read -r key val _; do
    case $key in
      MemTotal:) total=$val ;;
      MemAvailable:) available=$val ;;
    esac
  done < /proc/meminfo
  (( total > 0 )) && { memory_used=$((total-available)); mem_pct=$((memory_used*100/total)); }
  read -r _fs disk_total disk_used _disk_free disk_pct _disk_mnt < <(df -hP / 2>/dev/null | tail -n 1) || :
  [[ ${disk_pct:-} =~ ^[0-9]+%$ ]] && disk_n=${disk_pct%\%}
  [[ ! -r /sys/class/thermal/thermal_zone0/temp ]] || { IFS= read -r temp_n < /sys/class/thermal/thermal_zone0/temp || :; }
  [[ $temp_n =~ ^[0-9]+$ ]] && temp="$((temp_n/1000)).$((temp_n%1000/100)) °C"
  if command -v vcgencmd >/dev/null 2>&1; then
    throttle=$(vcgencmd get_throttled 2>/dev/null) || :
  fi

  printf '\n  %s━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━%s\n' "$M_ORANGE" "$M_RESET"
  printf '  %s%sMUPIBOX%s %sNG%s\n' "$M_BOLD" "$M_ORANGE" "$M_RESET" "$M_BOLD" "$M_RESET"
  printf '  %s%s%s   %s%s%s\n' "$M_BOLD" "$HOSTNAME" "$M_RESET" "$M_MUTED" "$version" "$M_RESET"
  printf '  %s━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━%s\n' "$M_ORANGE" "$M_RESET"

  mupi__heading 'SYSTEM'
  mupi__row 'Device' "$model"
  mupi__row 'OS' "$os"
  mupi__row 'Uptime' "${days}d  ${hours}h  ${mins}m"
  mupi__row 'IP address' "$ip"
  mupi__row 'CPU temp' "$temp     $M_MUTED(load  $load1 / $load5 / $load15)$M_RESET"
  [[ $ip == 'not available' ]] || mupi__row 'Admin URL' "http://$ip:8090/"

  mupi__heading 'RESOURCES'
  if (( total > 0 )); then
    printf '  %s%-14s%s %s %3d%%  %d / %d MiB\n' "$M_MUTED" 'Memory' "$M_RESET" "$(mupi__bar "$mem_pct")" "$mem_pct" "$((memory_used/1024))" "$((total/1024))"
  fi
  printf '  %s%-14s%s %s %3s  %s / %s\n' "$M_MUTED" 'Disk /' "$M_RESET" "$(mupi__bar "$disk_n")" "${disk_pct:--}" "${disk_used:--}" "${disk_total:--}"

  mupi__heading 'SERVICES'
  printf '  Core   %s    Display   %s    Agent   %s\n' \
    "$(mupi__service mupibox-ng)" "$(mupi__service mupibox-ui)" "$(mupi__service mupibox-system-agent)"
  case $throttle in
    throttled=0x0) printf '  %-14s %sOK%s  %s(no undervoltage or throttling)%s\n' 'Power supply' "$M_GREEN" "$M_RESET" "$M_MUTED" "$M_RESET" ;;
    throttled=0x*) printf '  %-14s %sCHECK%s  %s (voltage / throttling flags)\n' 'Power supply' "$M_WARN" "$M_RESET" "$throttle" ;;
  esac

  mupi__heading 'MAINTENANCE'
  mupi__dietpi_upgrade
  if [[ -e /opt/mupibox-release/state/pending.json ]]; then
    mupi__row 'Release state' "$M_WARN Update/recovery is pending; check mupi-repair $M_RESET"
  fi
  printf '  %sUpdates%s  mupi-updates     %sRecovery%s   mupi-repair\n' "$M_ORANGE" "$M_RESET" "$M_ORANGE" "$M_RESET"
  printf '  %sNG%s       mupi-update      %sDietPi%s     mupi-dietpi-update\n' "$M_MUTED" "$M_RESET" "$M_MUTED" "$M_RESET"
  printf '  %sStatus%s   mupi-status      %sLogs%s       mupi-logs\n' "$M_MUTED" "$M_RESET" "$M_MUTED" "$M_RESET"
  printf '  %sHelp%s     mupi-help\n\n' "$M_MUTED" "$M_RESET"
}

mupi-status() {
  mupi__colors
  printf '\n%sMuPiBox NG / Service health%s\n' "$M_BOLD" "$M_RESET"
  local name
  for name in mupibox-ng mupibox-ui mupibox-system-agent; do
    printf '  %-23s %s\n' "$name" "$(mupi__service "$name")"
  done
  if [[ -e /opt/mupibox-release/state/pending.json ]]; then
    printf '  %sPending boot-confirmation/rollback state detected%s\n' "$M_WARN" "$M_RESET"
  fi
}

mupi-logs() {
  local topic=${1:-backend} svc
  case $topic in
    backend|ng) svc=mupibox-ng ;;
    ui|display) svc=mupibox-ui ;;
    agent|system) svc=mupibox-system-agent ;;
    *) printf 'Usage: mupi-logs [backend|ui|agent] [-f]\n' >&2; return 2 ;;
  esac
  if [[ ${2:-} == -f ]]; then
    if (( EUID == 0 )); then journalctl -u "$svc" -n 60 -f
    else sudo journalctl -u "$svc" -n 60 -f; fi
  else
    if (( EUID == 0 )); then journalctl -u "$svc" -n 60 --no-pager
    else sudo journalctl -u "$svc" -n 60 --no-pager; fi
  fi
}

# The update command may be invoked by users with optional CLI flags.
# shellcheck disable=SC2120
mupi-update() {
  local executable='/usr/local/bin/mupi-update'
  [[ -x $executable ]] || { printf 'MuPiBox updater is missing: %s\n' "$executable" >&2; return 127; }
  if (( EUID == 0 )); then "$executable" "$@"
  else sudo "$executable" "$@"; fi
}

# Keep MuPiBox release updates and DietPi OS updates separate.
# Both frontends are local: no extra daemon or network request on login.
# shellcheck disable=SC2120
mupi-dietpi-update() {
  if (( $# != 0 )); then
    printf 'Usage: mupi-dietpi-update (interactive only)\n' >&2
    return 2
  fi
  if [[ ! -t 0 ]]; then
    printf 'DietPi updates require an interactive terminal.\n' >&2
    return 2
  fi
  if [[ ! -x /boot/dietpi/dietpi-update ]]; then
    printf 'The official DietPi updater is not installed.\n' >&2
    return 127
  fi
  if [[ -e /opt/mupibox-release/state/pending.json ]]; then
    printf 'MuPiBox release confirmation/recovery is pending. Finish it first.\n' >&2
    return 1
  fi
  printf '\n  DietPi system update\n'
  printf '  This runs the official DietPi updater, not the MuPiBox updater.\n'
  printf '  System packages may change and a reboot may be required.\n'
  printf '  MuPiBox NG automatic rollback does NOT protect DietPi/OS updates.\n'
  printf '  Make a full system backup before continuing.\n\n'
  local answer
  read -r -p '  Type UPDATE to open DietPi updater: ' answer || return 1
  [[ $answer == UPDATE ]] || { printf '  Cancelled.\n'; return 0; }
  # Shared with the Admin OS/artifact updater; refuse concurrent operations.
  if (( EUID == 0 )); then
    flock -n /run/mupibox-ng-system-updates.lock /boot/dietpi/dietpi-update
  else
    sudo flock -n /run/mupibox-ng-system-updates.lock /boot/dietpi/dietpi-update
  fi
}

mupi-updates() {
  if (( $# != 0 )); then
    printf 'Usage: mupi-updates (interactive only)\n' >&2
    return 2
  fi
  if [[ ! -t 0 ]]; then
    printf 'Open mupi-updates in an interactive terminal.\n' >&2
    return 2
  fi
  mupi__colors
  local selection
  while :; do
    printf '\n  %sMuPiBox NG / Update center%s\n' "$M_ORANGE" "$M_RESET"
    printf '  1  Update MuPiBox NG (signed release, automatic rollback)\n'
    printf '  2  Update DietPi (OS update, no automatic rollback)\n'
    printf '  0  Exit\n\n'
    read -r -p '  Choose [0-2]: ' selection || return 0
    case $selection in
      1)
        if [[ -e /opt/mupibox-release/state/pending.json ]]; then
          printf '  A release confirmation/recovery cycle is pending.\n'
        else
          mupi-update
        fi
        ;;
      2) mupi-dietpi-update ;;
      0|q|Q) return 0 ;;
      *) printf '  Invalid selection.\n' ;;
    esac
  done
}

mupi__repair_diagnostics() {
  printf '\n  MuPiBox NG / Recovery diagnostics\n'
  printf '  Active release: %s\n' "$(mupi__version)"
  mupi-status
  printf '\n  Latest updater status:\n'
  if [[ -r /var/lib/mupibox-ng/updates/status.json ]]; then
    if command -v python3 >/dev/null 2>&1; then
      python3 - <<'PY'
import json
try:
    with open('/var/lib/mupibox-ng/updates/status.json', encoding='utf8') as f:
        status = json.load(f)
    for key in ('state','stage','current_version','target_version','message'):
        if status.get(key):
            print('    {:16s} {}'.format(key + ':', str(status[key])[:140]))
except (OSError, ValueError) as error:
    print('    Status unavailable:', error)
PY
    else
      printf '  See /var/lib/mupibox-ng/updates/status.json\n'
    fi
  else
    printf '  No update status found.\n'
  fi
  if [[ -e /opt/mupibox-release/state/pending.json ]]; then
    printf '\n  WARNING: Update/recovery is awaiting completion.\n'
    printf '  Do not modify release links or databases by hand.\n'
  fi
  printf '\n  Recent persistent update logs:\n'
  local path='/var/lib/mupibox-ng/updates/logs'
  if [[ -d $path ]]; then
    find "$path" -maxdepth 1 -type f -name '*.log' -printf '%f\n' 2>/dev/null | sort | tail -n 5
  fi
}

mupi__repair_confirm() {
  local reply
  [[ -t 0 ]] || { printf 'Interactive terminal required.\n' >&2; return 1; }
  read -r -p "$1 Type YES to continue: " reply
  [[ $reply == YES ]]
}

mupi-repair() {
  [[ -t 0 ]] || { printf 'Run mupi-repair in an interactive terminal.\n' >&2; return 1; }
  if (( EUID != 0 )); then
    # Open the same menu with privileges so protected update logs can be read.
    sudo env MUPI_NG_NO_BANNER=1 bash --noprofile --rcfile /usr/local/share/mupibox-ng/shell-init.bash -ic 'mupi-repair'
    return $?
  fi
  local choice script='/opt/mupibox-release/current/scripts/sync-runtime-systemd.sh'
  while :; do
    printf '\n  %sMuPiBox NG / Recovery center%s\n' "$M_ORANGE" "$M_RESET"
    printf '  1  View update and service diagnostics\n'
    printf '  2  View the latest persistent update log\n'
    printf '  3  Retry update (official signed updater)\n'
    printf '  4  Repair runtime integration (current release)\n'
    printf '  5  Switch to a previous published release (guided)\n'
    printf '  0  Exit\n\n'
    read -r -p '  Choose [0-5]: ' choice || return 0
    case $choice in
      1) mupi__repair_diagnostics ;;
      2)
        local logdir='/var/lib/mupibox-ng/updates/logs' newest=''
        newest=$(find "$logdir" -maxdepth 1 -name '*.log' -type f -printf '%T@ %p\n' 2>/dev/null | sort -rn | head -n 1)
        newest=${newest#* }
        if [[ -f $newest ]]; then
          printf '\n  Latest log: %s\n' "$newest"
          if (( EUID == 0 )); then
            if command -v less >/dev/null 2>&1; then tail -n 100 "$newest" | less -R
            else tail -n 100 "$newest"; fi
          else
            if command -v less >/dev/null 2>&1; then sudo tail -n 100 "$newest" | less -R
            else sudo tail -n 100 "$newest"; fi
          fi
        else
          printf '  No persistent update log found.\n'
        fi
        ;;
      3|4|5)
        if [[ -e /opt/mupibox-release/state/pending.json ]]; then
          printf '  A boot-confirmation/rollback cycle is pending.\n'
          printf '  Review diagnostics; do not start another update or recovery sync.\n'
          continue
        fi
        if [[ $choice == 4 ]]; then
          if [[ ! -f $script ]]; then
            printf '  Runtime repair script is not available in this release.\n'
            continue
          fi
          printf '  Reapply runtime units and dependencies from the active release.\n'
          printf '  Playback services may briefly restart. This does not reflash the OS.\n'
          mupi__repair_confirm '  Repair runtime integration?' || continue
          # Share the lock with Admin OS/artifact update jobs.
          if (( EUID == 0 )); then
            flock -n /run/mupibox-ng-system-updates.lock bash "$script" /opt/mupibox-release/current --post-boot
          else
            sudo flock -n /run/mupibox-ng-system-updates.lock bash "$script" /opt/mupibox-release/current --post-boot
          fi
          local rc=$?
          if (( rc == 0 )); then printf '  Runtime repair finished. Verify with mupi-status.\n'
          else printf '  Runtime repair failed (exit %d). Check mupi-logs.\n' "$rc"; fi
        else
          if [[ $choice == 3 ]]; then
            printf '  This starts the official updater with its automatic backup/rollback.\n'
            mupi__repair_confirm '  Retry the release update?' || continue
          else
            printf '  The updater can select a specific older signed release.\n'
            printf '  It creates a pre-update backup. Existing settings may need migration.\n'
            mupi__repair_confirm '  Open signed release history?' || continue
          fi
          mupi-update
        fi
        ;;
      0|q|Q) return 0 ;;
      *) printf '  Invalid selection.\n' ;;
    esac
  done
}

mupi-help() {
  printf '%s\n' \
    'MuPiBox NG / Terminal quick reference' \
    '  mupi-info                 Show device overview' \
    '  mupi-status               Check backend, display and agent' \
    '  mupi-updates              Choose MuPiBox NG or DietPi updates' \
    '  mupi-update               Open signed MuPiBox NG release updater' \
    '  mupi-dietpi-update        Run official DietPi update (no NG rollback)' \
    '  mupi-repair               Diagnose or recover after an update failure' \
    '  mupi-logs [backend|ui|agent] [-f]  Service log / live follow' \
    '  ll                        Detailed file listing' \
    '  https://docs.mupibox.de  Documentation'
}

alias ll='ls -lah --color=auto'
alias la='ls -A --color=auto'
mupi__colors
if [[ -n $M_ORANGE ]]; then
  PS1='\[\e[38;5;214m\]mupi\[\e[0m\] \u@\h:\w\$ '
else
  PS1='mupi \u@\h:\w\$ '
fi
if [[ -z ${MUPI_NG_BANNER_SEEN:-} && -z ${MUPI_NG_NO_BANNER:-} ]]; then
  export MUPI_NG_BANNER_SEEN=1
  mupi-info
fi
