"""Offline regression tests for Sendspin queue-stall recovery."""
import importlib.util
import json
from pathlib import Path
import tempfile
import time
import unittest
from unittest import mock

SRC = Path(__file__).resolve().parents[1] / "scripts" / "sendspin-watchdog.py"
spec = importlib.util.spec_from_file_location("sendspin_watchdog", SRC)
watchdog = importlib.util.module_from_spec(spec)
spec.loader.exec_module(watchdog)


def event(ts, message, pid=42):
    return json.dumps({
        "_PID": str(pid),
        "__REALTIME_TIMESTAMP": str(int(ts * 1_000_000)),
        "MESSAGE": message,
    })


class WatchdogTests(unittest.TestCase):
    def test_recovers_failing_sendspin_bursts_from_uploaded_case(self):
        # Diagnosed MuPiBox: 09:10:26, :36, :46, :56 all had zero valid samples.
        base = 1_800_000_000
        records = [
            event(base, "Stream starting: pcm 44100Hz 2ch 16bit"),
            event(base + 80, watchdog.FAILURE),
            event(base + 90, watchdog.FAILURE),
            event(base + 100, watchdog.FAILURE),
        ]
        records.append(event(base + 100, "Streaming state unrelated to sync", 99))
        events = watchdog.parse_player_events("\n".join(records), 42)
        self.assertTrue(watchdog.stalled(events, base + 105))

    def test_not_enough_failures(self):
        t = 500
        self.assertFalse(watchdog.stalled([(t, watchdog.FAILURE), (t + 10, watchdog.FAILURE)], t + 12))

    def test_spread_out_failures_are_not_consecutive(self):
        t = 500
        self.assertFalse(watchdog.stalled(
            [(t, watchdog.FAILURE), (t + 30, watchdog.FAILURE), (t + 60, watchdog.FAILURE)], t + 61
        ))

    def test_successful_cycle_between_failures_is_not_consecutive(self):
        t = 500
        # A success is not logged, but a 20s gap implies a missing cycle.
        self.assertFalse(watchdog.stalled(
            [(t, watchdog.FAILURE), (t + 20, watchdog.FAILURE),
             (t + 30, watchdog.FAILURE)], t + 31))

    def test_ignore_old_timeouts(self):
        t = 500
        self.assertFalse(watchdog.stalled(
            [(t, watchdog.FAILURE), (t + 10, watchdog.FAILURE), (t + 20, watchdog.FAILURE)], t + 50
        ))

    def test_new_connection_cancels_old_failure(self):
        t = 500
        events = [(t, watchdog.FAILURE),
                  (t + 10, "Handshake complete with server"),
                  (t + 20, watchdog.FAILURE),
                  (t + 30, watchdog.FAILURE)]
        self.assertFalse(watchdog.stalled(events, t + 31))

    def test_only_current_pid_counts(self):
        t = 500
        raw = "\n".join([event(t, watchdog.FAILURE, 11),
                         event(t + 10, watchdog.FAILURE, 11),
                         event(t + 20, watchdog.FAILURE, 22)])
        self.assertFalse(watchdog.stalled(watchdog.parse_player_events(raw, 22), t + 21))

    def test_active_state_and_pid_required(self):
        now = 123_000_000
        self.assertEqual(
            watchdog.active_pid_and_uptime(
                "ActiveState=active\nMainPID=42\nActiveEnterTimestampMonotonic=72000000\n", now),
            (42, 51),
        )
        self.assertIsNone(watchdog.active_pid_and_uptime(
            "ActiveState=inactive\nMainPID=42\nActiveEnterTimestampMonotonic=72000000\n", now))
        self.assertIsNone(watchdog.active_pid_and_uptime(
            "ActiveState=active\nMainPID=0\nActiveEnterTimestampMonotonic=72000000\n", now))

    def test_cooldown_and_atomic_record(self):
        with tempfile.TemporaryDirectory() as folder:
            dest = Path(folder) / "last-restart"
            self.assertTrue(watchdog.cooldown_elapsed(dest, 1000))
            watchdog.record_attempt(dest, 1000)
            self.assertFalse(watchdog.cooldown_elapsed(dest, 1200))
            self.assertTrue(watchdog.cooldown_elapsed(dest, 1300))
            self.assertTrue(watchdog.cooldown_elapsed(dest, 500))  # corrected clock

    def test_end_to_end_skips_service_intentionally_stopped(self):
        with mock.patch.object(watchdog, "run", return_value=(
            "ActiveState=inactive\nMainPID=0\nActiveEnterTimestampMonotonic=0\n"
        )) as command:
            self.assertEqual(watchdog.main(), 0)
            self.assertEqual(command.call_count, 1)

    def test_end_to_end_restarts_only_once_after_three_failures(self):
        now = time.time()
        mono = time.monotonic_ns() // 1000
        state = (f"ActiveState=active\nMainPID=420\n"
                 f"ActiveEnterTimestampMonotonic={mono - 120_000_000}\n")
        journal = "\n".join(event(now - offset, watchdog.FAILURE, 420)
                            for offset in (27, 17, 7))
        calls = []
        restart = ("systemctl", "--no-block", "--job-mode=fail", "restart", watchdog.SERVICE)

        def execute(*args, **_kwargs):
            calls.append(args)
            if args[:2] == ("systemctl", "show"):
                return state
            if args[0] == "journalctl":
                return journal
            if args == restart:
                return ""
            raise AssertionError(args)

        with tempfile.TemporaryDirectory() as folder:
            with mock.patch.object(watchdog, "run", side_effect=execute), \
                 mock.patch.dict("os.environ", {"STATE_DIRECTORY": folder}):
                self.assertEqual(watchdog.main(), 0)
                self.assertTrue((Path(folder) / "last-restart").exists())
                self.assertIn(restart, calls)
                self.assertTrue(any(c[:3] == ("journalctl", "-b", "0") for c in calls))
                calls.clear()
                self.assertEqual(watchdog.main(), 0)
                self.assertNotIn(restart, calls)

    def test_end_to_end_does_not_restart_if_pid_changed(self):
        now = time.time()
        mono = time.monotonic_ns() // 1000
        states = iter([
            (f"ActiveState=active\nMainPID=420\n"
             f"ActiveEnterTimestampMonotonic={mono-120_000_000}\n"),
            (f"ActiveState=active\nMainPID=421\n"
             f"ActiveEnterTimestampMonotonic={mono-120_000_000}\n"),
        ])
        journal = "\n".join(event(now-offset, watchdog.FAILURE, 420)
                            for offset in (27, 17, 7))
        def execute(*args, **_kwargs):
            if args[:2] == ("systemctl", "show"):
                return next(states)
            if args[0] == "journalctl":
                return journal
            raise AssertionError(f"Unexpected: {args}")

        with tempfile.TemporaryDirectory() as folder:
            with mock.patch.object(watchdog, "run", side_effect=execute), \
                 mock.patch.dict("os.environ", {"STATE_DIRECTORY": folder}):
                self.assertEqual(watchdog.main(), 0)
                self.assertFalse((Path(folder) / "last-restart").exists())


if __name__ == "__main__":
    unittest.main()
