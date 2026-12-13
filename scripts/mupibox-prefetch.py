#!/usr/bin/env python3
"""Early page-cache prefetch for the MuPiBox touch UI (boot-time optimisation).

Cold-starting Qt EGLFS from an SD card costs ~5 s because ~140 MB of shared
libraries (Mesa/LLVM, Qt, ICU ...) are demand-paged in small random reads.
Reading whole files is slower still, so this tool records only the pages the UI
actually touched and replays them with posix_fadvise(WILLNEED) very early in
boot, in parallel to the display driver coming up (mupibox-ui waits for it).

  mupibox-prefetch record [--cold]  store the pages the running UI has resident;
                                    --cold first restarts the UI with an empty page
                                    cache for an exact working set (deploy/installer)
  mupibox-prefetch run              replay the stored plan (mupibox-prefetch.service)

A plan whose files changed (package update) is deleted, so the record service
(mupibox-prefetch-record.service) rebuilds it on the next boot.

The plan is only a hint: stale entries (file changed or removed) are skipped and
any error is non-fatal, so it can never block or break boot.
"""
import ctypes
import json
import mmap
import os
import subprocess
import sys
import time

PLAN = os.environ.get("MUPIBOX_PREFETCH_PLAN", "/var/lib/mupibox-ng/prefetch-plan.json")
UI_UNIT = "mupibox-ui.service"
EXTRA_DIRS = ["/opt/mupibox-release/current/ui/qtquick"]
MERGE_GAP = 128 * 1024
PAGE = os.sysconf("SC_PAGE_SIZE")


def sh(*args):
    return subprocess.run(args, capture_output=True, text=True)


def resident_ranges(path):
    size = os.path.getsize(path)
    if size == 0:
        return []
    libc = ctypes.CDLL("libc.so.6", use_errno=True)
    libc.mincore.argtypes = [ctypes.c_void_p, ctypes.c_size_t, ctypes.c_void_p]
    fd = os.open(path, os.O_RDONLY)
    try:
        m = mmap.mmap(fd, size, flags=mmap.MAP_PRIVATE, prot=mmap.PROT_READ | mmap.PROT_WRITE)
        try:
            pages = (size + PAGE - 1) // PAGE
            vec = (ctypes.c_ubyte * pages)()
            addr = ctypes.addressof(ctypes.c_char.from_buffer(m))
            if libc.mincore(addr, size, vec) != 0:
                return []
            runs, start = [], None
            for i in range(pages):
                if vec[i] & 1:
                    if start is None:
                        start = i
                elif start is not None:
                    runs.append([start * PAGE, (i - start) * PAGE])
                    start = None
            if start is not None:
                runs.append([start * PAGE, (pages - start) * PAGE])
        finally:
            m.close()
    finally:
        os.close(fd)
    merged = []
    for off, ln in runs:
        if merged and off - (merged[-1][0] + merged[-1][1]) <= MERGE_GAP:
            merged[-1][1] = off + ln - merged[-1][0]
        else:
            merged.append([off, ln])
    return merged


def wait_ui_ready(since, timeout=60):
    end = time.time() + timeout
    while time.time() < end:
        out = sh("journalctl", "-u", "mupibox-ng", "--since", "@%d" % int(since - 1), "--no-pager", "-o", "short-unix").stdout
        for line in out.splitlines():
            if "MUPIBOX_UI_READY" in line and float(line.split()[0]) >= since:
                return True
        time.sleep(0.2)
    return False


def record(cold):
    if os.geteuid() != 0:
        sys.exit("record must run as root")
    if cold:
        sh("systemctl", "stop", UI_UNIT)
        time.sleep(1.5)
        sh("sync")
        with open("/proc/sys/vm/drop_caches", "w") as f:
            f.write("3\n")
        start = time.time()
        sh("systemctl", "start", UI_UNIT)
        if not wait_ui_ready(start):
            sys.exit("UI did not report MUPIBOX_UI_READY; plan not written")
        time.sleep(2)
    pid = sh("systemctl", "show", UI_UNIT, "-p", "MainPID", "--value").stdout.strip()
    paths = []
    with open("/proc/%s/maps" % pid) as maps:
        for line in maps:
            parts = line.split()
            if len(parts) >= 6 and parts[5].startswith("/") and parts[5] not in paths:
                paths.append(parts[5])
    for base in EXTRA_DIRS:
        for root, _, names in os.walk(base):
            for n in sorted(names):
                p = os.path.join(root, n)
                if p not in paths:
                    paths.append(p)
    files, total = [], 0
    for p in paths:
        try:
            if not os.path.isfile(p):
                continue
            st = os.stat(p)
            ranges = resident_ranges(p)
            if not ranges:
                continue
            total += sum(r[1] for r in ranges)
            files.append({"path": p, "size": st.st_size, "mtime": int(st.st_mtime), "ranges": ranges})
        except (OSError, ValueError, BufferError):
            continue
    os.makedirs(os.path.dirname(PLAN), exist_ok=True)
    tmp = PLAN + ".tmp"
    with open(tmp, "w") as f:
        json.dump({"version": 1, "files": files}, f)
    os.chmod(tmp, 0o644)
    os.replace(tmp, PLAN)
    print("prefetch plan: %d files, %.0f MB -> %s" % (len(files), total / 1e6, PLAN))


def run():
    try:
        with open("/proc/meminfo") as f:
            avail = next(int(l.split()[1]) for l in f if l.startswith("MemAvailable:"))
        if avail < 300 * 1024:
            return
        with open(PLAN) as f:
            plan = json.load(f)
    except (OSError, ValueError, StopIteration):
        return
    entries = plan.get("files", [])
    stale = 0
    for entry in entries:
        try:
            st = os.stat(entry["path"])
            if st.st_size != entry["size"] or int(st.st_mtime) != entry["mtime"]:
                stale += 1
                continue
            fd = os.open(entry["path"], os.O_RDONLY)
            try:
                for off, ln in entry["ranges"]:
                    os.posix_fadvise(fd, off, ln, os.POSIX_FADV_WILLNEED)
            finally:
                os.close(fd)
        except (OSError, KeyError):
            stale += 1
            continue
    if entries and stale * 10 > len(entries):
        try:
            os.remove(PLAN)
        except OSError:
            pass


if __name__ == "__main__":
    if len(sys.argv) in (2, 3) and sys.argv[1] == "record" and (len(sys.argv) == 2 or sys.argv[2] == "--cold"):
        record(len(sys.argv) == 3)
    elif len(sys.argv) == 2 and sys.argv[1] == "run":
        run()
    else:
        sys.exit(__doc__)
