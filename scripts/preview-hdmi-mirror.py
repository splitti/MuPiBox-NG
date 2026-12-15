#!/usr/bin/env python3
"""Read-only preflight for an experimental two-HDMI EGLFS mirror."""
import argparse
import json
from pathlib import Path
import re
import sys


def preview(root, primary, secondary, mode):
    if {primary, secondary} != {"HDMI-A-1", "HDMI-A-2"}:
        raise ValueError("Select two distinct HDMI outputs (HDMI-A-1 and HDMI-A-2)")
    if not re.fullmatch(r"[1-9][0-9]{2,3}x[1-9][0-9]{2,3}", mode):
        raise ValueError("Specify an explicit shared resolution")
    connected = {}
    for status in sorted(root.glob("card*-*/status")):
        if status.read_text().strip() != "connected":
            continue
        match = re.fullmatch(r"(card[0-9]+)-(.+)", status.parent.name)
        if not match:
            raise ValueError("Unrecognized connector")
        card, connector = match.groups()
        if connector in connected:
            raise ValueError("Ambiguous DRM connectors")
        connected[connector] = (card, status.parent)
    if set(connected) != {primary, secondary}:
        raise ValueError("Exactly two connected HDMI outputs required; DSI and additional displays are not supported")
    a, b = connected[primary], connected[secondary]
    if a[0] != b[0]:
        raise ValueError("Outputs are on different DRM devices")
    for _, directory in (a, b):
        if mode not in (directory / "modes").read_text().splitlines():
            raise ValueError("Resolution is not advertised by both displays")
    name = lambda connector: connector.replace("HDMI-A-", "HDMI")
    return {"device": "/dev/dri/" + a[0], "outputs": [
        {"name": name(primary), "mode": mode, "primary": True},
        {"name": name(secondary), "mode": mode, "clones": name(primary)},
    ]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--primary", required=True)
    parser.add_argument("--secondary", required=True)
    parser.add_argument("--mode", required=True)
    args = parser.parse_args()
    try:
        print(json.dumps(preview(Path("/sys/class/drm"), args.primary, args.secondary, args.mode), indent=2))
    except (ValueError, OSError) as exc:
        print(f"Mirror preflight failed: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
