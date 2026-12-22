"""Regression tests: no live interface, DHCP or system package modifications."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]


class GuardTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.state = self.root / "state"
        self.state.mkdir()
        self.env = dict(os.environ, PATH=f"{self.bin}:{os.environ['PATH']}",
                        FIXTURE=str(self.root), WPA_ID="0")
        self.script("wpa_action", (ROOT / "scripts/wpa_action_guard.sh").read_text()
                    .replace("/run/mupibox-ng-wpa.", str(self.state / "wpa.")))
        self.script("wpa_action.distrib", """#!/bin/sh
echo "$1 $2" >> "$FIXTURE/calls"
if [ "$2" = CONNECTED ] && [ -f "$FIXTURE/after" ]; then
    cp "$FIXTURE/after" "$FIXTURE/status"
fi
exit "${REAL_RC:-0}"
""")
        self.script("wpa_cli", '#!/bin/sh\ncat "$FIXTURE/status"\n')
        self.script("logger", "#!/bin/sh\nexit 0\n")
        self.script("ip", '#!/bin/sh\ncat "$FIXTURE/ip"\n')
        self.script("sleep", """#!/bin/sh
echo tick >> "$FIXTURE/ticks"
if [ -f "$FIXTURE/reconnect" ]; then
    mv "$FIXTURE/reconnect" "$FIXTURE/status"
fi
""")
        (self.root / "ip").write_text("inet 192.0.2.3/24 scope global wlan0\n")
        self.status()

    def script(self, name, content):
        path = self.bin / name
        path.write_text(content)
        path.chmod(0o755)

    @staticmethod
    def connected(id=0, ssid="Home", bssid="00:11:22:33:44:55"):
        return f"wpa_state=COMPLETED\nid={id}\nssid={ssid}\nbssid={bssid}\n"

    def status(self, value=None):
        (self.root / "status").write_text(value if value is not None else self.connected())

    def action(self, event, id="0", iface="wlan0", rc=0):
        result = subprocess.run([self.bin / "wpa_action", iface, event],
                                env=dict(self.env, WPA_ID=id, REAL_RC=str(rc)),
                                capture_output=True, text=True, timeout=5)
        self.assertEqual(result.returncode, rc, result.stderr)

    def calls(self):
        path = self.root / "calls"
        return path.read_text().splitlines() if path.exists() else []

    def test_delayed_disconnect_same_ssid_other_ap(self):
        self.action("CONNECTED")
        self.status(self.connected(bssid="aa:bb:cc:dd:ee:ff"))
        self.action("DISCONNECTED", id="")
        self.action("CONNECTED")
        self.assertEqual(self.calls(), ["wlan0 CONNECTED"])

    def test_short_disconnect_then_recovery(self):
        self.action("CONNECTED")
        self.status("wpa_state=DISCONNECTED\n")
        (self.root / "reconnect").write_text(self.connected())
        self.action("DISCONNECTED")
        self.action("CONNECTED")
        self.assertEqual(self.calls(), ["wlan0 CONNECTED"])
        self.assertEqual((self.root / "ticks").read_text(), "tick\n")

    def test_real_disconnect_and_recovery(self):
        self.action("CONNECTED")
        self.status("wpa_state=DISCONNECTED\n")
        self.action("DISCONNECTED")
        self.assertEqual((self.root / "ticks").read_text(), "tick\n" * 6)
        self.status()
        self.action("CONNECTED")
        self.assertEqual(self.calls(), ["wlan0 CONNECTED", "wlan0 DISCONNECTED",
                                        "wlan0 CONNECTED"])

    def test_different_network_needs_new_address(self):
        self.action("CONNECTED")
        self.status(self.connected(id=1, ssid="Other"))
        self.action("DISCONNECTED")
        self.action("CONNECTED", id="1")
        self.assertEqual(self.calls(), ["wlan0 CONNECTED", "wlan0 CONNECTED"])

    def test_different_network_without_event_id(self):
        self.action("CONNECTED")
        self.status(self.connected(id=1, ssid="Other"))
        self.action("DISCONNECTED", id="")
        self.action("CONNECTED", id="1")
        self.assertEqual(self.calls(), ["wlan0 CONNECTED", "wlan0 CONNECTED"])

    def test_no_ipv4_after_original_connected_is_not_cached(self):
        (self.root / "ip").write_text("")
        self.action("CONNECTED")
        self.assertFalse((self.state / "wpa.wlan0.net").exists())

    def test_same_ssid_different_profile_needs_new_address(self):
        self.action("CONNECTED")
        self.status(self.connected(id=1))
        self.action("DISCONNECTED")
        self.action("CONNECTED", id="1")
        self.assertEqual(self.calls(), ["wlan0 CONNECTED", "wlan0 CONNECTED"])

    def test_missing_ipv4_forces_address_setup(self):
        self.action("CONNECTED")
        self.action("DISCONNECTED")
        (self.root / "ip").write_text("")
        self.action("CONNECTED")
        self.assertEqual(self.calls(), ["wlan0 CONNECTED", "wlan0 CONNECTED"])

    def test_state_is_per_interface(self):
        self.action("CONNECTED")
        self.action("DISCONNECTED", iface="wlan1")
        self.assertEqual(self.calls(), ["wlan0 CONNECTED", "wlan1 DISCONNECTED"])

    def test_connected_after_ifup_records_network(self):
        self.status("wpa_state=DISCONNECTED\n")
        (self.root / "after").write_text(self.connected())
        self.action("CONNECTED")
        self.action("DISCONNECTED")
        self.action("CONNECTED")
        self.assertEqual(self.calls(), ["wlan0 CONNECTED"])

    def test_failed_ifup_not_cached(self):
        self.action("CONNECTED", rc=1)
        self.action("DISCONNECTED")
        self.assertEqual(self.calls(), ["wlan0 CONNECTED", "wlan0 DISCONNECTED"])

    def test_explicit_stop_clears_state(self):
        self.action("CONNECTED")
        self.action("stop")
        self.assertFalse((self.state / "wpa.wlan0.net").exists())
        self.assertEqual(self.calls(), ["wlan0 CONNECTED", "wlan0 stop"])

    def test_release_integration(self):
        inputs = json.loads((ROOT / "release/runtime-inputs.json").read_text())["files"]
        for script in ("wpa_action_guard.sh", "install-wpa-guard.sh"):
            self.assertEqual(inputs["scripts/" + script]["path"], "scripts/" + script)
        for name in ("install-from-release.sh", "sync-runtime-systemd.sh"):
            self.assertIn("install-wpa-guard.sh\" install", (ROOT / "scripts" / name).read_text())


if __name__ == "__main__":
    unittest.main()
