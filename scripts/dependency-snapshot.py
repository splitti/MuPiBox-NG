#!/usr/bin/env python3
"""Emit a resolved Go dependency snapshot for the exact clean main commit.

Use GitHub's dependency submission API separately. This tool performs no writes
to GitHub, reads no credentials and never includes local module-cache paths.
"""
import datetime
import json
import os
import subprocess
from urllib.parse import quote

def run(*cmd, cwd="."):
    return subprocess.check_output(cmd, text=True, cwd=cwd).strip()

def main():
    if run("git", "branch", "--show-current") != "main" or run("git", "status", "--porcelain"):
        raise SystemExit("Use a clean checkout of the default main branch.")
    sha = run("git", "rev-parse", "HEAD")
    manifests = {}
    # The certificate helper is a module of its own. lego knows some 200 DNS
    # providers; only what go.mod lists for the few used here is compiled in.
    for directory in (".", "cmd/mupibox-acme"):
        location = os.path.normpath(directory + "/go.mod")
        manifests[location] = {"name": location, "file": {"source_location": location}, "resolved": resolve(directory)}
    print(json.dumps({
        "version": 0, "sha": sha, "ref": "refs/heads/main",
        "job": {"correlator": "mupibox-resolved-go-modules", "id": sha},
        "detector": {"name": "Go module selection", "version": "1.0.0", "url": "https://go.dev/ref/mod"},
        "scanned": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds").replace("+00:00", "Z"),
        "manifests": manifests,
    }, indent=2))

def resolve(directory):
    required = {r["Path"] for r in json.loads(run("go", "mod", "edit", "-json", cwd=directory)).get("Require") or []}
    raw = run("go", "list", "-mod=readonly", "-m", "-json", "all", cwd=directory)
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
        if path == project or directory != "." and path not in required:
            continue
        if not mod.get("Version") or path.startswith(("/", ".")):
            raise SystemExit("Unsupported module identity.")
        resolved[key(path)] = {
            "package_url": "pkg:golang/" + quote(path, safe="/") + "@" + quote(mod["Version"], safe=".+-"),
            "relationship": "indirect" if mod.get("Indirect") else "direct",
            "dependencies": [],
        }
    for line in run("go", "mod", "graph", cwd=directory).splitlines():
        a, b = line.split()
        path, _, version = a.partition("@")
        child = b.partition("@")[0]
        if path in modules and child in modules and path != project and child != project and version == modules[path].get("Version"):
            if key(path) in resolved and key(child) in resolved:
                resolved[key(path)]["dependencies"].append(key(child))
    for value in resolved.values():
        value["dependencies"] = sorted(set(value["dependencies"]))
    return resolved

if __name__ == "__main__":
    main()
