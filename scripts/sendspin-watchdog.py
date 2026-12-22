#!/usr/bin/env python3
"""Recover a live but stalled Sendspin process without restarting unrelated audio.

Sendspin-go v1.8.2 can stop reading websocket traffic when the audio receive
channel is blocked. It then emits successive "Burst produced 0 valid samples"
messages while its process remains active (and Restart=on-failure cannot help).
This is a conservative backstop, not a replacement for fixing the upstream
WebSocket/audio backpressure bug.
"""
import json
import os
from pathlib import Path
import subprocess
import sys
import time

SERVICE = "mupibox-sendspin.service"
FAILURE = "Burst produced 0 valid samples; filter not updated"
# The player runs a sync burst every 10s; three close-together total failures
# indicate a sustained loss of the control channel, not one lost packet.
REQUIRED_FAILURES = 3
LOOKBACK_SECONDS = 65
MAX_FAILURE_GAP_SECONDS = 18
MAX_LAST_FAILURE_AGE_SECONDS = 22
MIN_SERVICE_UPTIME_SECONDS = 45
RESTART_COOLDOWN_SECONDS = 300
# Restarts that do not help are repeated ever more rarely, up to once an hour.
MAX_RESTART_COOLDOWN_SECONDS = 3600
# A queued restart counts as a recovery only once the new process has
# connected. After this time the result is reported as unconfirmed.
CONFIRM_SECONDS = 900
RECOVERY = ("Handshake complete with server", "Reconnect: connected to", "Connected to server:")


def run(*argv, timeout=8):
    return subprocess.run(argv, text=True, capture_output=True, check=True, timeout=timeout).stdout


def active_pid_and_uptime(show, now_monotonic_us):
    props = dict(line.split("=", 1) for line in show.splitlines() if "=" in line)
    if props.get("ActiveState") != "active":
        return None
    try:
        pid = int(props.get("MainPID", "0"))
        started = int(props.get("ActiveEnterTimestampMonotonic", "0"))
    except ValueError:
        return None
    if pid <= 0 or started <= 0:
        return None
    return pid, (now_monotonic_us - started) / 1_000_000


def parse_player_events(journal, pid):
    """Use JSON journal metadata, never grep unrelated systemd or older PIDs."""
    events = []
    for line in journal.splitlines():
        try:
            record = json.loads(line)
            if int(record.get("_PID", -1)) != pid:
                continue
            ts = int(record["__REALTIME_TIMESTAMP"]) / 1_000_000
            message = str(record.get("MESSAGE", ""))
        except (ValueError, TypeError, KeyError, json.JSONDecodeError):
            continue
        events.append((ts, message))
    return sorted(events)


def stalled(events, now):
    failures = [ts for ts, message in events if FAILURE in message and ts <= now]
    if len(failures) < REQUIRED_FAILURES:
        return False
    recent = failures[-REQUIRED_FAILURES:]
    if now - recent[-1] > MAX_LAST_FAILURE_AGE_SECONDS:
        return False
    if any(next_time - previous > MAX_FAILURE_GAP_SECONDS
           for previous, next_time in zip(recent, recent[1:])):
        return False
    # A successful handshake or reconnect after the failed bursts cancels the
    # alert. This also prevents recovery from a replaced WebSocket session.
    if any(ts > recent[0] and any(signal in message for signal in RECOVERY)
           for ts, message in events):
        return False
    return True


def cooldown_elapsed(path, now, seconds=RESTART_COOLDOWN_SECONDS):
    try:
        stamp = float(path.read_text(encoding="ascii").strip())
    except (OSError, ValueError):
        return True
    # A clock correction must not lock out the watchdog indefinitely.
    return now < stamp or now - stamp >= seconds


