import json
import os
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
BT2 = "bluez_output.02_98_00_00_00_06.1"


def sink(name, card=""):
    return {"info": {"props": {"media.class": "Audio/Sink", "node.name": name,
                               "alsa.card_name": card}}}


def bus_graph(*links, sinks=((5, BT), (6, BT2), (7, HAT)), channels=("FL", "FR")):
    """Bus 1 with ports 11/12; sink N has the input ports N1/N2 and monitors N3/N4."""
    objects = [{"id": 1, "info": {"props": {"node.name": "mupibox_audio_bus_output",
                                            "media.class": "Stream/Output/Audio"}}}]
    def port(id, node, direction, number, channel, **extra):
        objects.append({"id": id, "info": {"direction": direction, "props": {
            "node.id": node, "port.id": number, "audio.channel": channel, **extra}}})
    port(12, 1, "output", 1, "FR")
    port(11, 1, "output", 0, "FL")
    for id, name in sinks:
        objects.append({"id": id, "info": {"props": {"node.name": name, "media.class": "Audio/Sink"}}})
        for n, channel in enumerate(channels):
            port(id * 10 + 1 + n, id, "input", n, channel)
            port(id * 10 + 3 + n, id, "output", n, channel, **{"port.monitor": True})
    for id, out, sink, into in links:
        objects.append({"id": id, "info": {"output-node-id": 1, "output-port-id": out,
                                           "input-node-id": sink, "input-port-id": into}})
    return objects


class SecondHeadphoneLinkTest(unittest.TestCase):
    FIRST = ((90, 11, 5, 51), (91, 12, 5, 52))
    SECOND = ((92, 11, 6, 61), (93, 12, 6, 62))

    def plan(self, objects, *wanted):
        result = subprocess.run([sys.executable, str(SCRIPT.with_name("audio-bus-links.py")), *wanted],
                                input=json.dumps(objects), text=True, capture_output=True)
        self.assertEqual(result.stderr, "")
        return result.returncode, result.stdout.split("\n")[:-1]

    def test_second_headphone_joins_at_full_level(self):
        self.assertEqual(self.plan(bus_graph(*self.FIRST), BT, BT2),
                         (0, ["volume 6", "link 11 61", "link 12 62"]))
        self.assertEqual(self.plan(bus_graph(*self.SECOND), BT, BT2),
                         (0, ["volume 5", "link 11 51", "link 12 52"]))

    def test_nothing_to_do(self):
        self.assertEqual(self.plan(bus_graph(*self.FIRST, *self.SECOND), BT, BT2), (0, [""]))
        self.assertEqual(self.plan(bus_graph(*self.FIRST), BT), (0, [""]))

    def test_half_a_link_is_completed_without_touching_the_level(self):
        self.assertEqual(self.plan(bus_graph(*self.FIRST, self.SECOND[0]), BT, BT2), (0, ["link 12 62"]))

    def test_leftover_is_removed_only_after_the_bus_has_moved(self):
        speaker = ((94, 11, 7, 71), (95, 12, 7, 72))
        self.assertEqual(self.plan(bus_graph(*speaker, *self.SECOND), HAT), (0, ["unlink 92", "unlink 93"]))
        self.assertEqual(self.plan(bus_graph(*self.FIRST, *self.SECOND), HAT), (1, []))
        self.assertEqual(self.plan(bus_graph(), BT, BT2), (1, []))

    def test_mono_headset_gets_both_channels(self):
        objects = bus_graph((90, 11, 5, 51), (91, 12, 5, 51), channels=("MONO",))
        self.assertEqual(self.plan(objects, BT, BT2), (0, ["volume 6", "link 11 61", "link 12 61"]))

    def test_ports_that_come_later_are_awaited(self):
        objects = bus_graph(*self.FIRST, sinks=((5, BT),))
        objects.append({"id": 6, "info": {"props": {"node.name": BT2, "media.class": "Audio/Sink"}}})
        self.assertEqual(self.plan(objects, BT, BT2), (0, ["wait"]))

    def test_foreign_links_stay(self):
        objects = bus_graph(*self.FIRST)
        objects.append({"id": 99, "info": {"output-node-id": 30, "input-node-id": 7}})
        objects.append({"id": 98, "info": {"output-node-id": 1, "input-node-id": 31}})
        self.assertEqual(self.plan(objects, BT), (0, [""]))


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
    def run_selector(self, settings, sinks, default="mupibox_audio_bus", local_only=False, every=False):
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
                                  text=True, capture_output=True, check=False,
                                  env={**os.environ, "MUPIBOX_ALL_TARGETS": "1" if every else ""})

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

    def test_pair_of_headphones(self):
        def select(sinks, every=True, **changes):
            output = {"target_id": "bluetooth:02:98:00:00:00:05", "bluetooth_pair_active": True,
                      "bluetooth_pair": ["02:98:00:00:00:05", "02:98:00:00:00:06"], **changes}
            result = self.run_selector({"output": output}, sinks, every=every)
            return result.returncode, result.stdout.split()
        both = [sink(HAT), sink(BT2), sink(BT)]
        self.assertEqual(select(both), (0, [BT, BT2]))
        self.assertEqual(select(both, every=False), (0, [BT]))
        self.assertEqual(select([sink(HAT), sink(BT2)]), (0, [BT2]))
        self.assertEqual(select([sink(HAT), sink(BT)]), (0, [BT]))
        self.assertEqual(select([sink(HAT)]), (3, []))
        # Not selected as a pair, or selected for another device in the meantime.
        self.assertEqual(select(both, bluetooth_pair_active=False), (0, [BT]))
        self.assertEqual(select(both, target_id="bluetooth:02:98:00:00:00:06"), (0, [BT2]))
        self.assertEqual(select(both, target_id="local"), (0, [HAT]))
        for broken in (None, "x", [], ["02:98:00:00:00:05"], ["02:98:00:00:00:05", ""], [1, 2, 3]):
            self.assertEqual(select(both, bluetooth_pair=broken), (0, [BT]), broken)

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
