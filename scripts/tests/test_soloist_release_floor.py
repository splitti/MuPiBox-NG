"""Exercise the real updater with an isolated fake Spotify archive and systemd."""
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
OLD = 1794808874
FLOOR = 1796947288
NEWER = FLOOR + 86400


class SoloistReleaseFloor(unittest.TestCase):
    def run_update(self, installed, *, active=False, playback='paused', mode='auto', available=FLOOR, consent=True):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            bin_dir = root / 'bin'
            bin_dir.mkdir()
            state = root / 'state'
            state.mkdir()
            target = root / 'soloist'
            archive = root / 'spotify.tar.gz'
            calls = root / 'calls'
            calls.touch()
            def executable(path, body):
                path.write_text('#!/bin/sh\n' + body + '\n')
                path.chmod(0o755)
            def player(path, build):
                executable(path, f'''if [ "$1" = --version ]; then echo 'soloist test build {build} (linux/aarch64)'; else echo '{{"status":"{playback}"}}'; fi''')
            player(target, installed)
            download = root / 'download'
            player(download, available)
            with tarfile.open(archive, 'w:gz') as tar:
                tar.add(download, arcname='soloist')
            executable(bin_dir / 'curl', 'echo download >> "$CALLS"; for arg do last="$arg"; done; cp "$ARCHIVE" "$last"')
            executable(bin_dir / 'systemctl', 'echo "$*" >> "$CALLS"; if [ "$1" = is-active ]; then [ "$ACTIVE" = 1 ]; else exit 0; fi')
            # The script asks the backend for persisted Spotify consent (#40).
            backend = root / 'mupibox'
            executable(backend, 'echo "consent $*" >> "$CALLS"; [ "$CONSENT" = 1 ]')
            # Keep all state private and avoid requiring the appliance user in CI.
            script = (ROOT / 'scripts/update-soloist.sh').read_text().replace('/opt/mupibox-release/current/bin/mupibox', str(backend)).replace('/usr/local/lib/mupibox-ng/soloist', str(target)).replace('/var/lib/mupibox-ng/spotify', str(state)).replace('/run/mupibox-soloist-update.lock', str(root / 'lock')).replace('install -d -m 0750 -o mupibox -g mupibox', 'install -d -m 0750').replace('now="$(date -u +%s)"', f'now="{FLOOR + 86400}"')
            path = root / 'update.sh'
            path.write_text(script)
            env = dict(os.environ, PATH=str(bin_dir) + ':' + os.environ['PATH'], CALLS=str(calls), ARCHIVE=str(archive), ACTIVE='1' if active else '0', CONSENT='1' if consent else '0')
            subprocess.run(['bash', str(path), mode], env=env, check=True, capture_output=True, text=True, timeout=15)
            status_file = state / 'soloist-update-status.json'
            status = json.loads(status_file.read_text()) if status_file.exists() else None
            return status, calls.read_text(), subprocess.check_output([target, '--version'], text=True)

    def test_old_build_updates_before_expiry_window(self):
        status, calls, version = self.run_update(OLD)
        self.assertEqual(status['state'], 'updated')
        self.assertIn('download', calls)
        self.assertIn(str(FLOOR), version)

    def test_current_and_newer_build_wait(self):
        for build in (FLOOR, NEWER):
            with self.subTest(build=build):
                status, calls, version = self.run_update(build)
                self.assertEqual(status['state'], 'waiting')
                self.assertNotIn('download', calls)
                self.assertIn(str(build), version)

    def test_old_build_defers_active_playback(self):
        status, calls, version = self.run_update(OLD, active=True, playback='playing')
        self.assertEqual(status['state'], 'deferred_playing')
        self.assertNotIn('download', calls)
        self.assertNotIn('stop ', calls)
        self.assertIn(str(OLD), version)

    def test_without_consent_nothing_is_checked_or_installed(self):
        for mode in ('auto', 'force'):
            with self.subTest(mode=mode):
                status, calls, version = self.run_update(OLD, mode=mode, consent=False)
                self.assertIsNone(status)
                self.assertIn('-check-spotify', calls)
                self.assertNotIn('download', calls)
                self.assertNotIn('stop ', calls)
                self.assertIn(str(OLD), version)

    def test_force_never_downgrades(self):
        status, calls, version = self.run_update(NEWER, mode='force')
        self.assertEqual(status['state'], 'up_to_date')
        self.assertIn(str(NEWER), version)


if __name__ == '__main__':
    unittest.main()
