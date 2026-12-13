#!/usr/bin/env python3
"""Opt-in, battery-aware silence stream for the selected local PipeWire sink.

A failed player must NEVER be repeatedly restarted: repeated attempts can
cause audible pops on sensitive I2S amplifiers (seen with alpha.48).
"""
import json
import os
import signal
import sqlite3
import subprocess
import sys
import time
import urllib.request

STOP = False
I2S_MARKERS = ("max98357", "mupihat", "i2s", "hifiberry", "adafruit", "snd_rpi_simple_card")


def read_settings(db):
    try:
        with sqlite3.connect("file:" + db + "?mode=ro", uri=True, timeout=2) as connection:
            row = connection.execute("SELECT value FROM settings WHERE key='box.settings'").fetchone()
        return json.loads(row[0]) if row else {}
    except (OSError, sqlite3.Error, ValueError, TypeError):
        # A transient locked/unavailable DB is not a command to switch off:
        # keep the last good setting instead of opening/closing I2S each poll.
        return None


def is_i2s(target, graph):
    try:
        objects = json.loads(graph)
    except (ValueError, TypeError):
        return False
    for obj in objects:
        props = (obj.get("info") or {}).get("props") or {}
        if props.get("node.name") != target or props.get("media.class") != "Audio/Sink":
            continue
        identity = " ".join(str(props.get(key) or "") for key in (
            "node.name", "node.description", "alsa.card_name",
            "api.alsa.card.name", "device.description", "api.alsa.path")).lower()
        return any(marker in identity for marker in I2S_MARKERS)
    return False


def on_battery():
    """Unknown MuPiHAT telemetry fails closed, preventing needless drain."""
    try:
        with urllib.request.urlopen("http://127.0.0.1:8090/api/mupihat/status", timeout=2) as response:
            status = json.load(response)
        return not (status.get("hardware_available") and status.get("external_power") is True)
    except (OSError, ValueError, TypeError):
        return True


def desired(settings, target, graph):
    audio = settings.get("audio") or {}
    output = settings.get("output") or {}
    mode = audio.get("knisterschutz_mode", "off")
    if mode not in ("auto", "always"):
        return False
    if output.get("target_id", "local") != "local" or not target.startswith("alsa_output."):
        return False
    if mode == "auto" and not is_i2s(target, graph):
        return False
    if not audio.get("knisterschutz_allow_battery") and (settings.get("mupihat") or {}).get("enabled"):
        if on_battery():
            return False
    return True


def terminate(child):
    if child is None:
        return
    if child.poll() is None:
        child.terminate()
        try:
            child.wait(timeout=3)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait()


def start_silence(target):
    # STDIN + '-' is explicitly supported for raw streaming in pw-cat.
    # Opening /dev/zero as a media *file* was fragile on some platforms.
    # The file descriptor is duplicated for the child and can be closed
    # immediately in the parent.
    with open("/dev/zero", "rb", buffering=0) as zeros:
        return subprocess.Popen(
            ["pw-cat", "--playback", "--raw", "--target=" + target,
             "--format=s16", "--rate=48000", "--channels=2", "-"],
            stdin=zeros, stdout=subprocess.DEVNULL)


class Keepalive:
    """One attempt per continuous enabled period; never a restart storm."""

    def __init__(self, target, starter=start_silence):
        self.target = target
        self.starter = starter
        self.child = None
        self.failed = False

    def update(self, enabled):
        if not enabled:
            self.close()
            self.failed = False
            return
        if self.child is not None:
            exit_code = self.child.poll()
            if exit_code is not None:
                print("Knisterschutz: silent PipeWire stream exited"
                      f" (code {exit_code}); automatic retries disabled",
                      file=sys.stderr, flush=True)
                self.child = None
                self.failed = True
            return
        if not self.failed:
            try:
                self.child = self.starter(self.target)
                print("Knisterschutz: silent stream started for " + self.target,
                      file=sys.stderr, flush=True)
            except OSError as exc:
                print("Knisterschutz: could not start silent stream; "
                      f"automatic retries disabled: {exc}",
                      file=sys.stderr, flush=True)
                self.failed = True

    def close(self):
        if self.child is not None:
            terminate(self.child)
            self.child = None


def main(db, target):
    global STOP

    def stop(_sig, _frame):
        global STOP
        STOP = True

    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)
    keeper = Keepalive(target)
    # The physical sink is selected by the parent audio bus. Its identity
    # cannot change without restarting this helper. Cache a successful
    # pw-dump here to avoid switching off/on when transient graph reads fail.
    cached_graph = None
    last_mode = None
    settings = {}
    try:
        while not STOP:
            latest = read_settings(db)
            if latest is not None:
                settings = latest
            mode = (settings.get("audio") or {}).get("knisterschutz_mode", "off")
            if mode != last_mode:
                keeper.update(False)
                last_mode = mode
            if mode == "auto" and cached_graph is None:
                try:
                    candidate_graph = subprocess.check_output(
                        ["pw-dump"], timeout=3, stderr=subprocess.DEVNULL).decode()
                    # Do not cache a partial graph from early boot; retry
                    # until this physical sink has actually been published.
                    objects = json.loads(candidate_graph)
                    if any((obj.get("info") or {}).get("props", {}).get("node.name") == target
                           and (obj.get("info") or {}).get("props", {}).get("media.class") == "Audio/Sink"
                           for obj in objects):
                        cached_graph = candidate_graph
                except (OSError, subprocess.SubprocessError, ValueError, TypeError):
                    pass
            enabled = desired(settings, target, cached_graph or "[]")
            keeper.update(enabled)
            for _ in range(50):
                if STOP:
                    break
                time.sleep(0.1)
    finally:
        keeper.close()


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit("usage: audio-knisterschutz.py <settings-db> <physical-pipewire-sink>")
    main(sys.argv[1], sys.argv[2])
