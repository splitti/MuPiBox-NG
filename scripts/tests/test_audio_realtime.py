"""Regression coverage without changing the host's audio services."""
import configparser
from pathlib import Path
import subprocess
import unittest

ROOT = Path(__file__).resolve().parents[2]


class AudioRealtimeTests(unittest.TestCase):
    def unit(self, name):
        unit = configparser.ConfigParser(strict=False, interpolation=None)
        unit.read(ROOT / "deploy" / f"mupibox-{name}.service")
        return unit["Service"]

    def test_realtime_grant_is_scoped_and_bounded(self):
        pipewire = self.unit("pipewire")
        self.assertEqual(pipewire["LimitRTPRIO"], "88")
        self.assertEqual(pipewire["LimitRTTIME"], "1s:2s")
        self.assertEqual(pipewire["User"], "mupibox")
        for name in ("pipewire", "sendspin"):
            unit = self.unit(name)
            self.assertEqual(unit["NoNewPrivileges"], "true")
            self.assertNotIn("CPUSchedulingPolicy", unit)
            self.assertNotIn("AmbientCapabilities", unit)
        sendspin = self.unit("sendspin")
        self.assertNotIn("LimitRTPRIO", sendspin)
        self.assertEqual(sendspin["Nice"], "-5")

    def run_repair(self, missing=0, apt_fail=0, rtkit_fail=0):
        source = (ROOT / "scripts/sync-runtime-dependencies.sh").read_text()
        function = source.split("ensure_pipewire_audio() {", 1)[1].split(
            "\n}\n", 1
        )[0]
        script = r"""
dpkg-query() {
    if [[ "$MISSING" == 1 && "${*: -1}" == rtkit ]]; then return 1; fi
    echo 'install ok installed'
}
apt-get() { echo "apt: $*"; return "$APT_FAIL"; }
systemctl() { echo "systemctl: $*"; return "$RTKIT_FAIL"; }
pw-loopback() { :; }
pw-record() { :; }
wpctl() { :; }
"""
        return subprocess.run(
            ["bash", "-c", f"MISSING={missing}; APT_FAIL={apt_fail}; "
             f"RTKIT_FAIL={rtkit_fail}\n{script}\n"
             f"ensure_pipewire_audio() {{{function}\n}}\nensure_pipewire_audio"],
            capture_output=True, text=True, check=False,
        )

    def test_installed_rtkit_is_started_without_apt(self):
        result = self.run_repair()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("apt:", result.stdout)
        self.assertIn("systemctl: start rtkit-daemon.service", result.stdout)

    def test_missing_rtkit_is_installed_and_started(self):
        result = self.run_repair(missing=1)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("apt: install -y --no-install-recommends", result.stdout)
        self.assertIn("rtkit", result.stdout)
        self.assertIn("systemctl: start rtkit-daemon.service", result.stdout)

    def test_failed_install_is_not_silently_ignored(self):
        result = self.run_repair(missing=1, apt_fail=1)
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("systemctl:", result.stdout)

    def test_masked_or_failed_rtkit_reports_failure(self):
        self.assertNotEqual(self.run_repair(rtkit_fail=1).returncode, 0)


if __name__ == "__main__":
    unittest.main()
