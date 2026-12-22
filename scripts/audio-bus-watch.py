#!/usr/bin/env python3
"""Tell run-audio-bus.sh when its output selection has to be checked again.

Prints one line per relevant change and nothing while the box is idle. The
selection itself stays in run-audio-bus.sh and select-audio-target.py: a
superfluous line only costs one check, and a missed one is caught by the
periodic check of the caller.

`pw-dump --monitor` first writes every PipeWire object as one JSON list and
then one list per change. A removed object arrives with "info": null.
"""
import json
import os
import select
import signal
import sqlite3
import subprocess
import sys
import time

BUS_OUTPUT = "mupibox_audio_bus_output"
SECTIONS = ("output", "audio", "mupihat")  # what select-audio-target.py reads
MIN_GAP = 1.0  # seconds between two lines, so a burst never costs more than polling


def relevant(obj):
    """The part of one PipeWire object that can change the selection, or None."""
    info = obj.get("info") or {}
    props = info.get("props") or {}
    if props.get("media.class") == "Audio/Sink":
        return ("sink", json.dumps(props, sort_keys=True))
    if props.get("node.name") == BUS_OUTPUT:
        return ("bus",)
    if "output-node-id" in info:
        return ("link", info["output-node-id"], info.get("input-node-id"))
    for entry in obj.get("metadata") or []:
        if entry.get("key") == "default.audio.sink":
            return ("default", json.dumps(entry.get("value"), sort_keys=True))
    return None


class Graph:
    """Relevant objects of the PipeWire graph by id."""

    def __init__(self):
        self.objects = {}

    def update(self, objects):
        for obj in objects:
            part = relevant(obj)
            if part is None:
                self.objects.pop(obj.get("id"), None)
            else:
                self.objects[obj.get("id")] = part

    def state(self):
        bus = {i for i, part in self.objects.items() if part[0] == "bus"}
        # Links of other streams come and go with every title.
        return {i: part for i, part in self.objects.items()
                if part[0] != "link" or part[1] in bus}


class Settings:
    """Audio sections of the box settings; the database is read only after a write."""

    def __init__(self, path):
        self.path = path
        self.stamp = None
        self.value = None

    def read(self):
        stamp = []
        for name in (self.path, self.path + "-wal"):
            try:
                s = os.stat(name)
                stamp.append((s.st_ino, s.st_size, s.st_mtime_ns))
            except OSError:
                stamp.append(None)
        if stamp == self.stamp:
            return self.value
        try:
            con = sqlite3.connect(f"file:{self.path}?mode=ro", uri=True, timeout=0.5)
            try:
                row = con.execute("SELECT value FROM settings WHERE key='box.settings'").fetchone()
            finally:
                con.close()
            settings = json.loads(row[0]) if row else {}
            self.value = json.dumps([settings.get(name) for name in SECTIONS], sort_keys=True)
            self.stamp = stamp
        except (OSError, sqlite3.Error, ValueError, AttributeError):
            pass  # locked or not there yet: keep the last state, try again in a second
        return self.value


def messages(buffer):
    """Split the monitor output into complete JSON lists and the unfinished rest."""
    done = []
    while True:
        # Only the closing bracket of a list stands alone at the line start.
        end = buffer.find(b"\n]\n")
        if end < 0:
            return done, buffer
        done.append(json.loads(buffer[:end + 2]))
        buffer = buffer[end + 3:]


def main(db):
    monitor = subprocess.Popen(["pw-dump", "--monitor", "--no-colors"], stdout=subprocess.PIPE)
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
    graph, settings = Graph(), Settings(db)
    buffer, reported, last = b"", None, float("-inf")
    try:
        while True:
            state = (graph.state(), settings.read())
            now = time.monotonic()
            wait = 1.0
            if graph.objects and state != reported:
                wait = last + MIN_GAP - now
                if wait <= 0:
                    print("check", flush=True)
                    reported, last, wait = state, now, 1.0
            if select.select([monitor.stdout], [], [], wait)[0]:
                data = os.read(monitor.stdout.fileno(), 1 << 20)
                if not data:
                    return 1  # PipeWire or pw-dump ended; the caller polls meanwhile
                lists, buffer = messages(buffer + data)
                for objects in lists:
                    graph.update(objects)
    except BrokenPipeError:
        return 0
    finally:
        monitor.kill()
        monitor.wait()


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("usage: audio-bus-watch.py <settings-db>")
    code = main(sys.argv[1])
    # Nobody reads stdout any more if the caller has ended.
    os.dup2(os.open(os.devnull, os.O_WRONLY), 1)
    sys.exit(code)
