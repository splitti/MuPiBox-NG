import json
import sqlite3
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).with_name("select-audio-target.py")
HDMI = "alsa_output.platform-fef00700.hdmi.hdmi-stereo"
HAT = "alsa_output.platform-soc_sound.stereo-fallback"
ANALOG = "alsa_output.platform-headphones.stereo-fallback"
BT = "bluez_output.02_98_00_00_00_05.1"


def sink(name, card=""):
    return {"info": {"props": {"media.class": "Audio/Sink", "node.name": name,
                               "alsa.card_name": card}}}


class AudioBusLinkTest(unittest.TestCase):
    def graph_result(self, objects, wanted):
        source = SCRIPT.with_name("run-audio-bus.sh").read_text()
        parser = source.split("graph=\"$(python3 -c '", 1)[1].split("' \"$wanted\"", 1)[0]
        return subprocess.run([sys.executable, "-c", parser, wanted],
                              input=json.dumps(objects), text=True, capture_output=True)

    def test_same_name_new_sink_and_missing_link(self):
        def node(id, name, cls):
            return {"id": id, "info": {"props": {"node.name": name, "media.class": cls, "object.serial": id + 100}}}
        def link(to):
            return {"info": {"output-node-id": 1, "input-node-id": to}}
        graph = [node(1, "mupibox_audio_bus_output", "Stream/Output/Audio"),
                 node(5, BT, "Audio/Sink"), node(6, HAT, "Audio/Sink")]
        self.assertEqual(self.graph_result(graph + [link(5)], BT).stdout.strip(), "1 5 1 105")
        self.assertEqual(self.graph_result(graph + [link(6)], BT).stdout.strip(), "1 5 0 105")
        self.assertEqual(self.graph_result(graph, BT).stdout.strip(), "1 5 0 105")
        self.assertEqual(self.graph_result(graph + [link(5), link(6)], BT).stdout.strip(), "1 5 0 105")
        graph[1]["id"] = 9
        graph[1]["info"]["props"]["object.serial"] = 109
        self.assertEqual(self.graph_result(graph + [link(5)], BT).stdout.strip(), "1 9 0 109")


