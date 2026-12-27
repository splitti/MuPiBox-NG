import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[1] / "run-soloist.sh"
FAKE = """#!/bin/sh
if [ "$1" = setup-api-key ]; then
  [ "$STORES" = 1 ] || { echo "unknown command" >&2; exit 1; }
  cat > "$LOG.key"; exit 0
fi
printf '%s\\n' "$@" > "$LOG"
"""


class RunSoloistTest(unittest.TestCase):
    def start(self, stores):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            (root / "state").mkdir()
            (root / "state/soloist-api-key").write_text("synthetic-key-1\n")
            (root / "state/startup-volume").write_text("20\n")
            player = root / "soloist"
            player.write_text(FAKE)
            player.chmod(0o755)
            text = SCRIPT.read_text().replace("/usr/local/lib/mupibox-ng/soloist", str(player))
            text = text.replace("state=/var/lib/mupibox-ng/spotify", f"state={root}/state")
            run = subprocess.run(["sh", "-c", text], env={**os.environ, "LOG": str(root / "log"), "STORES": stores},
                                 capture_output=True, text=True, timeout=30)
            self.assertEqual(run.returncode, 0, run.stderr)
            self.assertNotIn("synthetic-key-1", run.stdout + run.stderr)
            key = root / "log.key"
            return (root / "log").read_text().splitlines(), key.read_text() if key.exists() else None

    def test_key_is_not_an_argument(self):
        arguments, stored = self.start("1")
        self.assertEqual(stored, "synthetic-key-1\n")
        self.assertNotIn("--api-key", arguments)
        self.assertNotIn("synthetic-key-1", arguments)
        self.assertIn("--ws", arguments)

    def test_older_player_still_gets_its_key(self):
        arguments, stored = self.start("0")
        self.assertIsNone(stored)
        self.assertEqual(arguments[arguments.index("--api-key") + 1], "synthetic-key-1")


if __name__ == "__main__":
    unittest.main()
