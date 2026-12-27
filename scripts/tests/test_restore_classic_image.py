#!/usr/bin/env python3
"""Read-only unit tests for the image writer's device eligibility gate."""
import importlib.util
import pathlib
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("recovery", pathlib.Path(__file__).parents[1] / "restore-classic-image.py")
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

class Eligibility(unittest.TestCase):
    def disk(self):
        return {"type":"disk","rm":True,"ro":False,"tran":"usb","maj:min":"900:0","mountpoints":[None],
                "children":[{"type":"part","maj:min":"900:1","mountpoints":[None]}]}
    def test_allowed(self):
        with patch.object(mod.os.path,"isdir",return_value=False):
            self.assertTrue(mod.eligible(self.disk(),"1:2"))
    def test_reject(self):
        with patch.object(mod.os.path,"isdir",return_value=False):
            for key, value in [("ro",True),("type","part"),("mountpoints",["/"])]:
                d=self.disk(); d[key]=value
                self.assertFalse(mod.eligible(d,"1:2"))
            d=self.disk();d.update(rm=False,tran="sata")
            self.assertFalse(mod.eligible(d,"1:2"))
            d=self.disk();d["children"][0]["mountpoints"]=["/mnt/card"]
            self.assertFalse(mod.eligible(d,"1:2"))
            self.assertFalse(mod.eligible(self.disk(),"900:1"))
        with patch.object(mod.os.path,"isdir",return_value=True),patch.object(mod.os,"listdir",return_value=["dm-0"]):
            self.assertFalse(mod.eligible(self.disk(),"1:2"))
    def test_digest(self):
        with tempfile.TemporaryFile() as f:
            f.write(b"abc");f.flush()
            self.assertEqual(mod.digest(f),"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
if __name__=="__main__":
    unittest.main()
