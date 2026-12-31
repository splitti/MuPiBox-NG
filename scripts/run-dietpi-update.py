#!/usr/bin/env python3
"""Fixed, privileged DietPi update worker. Only invoked by a systemd template."""
import fcntl
import grp
import json
import os
import re
from pathlib import Path
import subprocess
import urllib.request
import sys
import tempfile
import time

STATE = Path("/var/lib/mupibox-dietpi-updates")
LOCK = Path("/run/mupibox-ng-system-updates.lock")
UPDATER = Path("/boot/dietpi/dietpi-update")
SERVICES = Path("/boot/dietpi/dietpi-services")
PENDING = Path("/opt/mupibox-release/state/pending.json")
VERSION = Path("/boot/dietpi/.version")
AVAILABLE = Path("/run/dietpi/.update_available")
META = Path("/var/lib/mupibox-ng/updates/display-meta.json")

def installed_version():
    try:
        values = {}
        for line in VERSION.read_text().splitlines():
            if "=" in line:
                key, val = line.split("=", 1)
                values[key] = val.strip()
        return ".".join(values[key] for key in (
            "G_DIETPI_VERSION_CORE", "G_DIETPI_VERSION_SUB", "G_DIETPI_VERSION_RC"
        ))
    except (OSError, KeyError):
        return ""

def atomic_status(mode, state, step, error="", target=""):
    data = {"mode": mode, "state": state, "step": step,
            "updated_at": int(time.time()), "error": error, "target_version": target}
    path = STATE / "status.json"
    temp = STATE / "status.json.tmp"
    with temp.open("w") as handle:
        json.dump(data, handle)
        handle.write("\n")
    os.chown(temp, 0, grp.getgrnam("mupibox").gr_gid)
    os.chmod(temp, 0o640)
    temp.replace(path)

def begin_maintenance_display():
    """Switch to the existing independent MuPiBox Qt update display.

    Display failures must never abort the official DietPi update.
    """
    meta = {"theme": "modern-dark", "language": "en", "mode": "dietpi"}
    try:
        with urllib.request.urlopen("http://127.0.0.1:8090/api/info", timeout=2) as response:
            info = json.load(response)
        meta["theme"] = info.get("theme") or meta["theme"]
        meta["language"] = info.get("language") or meta["language"]
    except (OSError, ValueError, TimeoutError):
        pass
    META.parent.mkdir(parents=True, exist_ok=True)
    temporary = META.with_suffix(".json.tmp")
    with temporary.open("w", encoding="utf-8") as file:
        json.dump(meta, file)
        file.write("\n")
    os.chown(temporary, 0, grp.getgrnam("mupibox").gr_gid)
    os.chmod(temporary, 0o640)
    temporary.replace(META)

    def systemctl(*args, timeout=30):
        return subprocess.run(["/usr/bin/systemctl", *args], check=False,
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                              timeout=timeout).returncode == 0

    if not systemctl("is-active", "--quiet", "mupibox-ui.service", timeout=8):
        return False
    systemctl("thaw", "mupibox-ui.service", timeout=8)
    try:
        if not systemctl("stop", "mupibox-ui.service"):
            raise RuntimeError("regular display could not be stopped")
        if not systemctl("start", "mupibox-update-display.service"):
            raise RuntimeError("independent maintenance display could not be started")
        return True
    except (OSError, RuntimeError, subprocess.SubprocessError) as error:
        print("DietPi maintenance display unavailable:", error, file=sys.stderr)
        systemctl("start", "mupibox-ui.service", timeout=40)
        return False


def end_maintenance_display(active, mode):
    if not active:
        return
    # Leave the outcome on screen briefly; restore the regular touchscreen.
    time.sleep(4 if mode == "check" else 6)
    for args, timeout in ((["stop", "mupibox-update-display.service"], 30),
                          (["start", "mupibox-ui.service"], 40)):
        try:
            subprocess.run(["/usr/bin/systemctl", *args], check=False,
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                           timeout=timeout)
        except (OSError, subprocess.SubprocessError) as error:
            print("DietPi display restore warning:", error, file=sys.stderr)


