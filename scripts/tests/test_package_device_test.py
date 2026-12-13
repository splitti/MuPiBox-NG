import importlib.util
import pathlib
import tempfile
import unittest

script=pathlib.Path(__file__).resolve().parents[1]/"package-device-test.py"
spec=importlib.util.spec_from_file_location("device_package",script)
m=importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)

class PackageTest(unittest.TestCase):
    def test_allowed_runtime_paths(self):
        for p in ("bin/mupibox","ui/qtquick/App.qml","scripts/run-sendspin.sh","LICENSES/go-x-sync.txt","ui/qtquick/assets/source-badges/tidal.png"):
            self.assertTrue(m.runtime_path(p),p)
    def test_forbidden_paths(self):
        for p in ("../escape","/absolute","ui/../escape","ui/.git/config","scripts/tests/example.py",
                  "providers/tidal/main.py","providers/youtube/music.py","docs/readme.md","README.md"):
            self.assertFalse(m.runtime_path(p),p)
    def test_sendspin_requires_build(self):
        with tempfile.TemporaryDirectory() as d:
            p=pathlib.Path(d)
            with self.assertRaises(ValueError):
                m.built_sendspin_inputs(p,set())
            (p/"sendspin-build.json").write_text('{"schema":1,"upstream_commit":"unapproved","inputs":{}}')
            with self.assertRaises(ValueError):
                m.built_sendspin_inputs(p,set())
    def test_core_identity(self):
        with tempfile.TemporaryDirectory() as d:
            p=pathlib.Path(d)
            (p/"VERSION").write_text("1.1.1-test.31-source.1")
            (p/"SOURCE_COMMIT").write_text("a"*40)
            with self.assertRaises(ValueError):
                m.core_inputs(p,"b"*40,"1.1.1-test.31-source.1")
    def test_core_checksum_and_arch(self):
        with tempfile.TemporaryDirectory() as d:
            p=pathlib.Path(d)
            (p/"VERSION").write_text("1.1.1-test.31-source.1")
            (p/"SOURCE_COMMIT").write_text("a"*40)
            data=b"\x7fELF\x02\x01"+b"\x00"*12+b"\xb7\x00"
            for name in m.CORE:(p/name).write_bytes(data)
            (p/"SHA256SUMS").write_text("".join(f"{m.digest(data)}  {n}\n" for n in sorted(m.CORE)))
            self.assertEqual(set(m.core_inputs(p,"a"*40,"1.1.1-test.31-source.1")),m.CORE)
            (p/"mupibox").write_bytes(data+b"changed")
            with self.assertRaises(ValueError):
                m.core_inputs(p,"a"*40,"1.1.1-test.31-source.1")

if __name__=="__main__":unittest.main()
