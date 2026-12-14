#!/usr/bin/env python3
"""Maintainer-only, local evidence archive; no GitHub writes or PR code execution."""
import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path
import stat
import subprocess
from cla_gate import evaluate, BOT_ID

REPO = "splitti/MuPiBox-NG"

def api(path):
    return json.loads(subprocess.check_output(["gh","api","repos/"+REPO+path]))

def pages(path):
    out=[]
    for n in range(1,11):
        batch=api(path+f"?per_page=100&page={n}")
        if not isinstance(batch,list):raise ValueError("Invalid response")
        out.extend(batch)
        if len(batch)<100:return out
    raise ValueError("Pagination limit")

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("pr",type=int)
    parser.add_argument("--archive",required=True,type=Path,help="Existing owner-only directory outside checkout")
    args=parser.parse_args()
    root=Path(subprocess.check_output(["git","rev-parse","--show-toplevel"],text=True).strip())
    head=subprocess.check_output(["git","rev-parse","HEAD"],text=True).strip()
    if args.pr<1 or head!=api("/branches/main")["commit"]["sha"] or subprocess.check_output(["git","status","--porcelain"],cwd=root).strip():
        raise ValueError("Use exact clean remote main checkout")
    if args.archive.is_symlink():raise ValueError("Symlink archive")
    dest=args.archive.resolve(strict=True)
    st=dest.stat()
    if not stat.S_ISDIR(st.st_mode) or st.st_uid!=os.getuid() or st.st_mode&0o077 or dest==root or root in dest.parents:
        raise ValueError("Archive must be owner-only and outside repository")
    pr=api(f"/pulls/{args.pr}")
    if pr["state"]!="open" or pr["base"]["ref"] not in ("main","develop"):raise ValueError("Not an open protected-branch PR")
    sha=pr["head"]["sha"]
    agreement=(root/"CLA.md").read_bytes()
    policy=json.loads((root/".github/cla-policy.json").read_text())
    owner=api("")["owner"]["id"]
    commits=pages(f"/pulls/{args.pr}/commits")
    comments=pages(f"/issues/{args.pr}/comments")
    ok,reason=evaluate(pr,commits,comments,owner,policy,agreement)
    if not ok:raise ValueError(reason)
    users={u["id"]:u["login"] for u in [pr["user"]]+[c["author"] for c in commits]}
    required=set(users)-{owner,BOT_ID}
    if not required:raise ValueError("No external individual CLA required")
    digest=hashlib.sha256(agreement).hexdigest()
    phrase=f'I accept MuPiBox NG CLA {policy["version"]} ({digest}) for revision {sha}.'
    accepted=[{k:c[k] for k in ("id","body","created_at","updated_at","html_url")}|{"user_id":c["user"]["id"]} for c in comments if c.get("user") and c["user"]["id"] in required and c.get("body","").strip()==phrase and c["created_at"]==c["updated_at"]]
    if required!={c["user_id"] for c in accepted}:raise ValueError("Incomplete acceptance")
    current=api(f"/pulls/{args.pr}")
    if current["head"]["sha"]!=sha or current["base"]["sha"]!=pr["base"]["sha"] or current["base"]["ref"]!=pr["base"]["ref"]:raise ValueError("PR changed")
    record={"schema":1,"repository":REPO,"pr":args.pr,"head":sha,"base":pr["base"]["sha"],"policy":policy,"policy_commit":head,"agreement":agreement.decode(),"contributors":users,"commits":[{"sha":c["sha"],"author_id":c["author"]["id"]} for c in commits],"acceptances":accepted,"recorded_at":datetime.datetime.now(datetime.timezone.utc).isoformat(),"maintainer_review":"Required before merge; evidence only"}
    os.umask(0o077)
    file=dest/f"pr-{args.pr}-{sha}.json"
    with file.open("x") as f:json.dump(record,f,ensure_ascii=False,indent=2);f.write("\n")
    print("Private evidence archived. Verify identities, rights and unchanged revision before merging.")
if __name__=="__main__":main()
