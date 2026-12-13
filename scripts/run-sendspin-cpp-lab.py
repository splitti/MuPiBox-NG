#!/usr/bin/env python3
"""Release-matched, encrypted Sendspin receiver for the primary local audio bus."""
import json
import hashlib
import ipaddress
import re
from urllib.parse import urlsplit
import os
from pathlib import Path
import socket
import sqlite3
import stat
import tempfile
import sys

ROOT = Path(__file__).resolve().parent.parent
BINARY = ROOT / "bin/sendspin-cpp-player"
VERSION_FILE = ROOT / "bin/sendspin-cpp-version"
VERSION = "v1.0.1-mupibox.2"
SHA256 = "9adc2c1b3213f9c25575a1949a1f88b58435388fda1a1d361f9aef445265305e"

def trusted_file(path):
    info = path.lstat()
    return stat.S_ISREG(info.st_mode) and info.st_uid == 0 and not info.st_mode & 0o022

def private_dir(path):
    path.mkdir(mode=0o700, exist_ok=True)
    info = path.lstat()
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
        raise RuntimeError("C++ Sendspin private directory permissions invalid")

def sendspin_endpoint(url):
    # Only direct MA hosts with the standard Sendspin port
    # are supported. Do not copy credentials, reverse-proxy paths or query
    # strings from the MA API URL into the receiver.
    u = urlsplit(url)
    if u.scheme not in ("http", "https") or u.username is not None or u.password is not None or u.query or u.fragment or u.path not in ("", "/"):
        raise RuntimeError("C++ requires a direct MA server URL")
    host = u.hostname or ""
    try:
        addr = ipaddress.ip_address(host)
        if addr.is_unspecified or addr.is_multicast:
            raise RuntimeError("Invalid MA host")
        host = f"[{addr}]" if addr.version == 6 else str(addr)
    except ValueError:
        if not re.fullmatch(r"[a-zA-Z0-9](?:[a-zA-Z0-9.-]{0,251}[a-zA-Z0-9])?", host) or ".." in host:
            raise RuntimeError("Invalid MA host")
    return f"ws://{host}:8927/sendspin"

def config_args(settings, runtime, state):
    svc = settings["services"]["sendspin"]
    if not svc.get("enabled") or svc.get("engine") != "cpp":
        raise RuntimeError("C++ Sendspin not selected")
    ma = settings.get("providers", {}).get("music_assistant", {})
    if not ma.get("enabled"):
        raise RuntimeError("Enable Music Assistant before C++ Sendspin")
    endpoint = sendspin_endpoint(ma.get("server_url", ""))
    buffer_ms = int(svc.get("buffer_ms") or 150)
    if not 50 <= buffer_ms <= 2000:
        raise RuntimeError("Invalid C++ buffer")
    delay = int(svc.get("static_delay_ms") or 0)
    if not 0 <= delay <= 5000:
        raise RuntimeError("Invalid C++ output delay")
    codec = svc.get("preferred_codec") or "pcm"
    if codec not in ("pcm", "flac", "opus"):
        raise RuntimeError("Invalid C++ preferred codec")
    name = str(svc.get("player_name") or "").strip() or ("MuPiBox · " + socket.gethostname())
    if len(name) > 80 or any(ord(x) < 32 for x in name):
        raise RuntimeError("Invalid C++ player name")
    audio = settings.get("audio", {})
    max_volume = int(audio.get("max_volume") or 60)
    if not 1 <= max_volume <= 100:
        raise RuntimeError("Invalid C++ volume ceiling")
    output = settings.get("output", {})
    device = str(audio.get("device") or "").strip()
    explicit = (device.startswith("pipewire/") and len(device)>len("pipewire/") and device!="pipewire/mupibox_audio_bus") or bool(re.search(r"(?:^|/)\w*:CARD=[^,/:]+", device, re.I))
    if (output.get("target_id") or "local") != "local" or not (settings.get("mupihat", {}).get("audio_enabled") or explicit):
        raise RuntimeError("C++ test requires an explicit primary local output")
    args = [
        str(BINARY), "--config", str(runtime / "cpp.conf"),
        "--state-dir", str(state), "--control-socket", str(runtime / "control.sock"),
        "--name", name, "--manufacturer", "MuPiBox",
        "--product-name", "MuPiBox NG C++",
        "--buffer-ms", str(buffer_ms), "--output-delay", str(delay),
        "--audio-format", f"{codec}:48000:16:2",
        "--server", endpoint, "--no-mdns",
        "--output", "pipewire:mupibox_audio_bus", "--log-level", "error",
    ]
    # No unpaired access, token endpoint or microphone; direct configured MA.
    return args, max_volume

def reset_startup_level(state):
    """Retain the pairing identity, but never restore a stale audible level."""
    path = state / "state"
    try:
        fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW)
    except FileNotFoundError:
        return  # upstream defaults to 0/muted for the first run
    with os.fdopen(fd, "rb") as f:
        info = os.fstat(f.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077 or info.st_size > 65536:
            raise RuntimeError("Invalid private C++ receiver state")
        data = f.read(65537)
        if len(data)>65536:
            raise RuntimeError("Oversized private C++ receiver state")
    lines = [line for line in data.splitlines() if not re.match(rb"^\s*(volume|muted)\s*=",line)]
    lines.extend([b"volume = 0",b"muted = true"])
    name = None
    try:
        with tempfile.NamedTemporaryFile(dir=state, prefix=".startup-", delete=False) as f:
            name = f.name
            os.fchmod(f.fileno(),0o600)
            f.write(b"\n".join(lines)+b"\n")
            f.flush()
            os.fsync(f.fileno())
        os.replace(name,path)
    finally:
        if name is not None:
            Path(name).unlink(missing_ok=True)

def main():
    if not trusted_file(VERSION_FILE) or not trusted_file(BINARY) or VERSION_FILE.read_text().strip() != VERSION:
        raise RuntimeError("C++ Sendspin release not installed")
    with BINARY.open("rb") as f:
        if hashlib.file_digest(f, "sha256").hexdigest() != SHA256:
            raise RuntimeError("C++ Sendspin binary verification failed")
    os.umask(0o077)
    runtime = Path(os.environ.get("RUNTIME_DIRECTORY", "/run/mupibox-sendspin"))
    state = Path("/var/lib/mupibox-ng/sendspin-cpp")
    private_dir(state)
    db = Path(os.environ.get("MUPIBOX_DB", "/var/lib/mupibox-ng/mupibox.db"))
    with sqlite3.connect(db.resolve().as_uri() + "?mode=ro", uri=True) as con:
        row = con.execute("SELECT value FROM settings WHERE key='box.settings'").fetchone()
    if not row:
        raise RuntimeError("Missing box settings")
    args, cap = config_args(json.loads(row[0]), runtime, state)
    reset_startup_level(state)
    cfg = runtime / "cpp.conf"
    fd = os.open(cfg, os.O_CREAT | os.O_TRUNC | os.O_WRONLY | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, "w") as out:
        out.write("# Explicit empty receiver configuration; options supplied by launcher\n")
    env = dict(os.environ, MUPIBOX_SENDSPIN_MAX_VOLUME=str(cap))
    os.execve(BINARY, args, env)

if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, ValueError, KeyError, sqlite3.Error):
        print("C++ Sendspin preflight failed; no player started", file=sys.stderr)
        sys.exit(69)
