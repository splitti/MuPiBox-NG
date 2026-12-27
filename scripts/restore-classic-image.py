#!/usr/bin/env python3
"""Offline raw SD image recovery. Never writes the running system's disk.

Run on a separate Linux recovery computer with the target card unmounted.
No shell is used. Linux O_EXCL opens the block device exclusively, rejecting
mounted/busy devices even if their state changes after the lsblk check.
"""
import argparse
import hashlib
import json
import os
import re
import stat
import subprocess
import sys

CHUNK = 4 * 1024 * 1024


def digest(f, length=None):
    f.seek(0)
    h = hashlib.sha256()
    while length is None or length:
        data = f.read(CHUNK if length is None else min(CHUNK, length))
        if not data:
            if length:
                raise RuntimeError("Unexpected end of image/device")
            break
        h.update(data)
        if length is not None:
            length -= len(data)
    return h.hexdigest()


def walk(device):
    yield device
    for child in device.get("children") or []:
        yield from walk(child)


def eligible(device, source_device):
    if device["type"] != "disk" or device.get("ro"):
        return False
    # Deliberately refuse internal fixed disks. USB card readers typically
    # report USB transport even when the inserted card's RM flag is false.
    if not device.get("rm") and device.get("tran") != "usb":
        return False
    for d in walk(device):
        if any(d.get("mountpoints") or []):
            return False
        if d["type"] not in ("disk", "part"):
            return False
        if d.get("maj:min") == source_device:
            return False
        sysdir = "/sys/dev/block/" + d["maj:min"] + "/holders"
        if os.path.isdir(sysdir) and os.listdir(sysdir):
            return False
    return True


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("image")
    parser.add_argument("sha256")
    parser.add_argument("device", nargs="?")
    parser.add_argument("--verify-only", action="store_true")
    args = parser.parse_args()
    if not re.fullmatch(r"[0-9a-f]{64}", args.sha256):
        raise RuntimeError("Expected trusted lowercase SHA256")
    with open(args.image, "rb") as image:
        info = os.fstat(image.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_size < 512 or info.st_size % 512:
            raise RuntimeError("Expected a complete uncompressed raw SD image")
        image.seek(510)
        if image.read(2) != b"\x55\xaa":
            raise RuntimeError("No valid MBR/ protective GPT signature")
        if digest(image) != args.sha256:
            raise RuntimeError("Image checksum mismatch")
        if args.verify_only:
            print("Image signature and SHA256 verified; bootability not proven.")
            return
        if os.geteuid() != 0 or not sys.stdin.isatty():
            raise RuntimeError("Root and interactive console required")
        if not args.device or not args.device.startswith("/dev/"):
            raise RuntimeError("Specify the entire removable device, not a partition")
        dev = os.path.realpath(args.device)
        st = os.stat(dev)
        if not stat.S_ISBLK(st.st_mode):
            raise RuntimeError("Not a block device")
        source_device = f"{os.major(info.st_dev)}:{os.minor(info.st_dev)}"
        result = subprocess.run(
            ["lsblk", "--json", "--bytes", "--output",
             "PATH,TYPE,SIZE,RO,RM,TRAN,MODEL,SERIAL,MAJ:MIN,MOUNTPOINTS"],
            check=True, capture_output=True, text=True)
        devices = json.loads(result.stdout)["blockdevices"]
        d = next((x for x in devices if x.get("path") == dev), None)
        if not d or not eligible(d, source_device):
            raise RuntimeError("Device is mounted, busy, fixed/internal or contains the recovery image")
        expected_dev = f"{os.major(st.st_rdev)}:{os.minor(st.st_rdev)}"
        if d["maj:min"] != expected_dev or d["size"] < info.st_size:
            raise RuntimeError("Target changed or is too small")
        print(f"ERASE ENTIRE DEVICE: {dev} {d.get('model')} {d.get('serial')} ({d['size']} bytes)")
        if input(f"Type ERASE {dev} to continue: ") != f"ERASE {dev}":
            raise RuntimeError("Cancelled")
        if input("Type RESTORE CLASSIC to confirm: ") != "RESTORE CLASSIC":
            raise RuntimeError("Cancelled")
        fd = os.open(dev, os.O_RDWR | os.O_EXCL | os.O_CLOEXEC)
        with os.fdopen(fd, "r+b", buffering=0) as target:
            # Reject a device replaced between enumeration and exclusive open.
            opened = os.fstat(target.fileno())
            if not stat.S_ISBLK(opened.st_mode) or opened.st_rdev != st.st_rdev:
                raise RuntimeError("Target device identity changed")
            if target.seek(0, os.SEEK_END) < info.st_size:
                raise RuntimeError("Target became too small")
            target.seek(0)
            image.seek(0)
            h = hashlib.sha256()
            remaining = info.st_size
            while remaining:
                data = image.read(min(CHUNK, remaining))
                if not data:
                    raise RuntimeError("Recovery image changed while reading")
                h.update(data)
                view = memoryview(data)
                while view:
                    n = target.write(view)
                    if not n:
                        raise RuntimeError("Device write failed")
                    view = view[n:]
                remaining -= len(data)
            os.fsync(target.fileno())
            if h.hexdigest() != args.sha256:
                raise RuntimeError("Image changed during recovery; do not boot the card")
            if digest(target, info.st_size) != args.sha256:
                raise RuntimeError("Read-back mismatch; do not boot the card")
        print("Classic image restored and verified byte-for-byte. Safely remove the card.")


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, subprocess.SubprocessError, ValueError) as exc:
        sys.exit(f"Recovery refused/failed: {exc}")
