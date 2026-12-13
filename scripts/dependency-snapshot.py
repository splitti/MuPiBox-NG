#!/usr/bin/env python3
"""Emit a resolved Go dependency snapshot for the exact clean main commit.

Use GitHub's dependency submission API separately. This tool performs no writes
to GitHub, reads no credentials and never includes local module-cache paths.
"""
import datetime
import json
import subprocess
from urllib.parse import quote

def run(*cmd):
    return subprocess.check_output(cmd, text=True).strip()

def main():
    if run("git", "branch", "--show-current") != "main" or run("git", "status", "--porcelain"):
        raise SystemExit("Use a clean checkout of the default main branch.")
    sha = run("git", "rev-parse", "HEAD")
    raw = run("go", "list", "-mod=readonly", "-m", "-json", "all")
    dec = json.JSONDecoder()
    modules = {}
    while raw.strip():
        mod, n = dec.raw_decode(raw.lstrip())
        raw = raw.lstrip()[n:]
        modules[mod["Path"]] = mod
    project = next(m["Path"] for m in modules.values() if m.get("Main"))
    if any("Replace" in m for m in modules.values()):
        raise SystemExit("Module replacements require separate dependency review.")
    def key(path):
        return path + "@" + modules[path]["Version"]
    resolved = {}
    for path, mod in modules.items():
        if path == project:
            continue
        if not mod.get("Version") or path.startswith(("/", ".")):
            raise SystemExit("Unsupported module identity.")
        resolved[key(path)] = {
            "package_url": "pkg:golang/" + quote(path, safe="/") + "@" + quote(mod["Version"], safe=".+-"),
            "relationship": "indirect" if mod.get("Indirect") else "direct",
            "dependencies": [],
        }
    for line in run("go", "mod", "graph").splitlines():
        a, b = line.split()
        path, _, version = a.partition("@")
        child = b.partition("@")[0]
        if path in modules and child in modules and path != project and child != project and version == modules[path].get("Version"):
            resolved[key(path)]["dependencies"].append(key(child))
    for value in resolved.values():
        value["dependencies"] = sorted(set(value["dependencies"]))
    print(json.dumps({
        "version": 0, "sha": sha, "ref": "refs/heads/main",
        "job": {"correlator": "mupibox-resolved-go-modules", "id": sha},
        "detector": {"name": "Go module selection", "version": "1.0.0", "url": "https://go.dev/ref/mod"},
        "scanned": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds").replace("+00:00", "Z"),
        "manifests": {"go.mod": {"name": "go.mod", "file": {"source_location": "go.mod"}, "resolved": resolved}},
    }, indent=2))

if __name__ == "__main__":
    main()
