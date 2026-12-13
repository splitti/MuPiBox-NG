#!/usr/bin/env python3
"""Record and validate local C++/Qt runtime builds. Not a signature."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess

CPP_INPUTS = (
    "scripts/build-sendspin-cpp-bookworm.sh",
    "patches/sendspin-cpp-cli-v1.0.1-mupibox-volume.patch",
    "patches/sendspin-cpp-cli-v1.0.1-mupibox-live-volume.patch",
    "tests/sendspin_cpp_gain.cpp",
)
QT_INPUTS = (
    "scripts/build-qt-guest-runner.sh",
    "tools/mupi-notes-qt-community/guest-runner/CMakeLists.txt",
    "tools/mupi-notes-qt-community/guest-runner/main.cpp",
)
CPP_REVISIONS = {
    "ee76f35f851a468e9eae01f22354a38a98d85129",
    "a10289a838a0c3e777efdd73b8ad19506b8f2bc9",
    "32520135092970120a5ac165cf45f48e658c421d",
    "d0cadb9ded5779d2de8f957530c77845c42770bd",
    "3e9ce44c56ab8007261d68c511f0162599542aa2",
    "64fae7676bd8fe31f7cb4bcde7a6841892dad65e",
    "a1e08809a1b8f65cd91765ba7d68a6d00648ad61",
    "ee95ec6f6b633789ec31e0e44877f6cc7fe7cf67",
    "865ad9d831e7dc76bb9c142607bae33fc75648e7",
    "22244de5a79bd1d6d623c32e72bf1954b56235be",
}
def require(ok, message):
    if not ok:
        raise ValueError(message)
def sha(p):
    require(p.is_file() and not p.is_symlink() and p.stat().st_size <= 100*1024*1024, "Invalid build file")
    with p.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()
def elf(path, kind):
    with path.open("rb") as f:
        b=f.read(20)
    require(b[:6]==b"\x7fELF\x02\x01" and b[18:20]==b"\xb7\x00", "Expected ARM64 executable")
    dynamic=subprocess.check_output(["readelf","-d",str(path)],text=True)
    require(not re.search(r"RPATH|RUNPATH",dynamic),"Unexpected runtime search path")
    libs=set(re.findall(r"Shared library: \[([^\]]+)\]",dynamic))
    required={"libdns_sd.so.1","libpipewire-0.3.so.0"} if kind=="cpp" else {"libQt6Quick.so.6","libQt6Gui.so.6","libQt6Core.so.6"}
    require(required <= libs,"Required runtime linkage missing")
    version=subprocess.check_output(["readelf","-V",str(path)],text=True)
    glibc={tuple(map(int,x.split("."))) for x in re.findall(r"\bGLIBC_([0-9.]+)",version)}
    require(glibc and max(glibc)<=(2,36),"Unsupported glibc ABI")
    return {"architecture":"aarch64","glibc_max":".".join(map(str,max(glibc))),"libraries":sorted(libs)}
def receipt(kind, root, output):
    paths=CPP_INPUTS if kind=="cpp" else QT_INPUTS
    name="sendspin-cpp-player" if kind=="cpp" else "mupi-qt-guest-runner"
    p=output/name
    d={"schema":1,"kind":kind,"inputs":{x:sha(root/x) for x in paths},"binary":name,"sha256":sha(p),"abi":elf(p,kind)}
    if kind=="cpp":
        revisions=set(re.findall(r"\b[0-9a-f]{40}\b",(output/"sources.txt").read_text()))
        require(revisions==CPP_REVISIONS,"C++ upstream source inventory differs")
        notice=(root/"LICENSES/sendspin-cpp-dependencies.txt").read_text()
        licenses=[f for f in (output/"licenses").rglob("*") if f.is_file()]
        require(len(licenses)==13,"Unexpected upstream license inventory")
        require(all(f.read_text(errors="replace").strip() in notice for f in licenses),"Missing upstream license text")
        d["upstream_revisions"]=sorted(revisions)
        d["license_sha256"]=sha(root/"LICENSES/sendspin-cpp-dependencies.txt")
    return d
def main():
    a=argparse.ArgumentParser(description=__doc__)
    a.add_argument("kind",choices=("cpp","qt"))
    a.add_argument("--source-dir",type=Path,required=True)
    a.add_argument("--output-dir",type=Path,required=True)
    v=a.parse_args()
    d=receipt(v.kind,v.source_dir,v.output_dir)
    with (v.output_dir/"runtime-build.json").open("x") as f:
        json.dump(d,f,indent=2,sort_keys=True)
        f.write("\n")
if __name__=="__main__":
    main()
