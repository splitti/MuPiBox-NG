#!/usr/bin/env python3
"""Read-only verification of the exact reviewed runtime inventory and local build record."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import tarfile

def need(ok,message):
    if not ok: raise ValueError(message)
def verify(artifact, provenance):
    root=Path(__file__).resolve().parents[1]
    d=json.loads(provenance.read_text())
    commit=subprocess.check_output(["git","-C",str(root),"rev-parse","HEAD"],text=True).strip()
    need(commit==d["source_commit"],"Source revision mismatch")
    version=(root/"VERSION").read_text().strip()
    need(version==d["version"] and not d["inherited_runtime"],"Version or inherited runtime mismatch")
    policy=json.loads((root/"release/runtime-inputs.json").read_text())
    need(policy["schema"]==2,"Unsupported inventory")
    expected=set(policy["files"])|{"VERSION","SOURCE_COMMIT"}
    need(expected==set(d["files"]),"Package record differs from runtime inventory")
    with artifact.open("rb") as f: need(hashlib.file_digest(f,"sha256").hexdigest()==d["artifact_sha256"],"Artifact checksum mismatch")
    prefix=f"mupibox-ng-{version}-linux-arm64/"
    seen=set();total=0
    with tarfile.open(artifact,"r|gz") as t:
        for m in t:
            need(m.isfile() and m.name.startswith(prefix),"Unexpected archive type or root")
            path=m.name[len(prefix):]
            need(path in expected and path not in seen,"Unexpected/duplicate package path")
            seen.add(path);total+=m.size
            need(0<=m.size<=100*1024*1024 and total<=512*1024*1024,"Expansion limit")
            raw=t.extractfile(m).read()
            record=d["files"][path]
            need(hashlib.sha256(raw).hexdigest()==record["sha256"] and m.mode==record["mode"],"File checksum/mode mismatch: "+path)
            if path in policy["files"]:
                e=policy["files"][path]
                need(m.mode==e["mode"],"Inventory mode mismatch")
                if e["input"]=="source":
                    b=subprocess.check_output(["git","-C",str(root),"show","HEAD:"+e["path"]])
                    need(b==raw,"Runtime source differs: "+path)
            elif path=="VERSION":need(raw==(version+"\n").encode(),"Wrong VERSION")
            elif path=="SOURCE_COMMIT":need(raw==(commit+"\n").encode(),"Wrong SOURCE_COMMIT")
    need(seen==expected,"Incomplete device package")
    print("Verified",len(seen),"runtime files; no inherited release inputs.")
if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("artifact",type=Path)
    p.add_argument("provenance",type=Path)
    a=p.parse_args()
    verify(a.artifact,a.provenance)
