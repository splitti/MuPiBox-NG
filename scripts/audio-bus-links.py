#!/usr/bin/env python3
"""Plan the links between the bus output and the selected sinks.

Usage: audio-bus-links.py <sink name>... < pw-dump

WirePlumber links the bus to one sink only. A second headphone gets its own
links from run-audio-bus.sh, and nobody else restores or removes those.
Prints one step per line, in the order they have to run:

  volume <sink id>                 a sink that joins, set to full level first
  link <output port> <input port>
  unlink <link id>                 a sink that must not play any more
  wait                             ports are not there yet, check again soon

Prints nothing if everything is in place. Exit code 1: no selected sink is
linked yet, so the bus has to be moved first.
"""
import json
import sys

BUS_OUTPUT = "mupibox_audio_bus_output"


def plan(objects, wanted):
    """Steps that link the bus to every wanted sink, or None without a first link."""
    def info(o):
        return o.get("info") or {}

    def props(o):
        return info(o).get("props") or {}

    bus = next((o["id"] for o in objects if props(o).get("node.name") == BUS_OUTPUT), None)
    sinks = {o["id"]: props(o).get("node.name") for o in objects if props(o).get("media.class") == "Audio/Sink"}
    links = [(o["id"], info(o)) for o in objects if info(o).get("output-node-id") == bus
             and info(o).get("input-node-id") in sinks]
    linked = {i["input-node-id"] for _, i in links}
    selected = [s for name in wanted for s in sinks if sinks[s] == name]
    if bus is None or not linked.intersection(selected):
        return None

    def ports(node, direction):
        found = [(props(o).get("port.id", 0), o["id"], props(o).get("audio.channel")) for o in objects
                 if info(o).get("direction") == direction and props(o).get("node.id") == node
                 and not props(o).get("port.monitor")]
        return [(port, channel) for _, port, channel in sorted(found, key=lambda p: p[:2])]

    steps = []
    outputs = ports(bus, "output")
    unfinished = not outputs
    for sink in selected:
        inputs = ports(sink, "input")
        # A new node can show up before its ports, and ports alone trigger no check.
        unfinished = unfinished or not inputs
        present = {(i.get("output-port-id"), i.get("input-port-id")) for _, i in links}
        missing = []
        for n, (out, channel) in enumerate(outputs):
            if not inputs:
                break
            # A mono headset gets both channels.
            into = next((p for p, c in inputs if channel and c == channel), inputs[n % len(inputs)][0])
            if (out, into) not in present:
                missing.append(f"link {out} {into}")
        if missing and sink not in linked:
            steps.append(f"volume {sink}")
        steps += missing
    steps += [f"unlink {i}" for i, link in links if link["input-node-id"] not in selected]
    return steps + (["wait"] if unfinished else [])


if __name__ == "__main__":
    steps = plan(json.load(sys.stdin), sys.argv[1:])
    if steps is None:
        sys.exit(1)
    print("\n".join(steps))
