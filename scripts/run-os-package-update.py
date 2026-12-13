#!/usr/bin/env python3
"""Privileged, fixed-action APT maintenance worker for MuPiBox-NG.

Only systemd invokes this entry point. No commands/arguments are supplied by
the browser: check, upgrade and full-upgrade are the complete allow-list.
APT removal is forbidden for *both* installation modes.
"""
import fcntl
import grp
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
import urllib.request

STATE_DIR = Path("/var/lib/mupibox-os-updates")
LOCK_FILE = Path("/run/mupibox-ng-system-updates.lock")
APT = "/usr/bin/apt-get"
OPTIONS = [
    "-o", "DPkg::Lock::Timeout=600",
    "-o", "Dpkg::Options::=--force-confdef",
    "-o", "Dpkg::Options::=--force-confold",
]
MODES = ("check", "upgrade", "full-upgrade")
PREVIEW_LIFETIME = 1800
STATE_FILE = STATE_DIR / "status.json"
PREVIEW_FILE = STATE_DIR / "preview.json"
LOG_FILE = STATE_DIR / "apt.log"


def safe_write(path, payload):
    temporary = path.with_suffix(path.suffix + ".tmp")
    with temporary.open("w", encoding="utf-8") as handle:
        json.dump(payload, handle, ensure_ascii=False)
        handle.write("\n")
    os.chmod(temporary, 0o640)
    os.chown(temporary, 0, grp.getgrnam("mupibox").gr_gid)
    temporary.replace(path)


def load_json(path):
    try:
        with path.open(encoding="utf-8") as handle:
            return json.load(handle)
    except (OSError, json.JSONDecodeError):
        return None


def status(mode, state, step, progress, **details):
    data = {"mode": mode, "state": state, "step": step,
            "progress": progress, "updated_at": int(time.time())}
    data.update(details)
    safe_write(STATE_FILE, data)


def simulate_result(output):
    """APT -s: Inst = install/upgrade, Remv = remove (also for dependencies)."""
    installs = re.findall(r"^Inst (\S+)", output, re.MULTILINE)
    removals = re.findall(r"^Remv (\S+)", output, re.MULTILINE)
    return {"count": len(installs), "packages": installs[:80],
            "remove_count": len(removals), "remove_packages": removals[:80]}


def run_apt(args, log, on_line=None):
    env = dict(os.environ, DEBIAN_FRONTEND="noninteractive", LC_ALL="C",
               APT_LISTCHANGES_FRONTEND="none", NEEDRESTART_MODE="l")
    command = [APT, *OPTIONS, *args]
    log.write("$ apt-get " + " ".join(args) + "\n")
    log.flush()
    output = []
    with subprocess.Popen(command, stdout=subprocess.PIPE,
                          stderr=subprocess.STDOUT, text=True,
                          errors="replace", env=env) as process:
        for line in process.stdout:
            log.write(line)
            log.flush()  # Browser can read progress while APT is running.
            output.append(line)
            if on_line is not None:
                on_line(line)
        return_code = process.wait()
    log.write("\nExit status: " + str(return_code) + "\n")
    log.flush()
    if return_code:
        raise RuntimeError("APT command failed (exit " + str(return_code) + "): " + " ".join(args))
    return "".join(output)


def os_info():
    distro = ""
    try:
        for line in Path("/etc/os-release").read_text(encoding="utf-8").splitlines():
            if line.startswith("PRETTY_NAME="):
                distro = line.partition("=")[2].strip('"')
                break
    except OSError:
        pass
    dietpi = ""
    for file in ("/boot/dietpi/.version", "/boot/firmware/dietpi/.version"):
        try:
            properties = dict(line.split("=", 1) for line in Path(file).read_text().splitlines()
                              if "=" in line)
            if "G_DIETPI_VERSION_CORE" in properties:
                dietpi = ".".join(properties[k].strip('"') for k in
                                  ("G_DIETPI_VERSION_CORE", "G_DIETPI_VERSION_SUB")
                                  if k in properties)
                break
        except OSError:
            pass
    return {"debian": distro, "dietpi": dietpi}



# The appliance has an independent Qt maintenance screen. Use the same update
# display as release installation, but keep APT status in its own directory.
# This display is best-effort: APT and its durable status never depend on Qt.
META_FILE = Path("/var/lib/mupibox-ng/updates/display-meta.json")


def begin_maintenance_display():
    meta = {"theme": "modern-dark", "language": "de", "mode": "os"}
    try:
        with urllib.request.urlopen("http://127.0.0.1:8090/api/info", timeout=2) as response:
            info = json.load(response)
        meta["theme"] = info.get("theme") or "modern-dark"
        meta["language"] = info.get("language") or "de"
    except (OSError, ValueError, TimeoutError):
        pass

    # The existing updater owns this file on release updates; the shared
    # flock keeps the two maintenance operations mutually exclusive.
    META_FILE.parent.mkdir(parents=True, exist_ok=True)
    safe_write(META_FILE, meta)
    was_active = subprocess.run(
        ["/usr/bin/systemctl", "is-active", "--quiet", "mupibox-ui.service"],
        check=False, timeout=8).returncode == 0
    if not was_active:
        return False
    # Before the Qt handover, thaw a frozen screen (display standby).
    subprocess.run(["/usr/bin/systemctl", "thaw", "mupibox-ui.service"],
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                   check=False, timeout=8)
    try:
        stopped = subprocess.run(
            ["/usr/bin/systemctl", "stop", "mupibox-ui.service"],
            check=False, timeout=30).returncode == 0
        if not stopped:
            raise RuntimeError("cannot stop regular Qt display")
        started = subprocess.run(
            ["/usr/bin/systemctl", "start", "mupibox-update-display.service"],
            check=False, timeout=30).returncode == 0
        if not started:
            raise RuntimeError("independent maintenance display could not start")
        return True
    except (OSError, subprocess.SubprocessError, RuntimeError) as exc:
        print("Maintenance display unavailable:", exc, file=sys.stderr)
        subprocess.run(["/usr/bin/systemctl", "start", "mupibox-ui.service"],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                       check=False, timeout=30)
        return False


