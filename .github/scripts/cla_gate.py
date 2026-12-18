"""Trusted-base CLA check. PR content is API data only; never execute PR code."""
import hashlib
import json
import os
from pathlib import Path
import re
import sys
import urllib.request

CONTEXT = "CLA / acceptance"
SHA = re.compile(r"[0-9a-f]{40}")
BOT_ID = 49699333
PROTECTED_BRANCHES = {"main", "develop"}
COAUTHOR = re.compile(r"(?im)^\s*co-authored-by\s*:")
# Co-author trailers that name an AI tool rather than a person. A match grants
# nothing by itself. It is accepted only in a pull request that the
# authenticated project owner opened from this repository, where every commit
# is authored by the owner's account and the PR description discloses the
# tool. Any other co-author still requires a separate rights review. Adding an
# identity here requires maintainer review.
AI_ASSISTANTS = {
    "Claude": re.compile(r"Claude(?: [A-Za-z0-9.\-]+){0,4} <noreply@anthropic\.com>"),
}
AI_DISCLOSURE = re.compile(r"(?ims)^##[ \t]+AI assistance and code provenance[ \t]*$(.*?)(?=^##[ \t]|\Z)")

def coauthor_trailers(message):
    """Every line the co-author check flags, reduced to the text after the colon."""
    return [message[m.end():].split("\n", 1)[0].strip() for m in COAUTHOR.finditer(message)]

def ai_tools(trailers):
    """The AI tools the trailers name, or None if any trailer names something else."""
    tools = set()
    for trailer in trailers:
        tool = next((name for name, pattern in AI_ASSISTANTS.items() if pattern.fullmatch(trailer)), None)
        if tool is None:
            return None
        tools.add(tool)
    return tools

def ai_disclosed(body, tools):
    """The PR description names every tool in its AI assistance section."""
    section = AI_DISCLOSURE.search(body or "")
    return bool(section) and all(re.search(r"(?i)\b" + re.escape(t) + r"\b", section.group(1)) for t in tools)

def owner_pull_request(pr, ids, owner_id):
    """Opened by the owner's account from this repository, all commits authored by it."""
    head_repo = (pr.get("head", {}).get("repo") or {}).get("id")
    base_repo = (pr.get("base", {}).get("repo") or {}).get("id")
    return ids == {owner_id} and isinstance(base_repo, int) and head_repo == base_repo

def evaluate(pr, commits, comments, owner_id, policy, agreement):
    if not SHA.fullmatch(pr["head"]["sha"]):
        return False, "Invalid revision"
    if not commits or len(commits) != pr["commits"]:
        return False, "Incomplete contributor list; manual review required"
    users = [pr.get("user")] + [c.get("author") for c in commits]
    if any(not u or not isinstance(u.get("id"), int) for u in users):
        return False, "Unidentified author; manual rights review required"
    ids = {u["id"] for u in users}
    trailers = [t for c in commits for t in coauthor_trailers(c["commit"]["message"])]
    if trailers:
        tools = ai_tools(trailers)
        if tools is None or not owner_pull_request(pr, ids, owner_id):
            return False, "Co-authored contribution; separate rights review required"
        if not ai_disclosed(pr.get("body"), tools):
            return False, "AI co-author trailer requires AI disclosure in the pull request"
        return True, "Project owner with disclosed AI assistance (" + ", ".join(sorted(tools)) + ")"
    if ids == {owner_id}:
        return True, "Project owner only"
    if ids == {BOT_ID} and all(u.get("type") == "Bot" and u.get("login") == "dependabot[bot]" for u in users):
        return True, "Dependency bot only; maintainer rights review required"
    if any(u.get("type") != "User" for u in users):
        return False, "Unknown bot or nonhuman author; manual review required"
    if not policy.get("active"):
        return False, "CLA draft not active; external contributions blocked"
    digest = hashlib.sha256(agreement).hexdigest()
    if digest != policy.get("agreement_sha256") or not re.fullmatch(r"[0-9]+\.[0-9]+",policy.get("version","")):
        return False, "Agreement version or hash not approved"
    phrase = f'I accept MuPiBox NG CLA {policy["version"]} ({digest}) for revision {pr["head"]["sha"]}.'
    signed = {c["user"]["id"] for c in comments
              if c.get("user") and c.get("body","").strip() == phrase
              and c.get("created_at") == c.get("updated_at")}
    if not ids - {owner_id} <= signed:
        return False, "Missing exact versioned acceptance for all authors"
    return True, "Versioned acceptance recorded; maintainer review required"

# Workflows whose completion triggers a recheck (workflow_run). Their runs are
# untrusted hints only; matching_prs() resolves the PR by immutable identity.
TRIGGER_WORKFLOWS = {"Source CI", "CLA trigger"}

def handles_run(run):
    """Only completed runs of the known trigger workflows start a recheck."""
    return run.get("name") in TRIGGER_WORKFLOWS and run.get("status") == "completed"

