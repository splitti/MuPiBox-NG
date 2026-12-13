"""Test the actual standalone installer's archive parser without running root installation."""
import io
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[1] / "install-from-release.sh"
CODE = re.search(r"<<'PY_SAFE_RELEASE'\n(.*?)\nPY_SAFE_RELEASE", SCRIPT.read_text(), re.S).group(1)

class FreshInstallArchiveTest(unittest.TestCase):
    def extract(self, extra=(), valid=True):
        with tempfile.TemporaryDirectory() as td:
            p = Path(td)
            dest = p / "extract"
            dest.mkdir()
            root = "mupibox-ng-test"
            with tarfile.open(p / "release.tar.gz", "w:gz") as archive:
                def add(name, kind, data=b"", linkname=""):
                    info = tarfile.TarInfo(name)
                    info.type = kind
                    info.mode = 0o755
                    info.linkname = linkname
                    if kind == tarfile.REGTYPE:
                        info.size = len(data)
                        archive.addfile(info, io.BytesIO(data))
                    else:
                        archive.addfile(info)
                add(root + "/VERSION", tarfile.REGTYPE, b"1.0.0\n")
                add(root + "/bin/mupibox", tarfile.REGTYPE, b"fixture")
                for name, kind, data, link in extra:
                    add(name, kind, data, link)
            proc = subprocess.run([sys.executable, "-c", CODE, str(p / "release.tar.gz"), str(dest)], capture_output=True)
            self.assertEqual(proc.returncode == 0, valid, proc.stderr.decode())
            self.assertFalse((p / "escaped").exists())
            if valid:
                self.assertEqual((dest / root / "VERSION").read_text(), "1.0.0\n")
                self.assertEqual((dest / root / "bin/mupibox").stat().st_mode & 0o777, 0o755)
    def test_valid(self):
        self.extract()
    def test_traversal(self):
        self.extract([("mupibox-ng-test/../../escaped", tarfile.REGTYPE, b"bad", "")], False)
    def test_absolute(self):
        self.extract([("/escaped", tarfile.REGTYPE, b"bad", "")], False)
    def test_symlink(self):
        self.extract([("mupibox-ng-test/link", tarfile.SYMTYPE, b"", "../../escaped")], False)
    def test_hardlink(self):
        self.extract([("mupibox-ng-test/link", tarfile.LNKTYPE, b"", "mupibox-ng-test/VERSION")], False)
    def test_duplicate(self):
        self.extract([("mupibox-ng-test/VERSION", tarfile.REGTYPE, b"bad", "")], False)
    def test_mixed_root(self):
        self.extract([("other/file", tarfile.REGTYPE, b"bad", "")], False)
    def test_fifo(self):
        self.extract([("mupibox-ng-test/fifo", tarfile.FIFOTYPE, b"", "")], False)

if __name__ == "__main__":
    unittest.main()
