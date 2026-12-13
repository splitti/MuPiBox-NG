#!/usr/bin/env python3
"""Rotation for standalone install/OS/update QML, with no backend dependency."""
import json
import re
import sqlite3
from pathlib import Path

DB = Path("/var/lib/mupibox-ng/mupibox.db")
BOOT_CONFIGS = (Path("/boot/firmware/config.txt"), Path("/boot/config.txt"))
DRM = Path("/sys/class/drm")


def stored_rotation(db=DB):
    try:
        with sqlite3.connect(str(db)) as conn:
            result = conn.execute("SELECT value FROM settings WHERE key='box.settings'").fetchone()
        display = (json.loads(result[0]).get("display") or {}) if result else {}
        if display.get("native_ui_rotation_configured"):
            value = int(display.get("native_ui_rotation", 0))
            if value in (0, 90, 180, 270):
                return value
    except (OSError, sqlite3.Error, ValueError, TypeError, json.JSONDecodeError):
        pass
    return None


def profile_id(configs=BOOT_CONFIGS):
    for path in configs:
        try:
            text = path.read_text(encoding="utf-8")
        except OSError:
            continue
        match = re.search(r"(?m)^\s*#\s*profile=(raspberry-touch-2-[\w-]+)\s*$", text)
        if match:
            return match.group(1)
    return ""


def resolve_rotation(drm=DRM, configs=BOOT_CONFIGS, db=DB):
    # HDMI must stay landscape even when a DSI preference was saved.
    try:
        if any(path.read_text().strip() == "connected"
               for path in drm.glob("card*-HDMI-A-*/status")):
            return 0
    except OSError:
        return 0

    dsi = []
    for path in drm.glob("card*-DSI-*/status"):
        try:
            if path.read_text().strip() == "connected":
                dsi.append(path.parent)
        except OSError:
            pass
    if not dsi:
        return 0

    # Saved Qt rotation also applies to landscape-native DSI panels, such
    # as Waveshare 800x480. Check the explicit preference before deciding
    # whether the portrait-only automatic default should be used.
    chosen = stored_rotation(db)
    if chosen is not None:
        return chosen

    portrait = False
    for connector in dsi:
        try:
            modes = (connector / "modes").read_text().splitlines()
        except OSError:
            modes = []
        for mode in modes:
            match = re.match(r"^(\d+)x(\d+)", mode)
            if match and int(match.group(2)) > int(match.group(1)):
                portrait = True
                break
    if not portrait:
        return 0

    return 90 if profile_id(configs).startswith("raspberry-touch-2-") else 0


if __name__ == "__main__":
    print(json.dumps({"rotation": resolve_rotation()}))