def matching_prs(run, pulls):
    """Treat the run as an untrusted hint; match immutable PR head identity."""
    sha=run.get("head_sha","")
    repo=(run.get("head_repository") or {}).get("id")
    refs={p.get("number") for p in run.get("pull_requests",[]) if isinstance(p,dict)}
    if not SHA.fullmatch(sha) or not isinstance(repo,int):
        return []
    return [p["number"] for p in pulls if p.get("state")=="open"
            and p["base"]["ref"] in PROTECTED_BRANCHES
            and p["head"]["sha"]==sha
            and (p["head"].get("repo") or {}).get("id")==repo
            and (not refs or p["number"] in refs)]

def protected_open_prs(pulls):
    return [p["number"] for p in pulls if p.get("state")=="open"
            and p["base"]["ref"] in PROTECTED_BRANCHES]

def reconcile(numbers, verify):
    # A refused or broken PR must not prevent verification of the others.
    failed = False
    for number in numbers:
        try:
            if verify(number) is False:
                failed = True
        except Exception as exc:
            print("CLA check error:", type(exc).__name__)
            failed = True
    return not failed

def main():
    repo=os.environ["GITHUB_REPOSITORY"]
    if repo != "splitti/MuPiBox-NG":
        raise RuntimeError("Unexpected repository")
    event=json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text())
    number=(event.get("pull_request") or event.get("issue") or {}).get("number")
    if not number and os.environ.get("GITHUB_EVENT_NAME") == "workflow_dispatch":
        number=int(event["inputs"]["pr"])
    base="https://api.github.com/repos/"+repo
    def api(path, payload=None):
        req=urllib.request.Request(base+path,data=None if payload is None else json.dumps(payload).encode(),
            headers={"Authorization":"Bearer "+os.environ["GH_TOKEN"],"Accept":"application/vnd.github+json",
                     "X-GitHub-Api-Version":"2022-11-28","Content-Type":"application/json","User-Agent":"MuPiBox-CLA-gate"})
        with urllib.request.urlopen(req,timeout=20) as r:
            return json.load(r)
    def pages(path):
        result=[]
        for i in range(1,11):
            a=api(path+f"?per_page=100&page={i}")
            if not isinstance(a,list):raise RuntimeError("Invalid API response")
            result.extend(a)
            if len(a)<100:return result
        raise RuntimeError("API pagination limit; manual review required")
    if os.environ.get("GITHUB_EVENT_NAME")=="workflow_run":
        run=event.get("workflow_run") or {}
        if not handles_run(run):
            return
        numbers=matching_prs(run,pages("/pulls"))
    elif os.environ.get("GITHUB_EVENT_NAME")=="schedule":
        if os.environ.get("GITHUB_REF")!="refs/heads/main":
            raise RuntimeError("Scheduled CLA verification requires main")
        numbers=protected_open_prs(pages("/pulls"))
    else:
        if not isinstance(number,int) or number<=0:
            raise RuntimeError("Missing pull request number")
        numbers=[number]
    periodic = os.environ.get("GITHUB_EVENT_NAME")=="schedule"
    if not reconcile(numbers, lambda n: verify_pr(api,pages,repo,n,periodic)):
        sys.exit(1)

def verify_pr(api,pages,repo,number,periodic=False):
    pr=api(f"/pulls/{number}")
    if pr["state"]!="open" or pr["base"]["ref"] not in PROTECTED_BRANCHES:
        return
    sha=pr["head"]["sha"]
    if not SHA.fullmatch(sha):raise RuntimeError("Invalid SHA")
    target=f"https://github.com/{repo}/blob/main/CLA.md"
    def status(state,description):
        description=description[:140]
        if periodic:
            # GitHub limits the number of statuses per context/revision.
            # Do not write a duplicate final result every half hour.
            current=api("/commits/"+sha+"/status")
            if any(s.get("context")==CONTEXT and s.get("state")==state
                   and s.get("description")==description and s.get("target_url")==target
                   for s in current.get("statuses",[])):
                return
        api("/statuses/"+sha,{"state":state,"context":CONTEXT,"description":description,
                             "target_url":target})
    if not periodic:
        status("pending","Checking contributor rights")
    try:
        owner=api("")["owner"]["id"]
        commits=pages(f"/pulls/{number}/commits")
        comments=pages(f"/issues/{number}/comments")
        policy=json.loads(Path(".github/cla-policy.json").read_text())
        ok,reason=evaluate(pr,commits,comments,owner,policy,Path("CLA.md").read_bytes())
        current=api(f"/pulls/{number}")
        if current["head"]["sha"]!=sha or current["base"]["ref"]!=pr["base"]["ref"] or current["base"]["sha"]!=pr["base"]["sha"]:
            status("failure","Revision changed; recheck required")
            raise RuntimeError("Pull request revision changed")
        status("success" if ok else "failure",reason)
        print(reason)
        return ok
    except Exception:
        status("failure","CLA verification failed; manual review required")
        raise

if __name__=="__main__":
    try:main()
    except Exception as exc:
        # Never print token, private API response, comment or author contents.
        print("CLA check error:",type(exc).__name__)
        sys.exit(1)
