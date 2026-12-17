import importlib.util
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location('mirror', Path(__file__).resolve().parents[1] / 'preview-hdmi-mirror.py')
mirror = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mirror)


class MirrorTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.connector('card1-HDMI-A-1')
        self.connector('card1-HDMI-A-2')

    def connector(self, name, modes='1920x1080\n', status='connected'):
        path = self.root / name
        path.mkdir(exist_ok=True)
        (path / 'status').write_text(status)
        (path / 'modes').write_text(modes)
        return path

    def preview(self):
        return mirror.preview(self.root, 'HDMI-A-1', 'HDMI-A-2', '1920x1080')

    def test_config(self):
        result = self.preview()
        self.assertEqual(result['device'], '/dev/dri/card1')
        self.assertEqual(result['outputs'][1]['clones'], 'HDMI1')
        self.assertTrue(result['outputs'][0]['primary'])

    def test_disconnected(self):
        self.connector('card1-HDMI-A-2', status='disconnected')
        with self.assertRaises(ValueError):
            self.preview()

    def test_incompatible_modes(self):
        self.connector('card1-HDMI-A-2', modes='1280x720\n')
        with self.assertRaises(ValueError):
            self.preview()

    def test_other_connected_output(self):
        self.connector('card1-DSI-1')
        with self.assertRaises(ValueError):
            self.preview()

    def test_different_cards(self):
        (self.root / 'card1-HDMI-A-2').rename(self.root / 'card2-HDMI-A-2')
        with self.assertRaises(ValueError):
            self.preview()

    def test_ambiguous(self):
        self.connector('card2-HDMI-A-2')
        with self.assertRaises(ValueError):
            self.preview()

    def test_invalid_args(self):
        for a,b,mode in [('HDMI-A-1','HDMI-A-1','1920x1080'), ('HDMI-A-1','HDMI-A-2','auto')]:
            with self.assertRaises(ValueError):
                mirror.preview(self.root,a,b,mode)
