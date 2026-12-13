#!/usr/bin/env python3
"""Initialize Music Assistant's local Sendspin volume after daemon startup.

The daemon can register with MA several seconds after systemd starts it.
Failure must not prevent audio service startup; the regular volume safety cap
continues to apply once the backend can reach MA.
"""
import sys
import json
import sqlite3
from pathlib import Path
import time
import urllib.error
import urllib.request

URL = "http://127.0.0.1:8090/api/ui/sendspin-startup-volume"
DB = "/var/lib/mupibox-ng/mupibox.db"


def local_ma_enabled():
    try:
        if not Path(DB).is_file():
            return False
        with sqlite3.connect(DB) as connection:
            row = connection.execute(
                "SELECT value FROM settings WHERE key='box.settings'"
            ).fetchone()
        if not row:
            return False
        settings = json.loads(row[0])
        return bool(((settings.get("services") or {}).get("sendspin") or {}).get("enabled")) and bool(
            ((settings.get("providers") or {}).get("music_assistant") or {}).get("enabled")
        )
    except (OSError, sqlite3.Error, ValueError, TypeError):
        return False



def initialize(retries=16, delay=0.4):
    for attempt in range(retries):
        request = urllib.request.Request(URL, method="POST", data=b"{}")
        try:
            with urllib.request.urlopen(request, timeout=1.2) as response:
                if response.status == 200:
                    return True
        except (urllib.error.URLError, TimeoutError, OSError):
            pass
        if attempt + 1 < retries:
            time.sleep(delay)
    return False


if __name__ == "__main__":
    if local_ma_enabled() and not initialize():
        print("Sendspin startup volume could not yet be synced with Music Assistant",
              file=sys.stderr)
    # Missing MA is not fatal for local playback or daemon startup.
