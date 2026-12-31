"""run-dietpi-update.py with a stand-in for DietPi's updater."""
import importlib.util
import io
import os
from pathlib import Path
import tempfile
import unittest
from unittest import mock

SOURCE = Path(__file__).resolve().parents[1] / "run-dietpi-update.py"


def load():
    spec = importlib.util.spec_from_file_location("run_dietpi_update", SOURCE)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class DietPiUpdateTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = Path(folder.name)
        self.worker = load()
        self.states = []
        self.worker.atomic_status = lambda mode, state, step, *rest, **more: self.states.append((state, step))

    def script(self, name, body):
        path = self.folder / name
        path.write_text("#!/bin/sh\n" + body)
        path.chmod(0o755)
        return path

    def test_apt_waits_for_a_running_installation(self):
        self.worker.UPDATER = self.script("updater", 'echo " Phase: Upgrading"; echo "arg=$1"; cat "$APT_CONFIG"\nexit 0\n')
        out = io.StringIO()
        self.assertEqual(self.worker.run_official_updater(out, "install", "10.9.9"), 0)
        self.assertIn("arg=1", out.getvalue())
        self.assertIn('DPkg::Lock::Timeout "600";', out.getvalue())
        self.assertEqual(self.states, [("running", "Upgrading")])

    def run_main(self, mode, code):
        w = self.worker
        w.UPDATER = self.script("updater", f"exit {code}\n")
        w.SERVICES = self.script("services", f'echo "$1" >> {self.folder}/services.log\n')
        w.STATE, w.LOCK, w.PENDING = self.folder / "state", self.folder / "lock", self.folder / "none"
        w.VERSION, w.AVAILABLE = self.folder / "version", self.folder / "available"
        w.VERSION.write_text("G_DIETPI_VERSION_CORE=10\nG_DIETPI_VERSION_SUB=8\nG_DIETPI_VERSION_RC=2\n")
        w.AVAILABLE.write_text("10.10.2\n")
        group = mock.Mock(gr_gid=os.getgid())
        with mock.patch.object(w.sys, "argv", ["worker", mode]), mock.patch.object(w.os, "geteuid", return_value=0), \
                mock.patch.object(w.os, "chown"), mock.patch.object(w.grp, "getgrnam", return_value=group), \
                mock.patch.object(w, "begin_maintenance_display", return_value=False):
            result = w.main()
        log = self.folder / "services.log"
        return result, log.read_text().split() if log.exists() else []

    def test_a_failed_update_starts_the_stopped_services_again(self):
        self.assertEqual(self.run_main("install", 3), (3, ["start"]))
        self.assertEqual(self.states[-1][0], "failed")

    def test_dietpi_starts_them_itself_after_success(self):
        self.assertEqual(self.run_main("install", 0), (0, []))
        self.assertEqual(self.states[-1][0], "completed")

    def test_a_failed_check_has_stopped_nothing(self):
        self.assertEqual(self.run_main("check", 3), (3, []))


if __name__ == "__main__":
    unittest.main()