class PhysicalAudioSelectionTest(unittest.TestCase):
    def run_selector(self, settings, sinks, default="mupibox_audio_bus", local_only=False):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            db = directory / "box.db"
            with sqlite3.connect(db) as con:
                con.execute("CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT)")
                con.execute("INSERT INTO settings VALUES(?,?)",
                            ("box.settings", json.dumps(settings)))
            dump = directory / "dump.json"
            dump.write_text(json.dumps(sinks))
            return subprocess.run([sys.executable, str(SCRIPT), str(db), str(dump),
                                   default, "mupibox_audio_bus",
                                   "1" if local_only else "0"],
                                  text=True, capture_output=True, check=False)

    def test_mupihat_outweighs_hdmi_even_when_bus_is_default(self):
        result = self.run_selector(
            {"output": {"target_id": "local"},
             "audio": {"device": "pipewire/mupibox_audio_bus"},
             "mupihat": {"audio_enabled": True}},
            [sink(HDMI, "vc4-hdmi"), sink(HAT, "MAX98357A")])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), HAT)

    def test_mupihat_missing_never_silently_routes_to_hdmi(self):
        result = self.run_selector(
            {"audio": {"device": "pipewire/mupibox_audio_bus"},
             "mupihat": {"audio_enabled": True}},
            [sink(HDMI, "vc4-hdmi")])
        self.assertEqual(result.returncode, 4)
        self.assertEqual(result.stdout, "")
        self.assertIn("missing", result.stderr)

    def test_explicit_configured_card_missing_is_not_ignored(self):
        result = self.run_selector({"audio": {"device": "alsa/dmix:CARD=MAX98357A,DEV=0"}},
                                   [sink(HDMI, "vc4-hdmi")])
        self.assertEqual(result.returncode, 4)

    def test_optional_headphones_selected_without_restart(self):
        usb = "alsa_output.usb-USB_DAC.analog-stereo"
        settings = {"output": {"target_id": "local-headphones",
                               "headphones_enabled": True, "headphones_sink": usb},
                    "audio": {"device": "alsa/dmix:CARD=MAX98357A,DEV=0"},
                    "mupihat": {"audio_enabled": True}}
        result = self.run_selector(settings, [sink(HAT, "MAX98357A"), sink(usb, "USB DAC")])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), usb)

    def test_primary_avoids_headphones_even_when_wireplumber_prefers_them(self):
        usb = "alsa_output.usb-USB_DAC.analog-stereo"
        settings = {"output": {"target_id": "local", "headphones_enabled": True,
                               "headphones_sink": usb},
                    "mupihat": {"audio_enabled": True}}
        result = self.run_selector(settings, [sink(HAT, "MAX98357A"), sink(usb, "USB DAC")], default=usb)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), HAT)

    def test_disconnected_headphones_fall_back_to_primary(self):
        settings = {"output": {"target_id": "local-headphones",
                               "headphones_enabled": True, "headphones_sink": "alsa_output.usb-missing"},
                    "mupihat": {"audio_enabled": True}}
        result = self.run_selector(settings, [sink(HAT, "MAX98357A")])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), HAT)

    def test_elevated_headphones_never_select_speaker_on_disconnect(self):
        usb = "alsa_output.usb-DAC"
        settings = {"output": {"target_id": "local-headphones",
                               "headphones_enabled": True, "headphones_sink": usb,
                               "headphones_max_volume": 100},
                    "mupihat": {"audio_enabled": True}}
        result = self.run_selector(settings, [sink(HAT, "MAX98357A")])
        self.assertEqual(result.returncode, 5)
        self.assertEqual(result.stdout, "")
        result = self.run_selector(settings, [sink(HAT, "MAX98357A"), sink(usb)])
        self.assertEqual(result.returncode, 0)
        self.assertEqual(result.stdout.strip(), usb)
        settings["output"]["target_id"] = "local"
        result = self.run_selector(settings, [sink(HAT, "MAX98357A")])
        self.assertEqual(result.stdout.strip(), HAT)

    def test_no_second_sink_no_forced_headphones(self):
        settings = {"output": {"target_id": "local-headphones",
                               "headphones_enabled": False, "headphones_sink": "alsa_output.usb-missing"},
                    "mupihat": {"audio_enabled": True}}
        result = self.run_selector(settings, [sink(HAT, "MAX98357A")])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), HAT)

    def test_wired_targets_ignore_connected_bluetooth_default(self):
        usb = "alsa_output.usb-USB_DAC.analog-stereo"
        settings = {"output": {"target_id": "local-headphones",
                               "headphones_enabled": True, "headphones_sink": usb}}
        sinks = [sink(BT), sink(ANALOG), sink(usb)]
        result = self.run_selector(settings, sinks, default=BT)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), usb)
        settings["output"]["target_id"] = "local"
        result = self.run_selector(settings, sinks, default=BT)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), ANALOG)
        settings["output"]["target_id"] = "local-headphones"
        result = self.run_selector(settings, [sink(BT), sink(ANALOG)], default=BT)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), ANALOG)
        result = self.run_selector(settings, [sink(BT)], default=BT)
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stdout, "")

    def test_bt_is_preferred_when_connected(self):
        result = self.run_selector(
            {"output": {"target_id": "bluetooth:02:98:00:00:00:05"},
             "mupihat": {"audio_enabled": True}},
            [sink(HDMI, "vc4-hdmi"), sink(HAT, "MAX98357A"), sink(BT)])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), BT)

    def test_bt_fallback_uses_mupihat_not_hdmi(self):
        result = self.run_selector(
            {"output": {"target_id": "bluetooth:02:98:00:00:00:05"},
             "mupihat": {"audio_enabled": True}},
            [sink(HDMI, "vc4-hdmi"), sink(HAT, "MAX98357A")], local_only=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), HAT)

    def test_missing_bluetooth_waits(self):
        result = self.run_selector(
            {"output": {"target_id": "bluetooth:02:98:00:00:00:05"}},
            [sink(HDMI, "vc4-hdmi")])
        self.assertEqual(result.returncode, 3)
        self.assertEqual(result.stdout, "")

    def test_unconfigured_device_prefers_non_hdmi(self):
        result = self.run_selector({}, [sink(HDMI), sink(ANALOG)])
        self.assertEqual(result.returncode, 0)
        self.assertEqual(result.stdout.strip(), ANALOG)

    def test_explicit_pipewire_hdmi_is_respected(self):
        result = self.run_selector(
            {"audio": {"device": "pipewire/" + HDMI},
             "mupihat": {"audio_enabled": True}},
            [sink(HDMI), sink(HAT, "MAX98357A")])
        self.assertEqual(result.returncode, 0)
        self.assertEqual(result.stdout.strip(), HDMI)


if __name__ == "__main__":
    unittest.main()
