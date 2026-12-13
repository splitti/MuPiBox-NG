#!/usr/bin/env python3
"""Read-only MuPiBox input-event counter; does not grab or reset touchscreen."""
import os
import select
import struct
import sys
import time

duration = int(sys.argv[1]) if len(sys.argv) > 1 else 15
if duration < 2 or duration > 60:
    raise SystemExit("Usage: diagnose-touch.py [2-60 seconds]")
data = open("/proc/bus/input/devices", encoding="utf-8").read()
devices = []
for block in data.split("\n\n"):
    if not any(token in block.lower() for token in
               ("touchscreen", "ft5", "waveshare", "goodix", "touch display")):
        continue
    name = next((line[8:] for line in block.splitlines()
                 if line.startswith("N: Name=")), "touch")
    for line in block.splitlines():
        if line.startswith("H: Handlers="):
            devices += [("/dev/input/" + word, name)
                        for word in line.split("=", 1)[1].split()
                        if word.startswith("event")]
if not devices:
    raise SystemExit("NO_TOUCH_DEVICE: no supported touch input enumerated")
fds = {}
for path, name in devices:
    try:
        fds[os.open(path, os.O_RDONLY | os.O_NONBLOCK)] = [path, name, 0, 0]
    except OSError as exc:
        print(path, exc, "(run as root if necessary)")
print("Touch the display repeatedly during", duration, "seconds.")
fmt = "llHHi"
size = struct.calcsize(fmt)
deadline = time.monotonic() + duration
try:
    while time.monotonic() < deadline and fds:
        ready, _, _ = select.select(list(fds), [], [],
                                    max(0, deadline - time.monotonic()))
        for fd in ready:
            try:
                raw = os.read(fd, size * 128)
            except BlockingIOError:
                continue
            for offset in range(0, len(raw) - size + 1, size):
                _, _, event_type, code, value = struct.unpack_from(fmt, raw, offset)
                if event_type == 1 and code == 330 and value == 1:
                    fds[fd][2] += 1
                if event_type == 3 and code in (0, 1, 53, 54):
                    fds[fd][3] += 1
finally:
    for fd, (path, name, presses, positions) in fds.items():
        os.close(fd)
        print(path, name, "presses=", presses, "positions=", positions)
        print("KERNEL_TOUCH_OK" if presses or positions else "NO_KERNEL_TOUCH_EVENTS")
print("Compare this result with whether the Qt touchscreen responded.")
