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