def restart_stopped_services(output):
    """DietPi stops cron, file sharing and network discovery before an update.

    It starts them again only after success, so do that after a failure.
    """
    try:
        subprocess.run([str(SERVICES), "start"], check=False, stdin=subprocess.DEVNULL,
                       stdout=output, stderr=subprocess.STDOUT, timeout=180,
                       env=dict(os.environ, TERM="dumb"))
    except (OSError, subprocess.SubprocessError) as error:
        print("DietPi services could not be started again:", error, file=output)


def run_official_updater(output, mode, target):
    """DietPi's own apt-get calls give up at once while another package
    installation holds the lock; let them wait for it instead."""
    with tempfile.NamedTemporaryFile("w", prefix="mupibox-apt-", suffix=".conf") as config:
        config.write('DPkg::Lock::Timeout "600";\n')
        config.flush()
        return stream_official_updater(output, mode, target, config.name)


def stream_official_updater(output, mode, target, apt_config):
    """Stream actual DietPi phases to the touchscreen/Admin; never invent %s."""
    env = dict(os.environ, DEBIAN_FRONTEND="noninteractive", TERM="dumb", APT_CONFIG=apt_config)
    command = [str(UPDATER), "2" if mode == "check" else "1"]
    last_phase = ""
    with subprocess.Popen(command, stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                          env=env, text=True, errors="replace", bufsize=1) as process:
        for line in process.stdout:
            output.write(line)
            output.flush()
            # DietPi prints its canonical phase headings as ` Phase: ...`.
            # Avoid echoing package contents or arbitrary log lines to Admin.
            clean = re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", line).strip()
            if clean.startswith("Phase: "):
                phase = clean[7:][:130]
                if phase and phase != last_phase:
                    atomic_status(mode, "running", phase, target=target)
                    last_phase = phase
        return process.wait()


def main():
    if len(sys.argv) != 2 or sys.argv[1] not in ("check", "install"):
        raise SystemExit("Usage: run-dietpi-update.py check|install")
    mode = sys.argv[1]
    if os.geteuid():
        raise SystemExit("DietPi update worker requires root")
    STATE.mkdir(mode=0o750, parents=True, exist_ok=True)
    os.chown(STATE, 0, grp.getgrnam("mupibox").gr_gid)
    with LOCK.open("a+") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise SystemExit("Another MuPiBox/Debian update is currently active")
        if not UPDATER.is_file() or not os.access(UPDATER, os.X_OK):
            raise SystemExit("Official DietPi updater unavailable")
        if PENDING.exists():
            raise SystemExit("MuPiBox release confirmation or rollback pending")
        target = ""
        if mode == "install":
            current = installed_version()
            try:
                latest = AVAILABLE.read_text().strip()
            except OSError:
                latest = ""
            if (not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", latest)
                    or not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", current)
                    or tuple(map(int, latest.split("."))) <= tuple(map(int, current.split(".")))):
                raise SystemExit("No newer DietPi release in local update cache")
            target = latest
        log = STATE / "dietpi.log"
        with log.open("w") as out:
            os.chown(log, 0, grp.getgrnam("mupibox").gr_gid)
            os.chmod(log, 0o640)
            out.write(f"MuPiBox DietPi {mode}: {time.strftime('%Y-%m-%d %H:%M:%S')}\n")
            out.flush()
            atomic_status(mode, "running", "Checking official DietPi releases" if mode == "check" else "Installing official DietPi update", target=target)
            display_started = False
            try:
                try:
                    display_started = begin_maintenance_display()
                except (OSError, ValueError, subprocess.SubprocessError) as error:
                    print("DietPi maintenance display unavailable:", error, file=out)
                result = run_official_updater(out, mode, target)
                if result:
                    if mode == "install":
                        restart_stopped_services(out)
                    atomic_status(mode, "failed", "DietPi updater returned an error", f"Exit code {result}; see log", target=target)
                    return result
                atomic_status(mode, "completed", "DietPi check finished" if mode == "check" else "DietPi update finished; check whether a reboot is required", target=target)
                return 0
            except Exception as error:
                atomic_status(mode, "failed", "DietPi update could not be started", str(error), target=target)
                return 1
            finally:
                end_maintenance_display(display_started, mode)

if __name__ == "__main__":
    sys.exit(main())
