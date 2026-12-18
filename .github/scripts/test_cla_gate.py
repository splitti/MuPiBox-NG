import hashlib
import unittest
from pathlib import Path
from cla_gate import evaluate, handles_run, matching_prs, protected_open_prs, reconcile
WORKFLOWS = Path(__file__).resolve().parent.parent / "workflows"
class Tests(unittest.TestCase):
    def setUp(self):
        self.owner=1
        self.a={"id":2,"type":"User"}
        self.b={"id":3,"type":"User"}
        self.sha="a"*40
        self.doc=b"approved fixture agreement"
        self.policy={"active":True,"version":"1.0","agreement_sha256":hashlib.sha256(self.doc).hexdigest()}
    def check(self,users,signers=(),policy=None,coauthor=False):
        pr={"head":{"sha":self.sha},"commits":len(users),"user":users[0]}
        commits=[{"author":u,"commit":{"message":"test"+("\nCo-authored-by: fixture" if coauthor else "")}} for u in users]
        phrase=f'I accept MuPiBox NG CLA 1.0 ({self.policy["agreement_sha256"]}) for revision {self.sha}.'
        comments=[{"user":u,"body":phrase,"created_at":"t","updated_at":"t"} for u in signers]
        return evaluate(pr,commits,comments,self.owner,policy or self.policy,self.doc)[0]
    def test_owner(self):self.assertTrue(self.check([{"id":1,"type":"User"}]))
    def test_draft_blocks(self):self.assertFalse(self.check([self.a],[self.a],{"active":False}))
    def test_acceptance(self):self.assertTrue(self.check([self.a],[self.a]))
    def test_all_authors(self):self.assertFalse(self.check([self.a,self.b],[self.a]));self.assertTrue(self.check([self.a,self.b],[self.a,self.b]))
    def test_coauthor(self):self.assertFalse(self.check([self.a],[self.a],coauthor=True))
    AI="Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
    BODY="## Problem and scope\n\nx\n\n## AI assistance and code provenance\n\n- AI tools and affected areas: Claude Code (Claude Opus 5.5), server code.\n- Human review: pending.\n\n## Contributor agreement\n"
    def owner_ai(self,trailers=(AI,),body=BODY,authors=None,opener=None,head_repo=10,signers=()):
        owner={"id":1,"type":"User"}
        authors=authors or [owner]
        pr={"head":{"sha":self.sha,"repo":{"id":head_repo} if head_repo else None},"base":{"repo":{"id":10}},
            "commits":len(authors),"user":opener or owner,"body":body}
        commits=[{"author":u,"commit":{"message":"Change\n\n"+"\n".join(trailers)}} for u in authors]
        phrase=f'I accept MuPiBox NG CLA 1.0 ({self.policy["agreement_sha256"]}) for revision {self.sha}.'
        comments=[{"user":u,"body":phrase,"created_at":"t","updated_at":"t"} for u in signers]
        return evaluate(pr,commits,comments,self.owner,self.policy,self.doc)
    def test_owner_with_disclosed_ai_assistance(self):
        ok,reason=self.owner_ai()
        self.assertTrue(ok);self.assertIn("disclosed AI assistance (Claude)",reason)
        self.assertTrue(self.owner_ai(trailers=("co-authored-by: Claude <noreply@anthropic.com>",))[0])
    def test_owner_ai_trailer_needs_disclosure(self):
        self.assertFalse(self.owner_ai(body=None)[0])
        self.assertFalse(self.owner_ai(body="Made with Claude.")[0])
        # The empty template section names no tool.
        self.assertFalse(self.owner_ai(body="## AI assistance and code provenance\n\n- AI tools and affected areas (or none):\n")[0])
        # The tool must be named in the AI section, not elsewhere.
        self.assertFalse(self.owner_ai(body="## Problem and scope\nClaude\n## AI assistance and code provenance\nnone\n")[0])
    def test_owner_human_coauthor_still_needs_rights_review(self):
        human="Co-authored-by: Jane Doe <jane@example.org>"
        self.assertFalse(self.owner_ai(trailers=(human,))[0])
        self.assertFalse(self.owner_ai(trailers=(self.AI,human))[0])
        self.assertFalse(self.owner_ai(trailers=("Co-authored-by:",))[0])
    def test_look_alike_ai_trailers_are_not_tools(self):
        for t in ("Claude <noreply@anthropic.com.example>","Claude <jane@anthropic.com>","Claude <noreply@anthropic.com> Jane",
                  "Jane Claude <noreply@anthropic.com>","Clаude <noreply@anthropic.com>"):
            self.assertFalse(self.owner_ai(trailers=("Co-Authored-By: "+t,))[0],t)
    def test_ai_trailer_grants_nothing_outside_owner_pull_requests(self):
        owner={"id":1,"type":"User"}
        # External author, even with recorded acceptance and disclosure.
        self.assertFalse(self.owner_ai(authors=[self.a],opener=self.a,signers=[self.a])[0])
        # Owner PR with a commit by another account.
        self.assertFalse(self.owner_ai(authors=[owner,self.a],signers=[self.a])[0])
        # Opened by someone else with commits attributed to the owner's account.
        self.assertFalse(self.owner_ai(opener=self.a,signers=[self.a])[0])
        # Owner PR from another repository, or from a deleted fork.
        self.assertFalse(self.owner_ai(head_repo=11)[0])
        self.assertFalse(self.owner_ai(head_repo=None)[0])
        # Dependency bot.
        bot={"id":49699333,"type":"Bot","login":"dependabot[bot]"}
        self.assertFalse(self.owner_ai(authors=[bot],opener=bot)[0])
    def test_codex_identities_are_not_accepted(self):
        # No Codex or ChatGPT trailer has been used in this repository, so
        # AI_ASSISTANTS lists none. Commits by the tool's own account are not
        # owner commits either: they keep needing the rights review.
        body=self.BODY.replace("Claude Code (Claude Opus 5.5)","Codex, ChatGPT")
        for t in ("Codex <noreply@openai.com>","ChatGPT <noreply@openai.com>","MuPiBox AI-assisted development <noreply@openai.com>"):
            self.assertFalse(self.owner_ai(trailers=("Co-authored-by: "+t,),body=body)[0],t)
        codex={"id":4,"login":"codex","type":"User"}
        self.assertFalse(self.owner_ai(trailers=(),body=body,authors=[codex])[0])
    def test_invalid_hash(self):self.assertFalse(self.check([self.a],[self.a],{**self.policy,"agreement_sha256":"0"*64}))
    def test_bot(self):self.assertTrue(self.check([{"id":49699333,"type":"Bot","login":"dependabot[bot]"}]));self.assertFalse(self.check([{"id":4,"type":"Bot","login":"other"}]))
    def test_workflow_run_identity(self):
        run={"head_sha":self.sha,"head_repository":{"id":10},"pull_requests":[{"number":7}]}
        pr={"number":7,"state":"open","base":{"ref":"develop"},"head":{"sha":self.sha,"repo":{"id":10}}}
        self.assertEqual(matching_prs(run,[pr]),[7])
        self.assertEqual(matching_prs({**run,"head_sha":"b"*40},[pr]),[])
        self.assertEqual(matching_prs({**run,"head_repository":{"id":11}},[pr]),[])
        self.assertEqual(matching_prs(run,[{**pr,"state":"closed"}]),[])
        self.assertEqual(matching_prs(run,[{**pr,"base":{"ref":"feature/demo"}}]),[])
        self.assertEqual(matching_prs({**run,"pull_requests":[]},[pr]),[7])
    def test_trigger_workflows(self):
        self.assertTrue(handles_run({"name":"Source CI","status":"completed"}))
        self.assertTrue(handles_run({"name":"CLA trigger","status":"completed"}))
        self.assertFalse(handles_run({"name":"CLA trigger","status":"in_progress"}))
        self.assertFalse(handles_run({"name":"Other","status":"completed"}))
        self.assertFalse(handles_run({}))
    def test_gate_workflow_is_not_started_by_pull_request_events(self):
        gate=(WORKFLOWS/"cla.yml").read_text()
        on=gate.split("\npermissions:",1)[0]
        # GitHub refuses pull_request_target here; pull_request would run with
        # the PR's own workflow file. Both must reach the gate via workflow_run.
        self.assertNotRegex(on,r"(?m)^\s+pull_request(_target)?:")
        self.assertIn('workflows: ["Source CI", "CLA trigger"]',on)
        self.assertIn("ref: refs/heads/main",gate)
        self.assertIn("persist-credentials: false",gate)
    def test_trigger_workflow_is_unprivileged(self):
        trigger=(WORKFLOWS/"cla-trigger.yml").read_text()
        self.assertRegex(trigger,r"(?m)^name: CLA trigger$")
        self.assertRegex(trigger,r"(?m)^permissions: \{\}$")
        self.assertRegex(trigger,r"(?m)^\s+types: \[opened, reopened, synchronize, edited, ready_for_review\]$")
        for forbidden in ("pull_request_target","uses:","secrets.","github.token","actions/upload-artifact","actions/cache"):
            self.assertNotIn(forbidden,trigger)
    def test_schedule_only_open_protected(self):
        def pr(n,state,base):return {"number":n,"state":state,"base":{"ref":base}}
        self.assertEqual(protected_open_prs([pr(1,"open","develop"),pr(2,"closed","main"),
                         pr(3,"open","feature"),pr(4,"open","main")]),[1,4])
    def test_reconciliation_continues_after_refusal_and_error(self):
        seen=[]
        def verify(number):
            seen.append(number)
            if number==1:return False
            if number==2:raise RuntimeError("synthetic")
            return True
        self.assertFalse(reconcile([1,2,3],verify))
        self.assertEqual(seen,[1,2,3])
        self.assertTrue(reconcile([3],verify))
if __name__=="__main__":unittest.main()
