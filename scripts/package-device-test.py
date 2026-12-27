#!/usr/bin/env python3
"""Package ARM64 device runtime from reviewed source and local builds; never signs, installs or uploads."""
import argparse
import base64
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import re
import runpy
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parent.parent
CORE = {"mupibox", "mupibox-system-agent", "mupibox-updater", "mupi-update", "mupibox-boot-confirm", "mupibox-classic-migrate", "mupibox-acme"}
MAX_FILE = 100 * 1024 * 1024

def require(ok, message):
    if not ok:
        raise ValueError(message)

def git(*args):
    return subprocess.check_output(["git", "-C", str(ROOT), *args], stderr=subprocess.DEVNULL)

def digest(data):
    return hashlib.sha256(data).hexdigest()

def file_digest(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()

def safe(path):
    return (isinstance(path, str) and re.fullmatch(r"[A-Za-z0-9._+ /@-]+", path)
            and all(s not in ("", ".", "..") for s in path.split("/")))

def runtime_path(path):
    if path in {"assets/game-music/"+n for n in ("enemy-yawn-s16le-48k.pcm","gameover-theme2-s16le-48k.pcm","level-looptown-s16le-24k.pcm","menu-719854-s16le-24k.pcm","victory-lively-meadow-s16le-48k.pcm")}:
        return True
    # This raster badge is used by Music Assistant media, not a direct provider.
    if path == "ui/qtquick/assets/source-badges/tidal.png":
        return True
    return (safe(path) and path.split("/")[0] in
            {"bin","coloring-pages","deploy","providers","scripts","system-sounds","ui","LICENSE","LICENSES","NOTICE","THIRD_PARTY_NOTICES.txt"}
            and not re.search(r"(?i)(^|/)(\.git|\.ai|\.claude|docs|tests?|private|experimental)(/|$)|tidal|youtube|ytmusic|\.md$",path))

def source(path, tracked):
    require(safe(path) and path in tracked, "Missing tracked file: "+path)
    return git("show","HEAD:"+path)

def core_inputs(path, commit, version):
    require((path/"VERSION").read_text().strip()==version and (path/"SOURCE_COMMIT").read_text().strip()==commit and not (path/"BUILD_STATUS").exists(),"Core build identity mismatch")
    core={}
    for line in (path/"SHA256SUMS").read_text().splitlines():
        sha,name=line.split()
        require(name in CORE and name not in core and re.fullmatch(r"[0-9a-f]{64}",sha),"Invalid build checksum list")
        p=path/name
        require(p.is_file() and not p.is_symlink() and p.stat().st_size<=MAX_FILE,"Invalid core file")
        b=p.read_bytes()
        require(digest(b)==sha and b[:6]==b"\x7fELF\x02\x01" and b[18:20]==b"\xb7\x00","Core hash or architecture mismatch")
        core[name]=b
    require(set(core)==CORE,"Incomplete core build")
    return core

def built_sendspin_inputs(path, tracked):
    require(path is not None and path.is_dir() and not path.is_symlink(),"Build Go Sendspin first; supply --sendspin-dir")
    receipt=path/"sendspin-build.json"
    require(receipt.is_file() and not receipt.is_symlink() and receipt.stat().st_size<=65536,"Missing Sendspin build receipt")
    d=json.loads(receipt.read_text())
    names={"scripts/build-sendspin-player.sh", *("patches/sendspin-v1.8.2-mupibox-"+p+".patch" for p in ("volume","clock","discovery","dependencies","idle","order"))}
    require(d["schema"]==1 and d["upstream_commit"]=="830294f67f2a19607a7cdab0e11a3a3f71bd2749" and set(d["inputs"])==names,"Sendspin source identity mismatch")
    for p,h in d["inputs"].items():
        require(digest(source(p,tracked))==h,"Sendspin recipe mismatch: "+p)
    v=source("release/versions/sendspin-version.txt",tracked).decode().strip()
    require(d["version"]==v and d["toolchain"]=="go1.26.12","Sendspin build version mismatch")
    require(set(d["outputs"])=={"sendspin-player","sendspin-version","sendspin-dependencies.txt"},"Incomplete Sendspin outputs")
    outputs={}
    for p,h in d["outputs"].items():
        f=path/p
        require(f.is_file() and not f.is_symlink() and f.stat().st_size<=MAX_FILE,"Invalid Sendspin output")
        b=f.read_bytes()
        require(digest(b)==h,"Sendspin output checksum mismatch")
        outputs[p]=b
    require(outputs["sendspin-version"]==source("release/versions/sendspin-version.txt",tracked),"Sendspin version file mismatch")
    require(outputs["sendspin-dependencies.txt"]==source("LICENSES/sendspin-dependencies.txt",tracked),"Sendspin license inventory differs")
    b=outputs["sendspin-player"]
    require(b[:6]==b"\x7fELF\x02\x01" and b[18:20]==b"\xb7\x00","Sendspin is not ARM64")
    build_info=subprocess.check_output(["go","version","-m",str(path/"sendspin-player")],text=True)
    require(build_info.splitlines()[0].endswith("go1.26.12"),"Unexpected Go runtime in Sendspin")
    for mod,version in (("golang.org/x/net","v0.65.0"),("golang.org/x/sys","v0.51.0")):
        require(any(l.split()[:3]==["dep",mod,version] for l in build_info.splitlines()),"Unexpected Sendspin dependency: "+mod)
    return b, d


def built_native_inputs(kind, path, tracked):
    require(path.is_dir() and not path.is_symlink(),"Missing native runtime build")
    rec=path/"runtime-build.json"
    require(rec.is_file() and not rec.is_symlink() and rec.stat().st_size<=65536,"Missing native build receipt")
    helper=runpy.run_path(str(ROOT/"scripts/runtime-build-receipt.py"))
    actual=helper["receipt"](kind,ROOT,path)
    supplied=json.loads(rec.read_text())
    require(actual==supplied,"Native runtime build receipt differs")
    for p,h in actual["inputs"].items():
        require(digest(source(p,tracked))==h,"Native runtime recipe differs")
    return (path/actual["binary"]).read_bytes(),actual


def main():
    os.umask(0o077)
    ap=argparse.ArgumentParser(description=__doc__)
    for name in ("core-dir","out","cpp-dir","qt-dir"):
        ap.add_argument("--"+name,type=Path,required=True)
    ap.add_argument("--sendspin-dir",type=Path,required=True)
    ap.add_argument("--stable-build",action="store_true",help="Allow an unsigned numeric stable version build; does not publish")
    a=ap.parse_args()
    require(not git("status","--porcelain").strip(),"Clean committed checkout required")
    commit=git("rev-parse","HEAD").decode().strip()
    tracked={p.decode() for p in git("ls-files","-z").split(b"\0") if p}
    version=source("VERSION",tracked).decode().strip()
    require(re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+" if a.stable_build else r"[0-9]+\.[0-9]+\.[0-9]+-test\.[0-9]+(?:-source\.[0-9]+)?",version),"Invalid requested release version")
    policy=json.loads(source("release/runtime-inputs.json",tracked))
    require(policy["schema"]==2 and all(runtime_path(p) and e["mode"] in (0o644,0o755) for p,e in policy["files"].items()),"Invalid runtime inventory")
    require(all("ui/qtquick/"+p.name in policy["files"] for p in (ROOT/"ui/qtquick").glob("*.qml")),"Unmapped root QML component")
    core=core_inputs(a.core_dir,commit,version)
    sendspin, sendspin_receipt=built_sendspin_inputs(a.sendspin_dir,tracked)
    cpp, cpp_receipt=built_native_inputs("cpp",a.cpp_dir,tracked)
    qt, qt_receipt=built_native_inputs("qt",a.qt_dir,tracked)
    out=a.out.absolute()
    require(not out.exists() and not out.is_symlink() and out.parent.is_dir() and out.parent.resolve()==out.parent and out!=ROOT and ROOT not in out.parents,"Use a new output directory outside source")
    prefix=f"mupibox-ng-{version}-linux-arm64"
    with tempfile.TemporaryDirectory(prefix=".device-test-",dir=out.parent) as tmp:
        tmp=Path(tmp);artifact=tmp/(prefix+".tar.gz");packed={}
        with artifact.open("xb") as raw, gzip.GzipFile(filename="",fileobj=raw,mode="wb",mtime=0,compresslevel=5) as gz, tarfile.open(fileobj=gz,mode="w|") as archive:
            def add(name,b,mode):
                require(len(b)<=MAX_FILE,"Member exceeds limit")
                item=tarfile.TarInfo(prefix+"/"+name);item.size=len(b);item.mode=mode;item.uid=item.gid=0;item.mtime=0
                archive.addfile(item,io.BytesIO(b))
                packed[name]={"sha256":digest(b),"mode":mode}
            for path,e in sorted(policy["files"].items()):
                kind=e["input"]
                if kind=="core":
                    require(path.startswith("bin/") and path[4:] in CORE,"Unexpected core executable")
                    b=core[path[4:]]
                elif kind=="built-sendspin":
                    require(path=="bin/sendspin-player","Unexpected Sendspin destination")
                    b=sendspin
                elif kind=="built-cpp":
                    require(path=="bin/sendspin-cpp-player","Unexpected C++ player destination")
                    b=cpp
                elif kind=="built-qt":
                    require(path=="bin/mupi-qt-guest-runner","Unexpected Qt runner destination")
                    b=qt
                elif kind=="source":b=source(e["path"],tracked)
                elif kind=="base64-image":
                    require(path=="ui/qtquick/assets/mupibox-startscreen.jpg","Unexpected image conversion")
                    chunks=sorted(p for p in tracked if re.fullmatch(r"ui/qtquick/assets/mupibox-startscreen\.jpg\.b64\.[0-9]+",p))
                    require(chunks,"Missing image")
                    b=base64.b64decode(b"".join(source(p,tracked).strip() for p in chunks),validate=True)
                    require(b.startswith(b"\xff\xd8") and b.endswith(b"\xff\xd9"),"Invalid JPEG")
                else:raise ValueError("Unknown runtime input")
                add(path,b,e["mode"])
            add("VERSION",(version+"\n").encode(),0o644)
            add("SOURCE_COMMIT",(commit+"\n").encode(),0o644)
        sha=file_digest(artifact)
        (tmp/"SHA256SUMS").write_text(sha+"  "+artifact.name+"\n")
        (tmp/"BUILD-PROVENANCE.json").write_text(json.dumps({"source_commit":commit,"version":version,"artifact_sha256":sha,"files":packed,"inherited_runtime":[],"built_sendspin":sendspin_receipt,"built_cpp":cpp_receipt,"built_qt":qt_receipt,"status":"local unsigned device artifact, not approved for official publication"},indent=2)+"\n")
        require(not out.exists(),"Destination appeared")
        out.mkdir(mode=0o700)
        for p in tmp.iterdir():p.rename(out/p.name)
    print("Local ARM64 device artifact built without historical release inputs; nothing published.")

if __name__=="__main__":
    try:main()
    except (ValueError, KeyError, AttributeError, OSError, tarfile.TarError, subprocess.SubprocessError) as e:
        raise SystemExit("Package refused: "+(str(e) if isinstance(e,ValueError) else type(e).__name__))
