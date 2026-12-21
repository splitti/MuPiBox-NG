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


def cooldown_elapsed(path, now):
    try:
        stamp = float(path.read_text(encoding="ascii").strip())
    except (OSError, ValueError):
        return True
    # A clock correction must not lock out the watchdog indefinitely.
    return now < stamp or now - stamp >= RESTART_COOLDOWN_SECONDS


def record_attempt(path, now):
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(f".{path.name}.{os.getpid()}.tmp")
    try:
        tmp.write_text(f"{now:.6f}\n", encoding="ascii")
        os.replace(tmp, path)
    finally:
        tmp.unlink(missing_ok=True)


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
        if not cooldown_elapsed(last_restart, now):
            return 0

        journal = run("journalctl", "-b", "0", "-u", SERVICE, f"--since=-{LOOKBACK_SECONDS}s",
                      "--output=json", "--no-pager", timeout=12)
        if not stalled(parse_player_events(journal, before[0]), now):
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
        run("systemctl", "--no-block", "--job-mode=fail", "restart", SERVICE)
        print(f"Sendspin watchdog: {REQUIRED_FAILURES} failed sync bursts; "
              f"queued restart for stalled {SERVICE} (pid {before[0]})", flush=True)
    except (OSError, subprocess.SubprocessError, ValueError) as exc:
        print(f"Sendspin watchdog: inspection/recovery failed: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