def end_maintenance_display(active, mode):
    if not active:
        return
    # Let someone at the box see the outcome, including failures. The admin
    # page keeps the result afterwards; the touch UI returns automatically.
    time.sleep(4 if mode == "check" else 6)
    subprocess.run(["/usr/bin/systemctl", "stop", "mupibox-update-display.service"],
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                   check=False, timeout=30)
    subprocess.run(["/usr/bin/systemctl", "start", "mupibox-ui.service"],
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                   check=False, timeout=40)

def main(mode):
    if os.geteuid() != 0:
        raise RuntimeError("APT worker requires root")
    if mode not in MODES:
        raise ValueError("invalid update mode")

    STATE_DIR.mkdir(parents=True, exist_ok=True)
    os.chmod(STATE_DIR, 0o750)
    # The unprivileged API belongs to the mupibox group; status and logs are
    # readable but cannot be altered by it.
    os.chown(STATE_DIR, 0, grp.getgrnam("mupibox").gr_gid)
    with LOCK_FILE.open("a+") as lock:
        try:
            fcntl.flock(lock.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise RuntimeError("another OS package operation is already running")

        for path in (STATE_FILE, PREVIEW_FILE, LOG_FILE):
            if path.exists():
                os.chown(path, 0, grp.getgrnam("mupibox").gr_gid)

        display_started = False
        try:
            status(mode, "running", "Paketverwaltung wird vorbereitet", 1)
            try:
                display_started = begin_maintenance_display()
            except (OSError, ValueError, subprocess.SubprocessError) as exc:
                # Screen failures must never block security package maintenance.
                print("Maintenance display unavailable:", exc, file=sys.stderr)
            with LOG_FILE.open("w", encoding="utf-8") as log:
                os.chown(LOG_FILE, 0, grp.getgrnam("mupibox").gr_gid)
                os.chmod(LOG_FILE, 0o640)
                try:
                    if mode != "check":
                        preview = load_json(PREVIEW_FILE)
                        if not preview or time.time() - preview.get("checked_at", 0) > PREVIEW_LIFETIME:
                            raise RuntimeError("Package preview is missing or older than 30 minutes; check again")
                        plan_key = "upgrade" if mode == "upgrade" else "full_upgrade"
                        if preview.get(plan_key, {}).get("remove_count", 0):
                            raise RuntimeError("This update would remove packages; operation refused")
                        # One preview authorizes one run only, even if APT fails.
                        PREVIEW_FILE.unlink(missing_ok=True)
                    if mode == "check":
                        # A failed refresh must never leave yesterday's proposal
                        # installable from the Admin page.
                        PREVIEW_FILE.unlink(missing_ok=True)
                        status(mode, "running", "Paketlisten aktualisieren", 10)
                        run_apt(["update"], log)
                        status(mode, "running", "Standard-Upgrade simulieren", 40)
                        upgrade = simulate_result(run_apt(["-s", "upgrade"], log))
                        status(mode, "running", "Erweitertes Upgrade simulieren", 75)
                        full_upgrade = simulate_result(run_apt(["-s", "dist-upgrade"], log))
                        preview = {"checked_at": int(time.time()), "upgrade": upgrade,
                                   "full_upgrade": full_upgrade, **os_info()}
                        safe_write(PREVIEW_FILE, preview)
                        os.chown(PREVIEW_FILE, 0, grp.getgrnam("mupibox").gr_gid)
                        status(mode, "ready", "Paketprüfung abgeschlossen", 100, preview=preview)
                    else:
                        action = "upgrade" if mode == "upgrade" else "dist-upgrade"
                        status(mode, "running", "Paketplan erneut prüfen", 15)
                        live = simulate_result(run_apt(["-s", action], log))
                        if live["remove_count"]:
                            raise RuntimeError("Packages would be removed; update blocked: " +
                                               ", ".join(live["remove_packages"][:12]))
                        status(mode, "running", "Pakete installieren", 35)
                        progress_count = 0

                        def installing(line):
                            nonlocal progress_count
                            if line.startswith(("Unpacking ", "Setting up ")):
                                progress_count += 1
                                name = line.split(" ", 2)[1].rstrip(":")
                                estimated = min(92, 35 + int(57 * progress_count / max(1, 2 * live["count"])))
                                status(mode, "running", "Installiere " + name, estimated)

                        # --no-remove remains an independent last-line safeguard
                        # even if repositories change between simulation and install.
                        run_apt(["-y", "--no-remove", action], log, on_line=installing)
                        reboot = Path("/run/reboot-required").exists()
                        status(mode, "completed", "Paketaktualisierung abgeschlossen", 100,
                               changed=live["count"], reboot_required=reboot,
                               reboot_recommended=live["count"] > 0)
                        # A completed install invalidates the old package plan.
                        PREVIEW_FILE.unlink(missing_ok=True)
                except Exception as exc:
                    status(mode, "failed", "APT fehlgeschlagen", None, error=str(exc))
                    raise

        finally:
            end_maintenance_display(display_started, mode)

if __name__ == "__main__":
    if len(sys.argv) != 2 or sys.argv[1] not in MODES:
        raise SystemExit("Usage: run-os-package-update.py check|upgrade|full-upgrade")
    try:
        main(sys.argv[1])
    except Exception as exc:
        print(str(exc), file=sys.stderr)
        raise SystemExit(1)