def write_atomic(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(f".{path.name}.{os.getpid()}.tmp")
    try:
        tmp.write_text(text, encoding="ascii")
        os.replace(tmp, path)
    finally:
        tmp.unlink(missing_ok=True)


def record_attempt(path, now):
    write_atomic(path, f"{now:.6f}\n")


def load_recovery(path):
    """The last queued restart whose success is not known yet, if any."""
    try:
        data = json.loads(path.read_text(encoding="ascii"))
        return {"pid": int(data["pid"]), "queued": float(data["queued"]),
                "attempts": max(1, int(data["attempts"])), "open": bool(data["open"])}
    except (OSError, ValueError, TypeError, KeyError):
        return None


def restart_cooldown(recovery):
    if recovery is None:
        return RESTART_COOLDOWN_SECONDS
    doubled = RESTART_COOLDOWN_SECONDS * 2 ** min(recovery["attempts"] - 1, 10)
    return min(doubled, MAX_RESTART_COOLDOWN_SECONDS)


def check_recovery(path, recovery, pid, uptime, events, now):
    """Report once whether the queued restart really brought the player back."""
    connected = [ts for ts, message in events if any(signal in message for signal in RECOVERY)]
    failed = [ts for ts, message in events if FAILURE in message]
    if pid != recovery["pid"] and connected and (not failed or failed[-1] < connected[-1]):
        print(f"Sendspin watchdog: recovery confirmed, {SERVICE} runs as pid {pid} "
              f"for {uptime:.0f} s and is connected", flush=True)
        path.unlink(missing_ok=True)
        return None
    if now < recovery["queued"]:
        # The clock was set back, so the elapsed time is unknown: wait anew.
        recovery = {**recovery, "queued": now}
        write_atomic(path, json.dumps(recovery))
    if now - recovery["queued"] < CONFIRM_SECONDS:
        return recovery
    reason = "was not replaced" if pid == recovery["pid"] else "has not connected"
    print(f"Sendspin watchdog: restart {recovery['attempts']} did not help, pid {pid} {reason}; "
          f"next attempt not before {restart_cooldown(recovery) // 60} min after it", flush=True)
    recovery = {**recovery, "open": False}
    write_atomic(path, json.dumps(recovery))
    return recovery


def main():
    try:
        before = active_pid_and_uptime(
            run("systemctl", "show", SERVICE,
                "--property=ActiveState,MainPID,ActiveEnterTimestampMonotonic"),
            time.monotonic_ns() // 1000,
        )
        if before is None or before[1] < MIN_SERVICE_UPTIME_SECONDS:
            return 0

        now = time.time()
        state_dir = Path(os.environ.get("STATE_DIRECTORY", "/var/lib/mupibox-sendspin-watchdog").split(":")[0])
        last_restart = state_dir / "last-restart"
        recovery_path = state_dir / "recovery.json"
        recovery = load_recovery(recovery_path)
        checking = recovery is not None and recovery["open"]
        may_restart = cooldown_elapsed(last_restart, now, restart_cooldown(recovery))
        if not checking and not may_restart:
            return 0

        # The new process reports its connection right after its start.
        lookback = LOOKBACK_SECONDS
        if checking:
            lookback = max(lookback, int(min(before[1], CONFIRM_SECONDS)) + 5)
        journal = run("journalctl", "-b", "0", "-u", SERVICE, f"--since=-{lookback}s",
                      "--output=json", "--no-pager", timeout=12)
        events = parse_player_events(journal, before[0])
        if checking:
            recovery = check_recovery(recovery_path, recovery, *before, events, now)
        if not may_restart or not stalled(events, now):
            return 0

        # A concurrent admin restart/update/intentional stop takes precedence.
        after = active_pid_and_uptime(
            run("systemctl", "show", SERVICE,
                "--property=ActiveState,MainPID,ActiveEnterTimestampMonotonic"),
            time.monotonic_ns() // 1000,
        )
        if after is None or after[0] != before[0]:
            return 0

        # Record before restarting so a failed restart cannot cause a loop.
        record_attempt(last_restart, now)
        # systemd owns the stop and start deadlines. Wait only for it to
        # accept the job, and preserve any conflicting job already queued.
        try:
            run("systemctl", "--no-block", "--job-mode=fail", "restart", SERVICE)
        except subprocess.CalledProcessError:
            job = run("systemctl", "show", SERVICE, "--property=Job", "--value").strip()
            if job in ("", "0"):
                raise
            print(f"Sendspin watchdog: {SERVICE} is already being stopped or restarted "
                  f"(job {job}); leaving that alone", flush=True)
            return 0
        attempts = recovery["attempts"] + 1 if recovery else 1
        write_atomic(recovery_path, json.dumps(
            {"pid": before[0], "queued": now, "attempts": attempts, "open": True}))
        print(f"Sendspin watchdog: {REQUIRED_FAILURES} failed sync bursts; "
              f"queued restart {attempts} for stalled {SERVICE} (pid {before[0]})", flush=True)
    except (OSError, subprocess.SubprocessError, ValueError) as exc:
        print(f"Sendspin watchdog: inspection/recovery failed: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
