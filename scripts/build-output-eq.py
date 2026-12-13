#!/usr/bin/env python3
"""Generate a PipeWire filter-chain client configuration for one output."""
import json
import math
import os
import sqlite3
import sys

from equalizer_headroom import effective_preamp

FREQUENCIES = (60, 120, 250, 500, 1000, 2000, 4000, 8000)

def generate(database, sink):
    with sqlite3.connect(f"file:{database}?mode=ro", uri=True) as db:
        row = db.execute("SELECT value FROM settings WHERE key='box.settings'").fetchone()
    settings = json.loads(row[0]) if row else {}
    target_id = os.environ.get("MUPIBOX_EQ_TARGET_OVERRIDE") or str((settings.get("output") or {}).get("target_id") or "local")
    if target_id.startswith("ma:"):
        return None
    profile = ((settings.get("audio") or {}).get("equalizer_profiles") or {}).get(target_id) or {}
    if not profile.get("enabled"):
        return None
    bands = profile.get("bands")
    preamp = profile.get("preamp", 0)
    if not isinstance(bands, list) or len(bands) != 8:
        return None
    numbers = bands + [preamp]
    if any(isinstance(x, bool) or not isinstance(x, (float, int)) or not math.isfinite(x) for x in numbers):
        return None
    if any(not -12 <= x <= 12 for x in bands) or not -18 <= preamp <= 6:
        return None
    nodes = [{"type": "builtin", "name": "preamp", "label": "linear",
              "control": {"Mult": 10 ** (effective_preamp(preamp, bands) / 20), "Add": 0.0}}]
    for index, (hz, gain) in enumerate(zip(FREQUENCIES, bands)):
        nodes.append({"type": "builtin", "name": f"band{index+1}",
                      "label": "bq_lowshelf" if index == 0 else "bq_highshelf" if index == 7 else "bq_peaking",
                      "control": {"Freq": hz, "Gain": gain, "Q": 1.0}})
    links = [{"output": f"{a['name']}:Out", "input": f"{b['name']}:In"} for a, b in zip(nodes,nodes[1:])]
    args = {
        "node.description": "MuPiBox Audio Bus",
        "filter.graph": {"nodes": nodes, "links": links},
        "audio.channels": 2,
        "audio.position": ["FL", "FR"],
        "capture.props": {"node.name": "mupibox_audio_bus", "node.description": "MuPiBox Audio Bus",
                          "media.class": "Audio/Sink", "audio.position": ["FL", "FR"]},
        "playback.props": {"node.name": "mupibox_audio_bus_output",
                           "node.description": "MuPiBox EQ Output",
                           "target.object": sink, "node.passive": True,
                           "node.dont-fallback": True, "node.linger": True,
                           "audio.position": ["FL", "FR"]},
    }
    return {"context.modules": [{"name": "libpipewire-module-filter-chain", "args": args}]}

def main():
    database, sink, destination = sys.argv[1:4]
    try:
        data = generate(database, sink)
    except (OSError, sqlite3.Error, ValueError, TypeError, KeyError):
        return 1
    if data is None:
        return 1
    with open(destination, "w", encoding="utf-8") as out:
        json.dump(data, out)
    return 0

if __name__ == "__main__":
    sys.exit(main())
