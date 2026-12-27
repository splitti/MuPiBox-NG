#!/usr/bin/env python3
"""Offline fixture tests; never run the live migration or real systemctl."""
import hashlib
import pathlib
import re
import shlex
import subprocess
import tempfile
import unittest

SOURCE = (pathlib.Path(__file__).parents[1]/'migrate-classic-to-ng.sh').read_text()

def function(name, next_name):
    return SOURCE[SOURCE.index(name+'(){'):SOURCE.index(next_name+'(){')]

class Tools(unittest.TestCase):
    def test_download(self):
        for corrupt in (False, True):
            with self.subTest(corrupt=corrupt), tempfile.TemporaryDirectory() as d:
                root=pathlib.Path(d)
                (root/'image').write_bytes(b'image')
                (root/'payload').write_bytes(b'wrong' if corrupt else b'release')
                sha=hashlib.sha256(b'release').hexdigest()
                fn=f'release_url=https://example.invalid/ng.tar.gz\nrelease_sha256={sha}\n'+function('download_migration','migrate')
                harness='''set -euo pipefail
root=$1; state="$root/state"; self=mock
as_root(){ :; }; die(){ echo "$*" >&2; exit 1; }
stat(){ if [[ "$*" == *%u:%a* ]]; then echo 0:700; elif [[ "${@: -1}" == / ]]; then echo 1; else echo 2; fi; }
wget(){ while [[ "$1" != -O ]]; do shift; done; cp "$root/payload" "$2"; }
bash(){ shift; case "$1" in --check) :;; --migrate) printf '%s\\n' "$@" > "$root/invoked";; *) exit 99;; esac; }
'''+fn+'\ndownload_migration "$root" "$root/image" --no-media\n'
                p=subprocess.run(['bash','-c',harness,'test',d],capture_output=True,text=True)
                self.assertEqual(p.returncode==0,not corrupt,p.stderr)
                self.assertEqual((root/'invoked').exists(),not corrupt)
                self.assertEqual(list(root.glob('.mupibox-download-*')),[])
    def test_cron(self):
        with tempfile.TemporaryDirectory() as d:
            root=pathlib.Path(d)
            original='# /usr/local/bin/mupibox/example\n* * * * * /usr/local/bin/mupibox/save_rrd.sh\n0 0 * * * /usr/bin/other\n'
            for user in ('root','dietpi'): (root/user).write_text(original)
            harness='''set -euo pipefail
root=$1; state="$root"; mkdir "$root/backup"
crontab(){ [[ "$1" == -u ]]; if [[ "$3" == -l ]]; then cat "$root/$2"; else cp "$3" "$root/$2"; fi; }
'''+function('suspend_classic_cron','restore_classic_cron')+function('restore_classic_cron','download_migration')+'''
suspend_classic_cron "$root/backup"
cp "$root/root" "$root/filtered"
restore_classic_cron "$root/backup"
'''
            p=subprocess.run(['bash','-c',harness,'test',d],capture_output=True,text=True)
            self.assertEqual(p.returncode,0,p.stderr)
            self.assertEqual((root/'root').read_text(),original)
            self.assertEqual((root/'dietpi').read_text(),original)
            self.assertEqual((root/'filtered').read_text(),'# /usr/local/bin/mupibox/example\n0 0 * * * /usr/bin/other\n')
    def test_quarantine_preflight(self):
        fn=function('finalize','purge_classic')
        code=fn.split("<<'PY2'\n",1)[1].split('\nPY2',1)[0]
        with tempfile.TemporaryDirectory() as d:
            root=pathlib.Path(d); q=root/'quarantine'; q.mkdir(); app=root/'app'; app.mkdir(); link=root/'legacy'; link.symlink_to(app)
            def run(*paths): return subprocess.run(['python3','-c',code,str(q),*map(str,paths)],capture_output=True,text=True)
            self.assertEqual(run(app,link).returncode,0)
            dest=q/str(app).lstrip('/'); dest.mkdir(parents=True)
            self.assertNotEqual(run(app).returncode,0)
            self.assertNotEqual(run('/proc').returncode,0)
            parent=root/'unsafe'; parent.symlink_to(app); (app/'file').touch()
            self.assertNotEqual(run(parent/'file').returncode,0)

    def test_no_release_set(self):
        # Until a release is published nothing is downloaded.
        p=subprocess.run(['bash','-c','set -euo pipefail\nas_root(){ :; }; die(){ echo "$*" >&2; exit 1; }; wget(){ echo downloaded; }; release_url=""; release_sha256=""\n'+function('download_migration','migrate')+'\ndownload_migration'],capture_output=True,text=True)
        self.assertEqual((p.returncode,p.stdout),(1,''))
        self.assertIn('No published release',p.stderr)
    def test_enables_what_the_installer_enables(self):
        installer=(pathlib.Path(__file__).parents[1]/'install-from-release.sh').read_text()
        starting=installer[installer.index('== 11/13 Starting services'):]
        units=set(re.findall(r'mupibox-[a-z0-9-]+\.(?:service|socket|timer)',' '.join(l for l in starting.splitlines() if 'systemctl enable' in l)))
        enabled=next(l for l in SOURCE.splitlines() if 'systemctl enable mupibox-' in l).split()
        self.assertEqual(units-set(enabled),set())

if __name__=='__main__': unittest.main()
