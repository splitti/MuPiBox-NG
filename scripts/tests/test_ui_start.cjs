const assert = require('node:assert/strict');
const {execFileSync} = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');

function run(preference, screens) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ui-start-'));
  for (const [name, status, modes] of screens) {
    const d = path.join(dir, 'drm', 'card1-' + name);
    fs.mkdirSync(d, {recursive: true});
    fs.writeFileSync(path.join(d, 'status'), status + '\n');
    fs.writeFileSync(path.join(d, 'modes'), modes.join('\n') + '\n');
  }
  if (preference !== null) fs.writeFileSync(path.join(dir, 'pref'), preference);
  const env = {PATH: process.env.PATH, MUPIBOX_DISPLAY_PREF: path.join(dir, 'pref'), MUPIBOX_KMS_CONFIG: path.join(dir, 'kms.json'), MUPIBOX_DRM: path.join(dir, 'drm')};
  const out = execFileSync('/bin/sh', [path.join(__dirname, '../ui-start.sh'), 'sh', '-c', 'echo "${QT_QPA_EGLFS_KMS_CONFIG:-none}"'], {env}).toString().trim();
  const config = out === 'none' ? null : JSON.parse(fs.readFileSync(out, 'utf8')).outputs;
  fs.rmSync(dir, {recursive: true, force: true});
  return config;
}

const panel = ['DSI-1', 'connected', ['800x480']];
const monitor = ['HDMI-A-1', 'connected', ['1920x1080', '800x480']];

test('without a usable choice the UI starts as before', () => {
  assert.equal(run(null, [panel, monitor]), null);
  assert.equal(run('auto\n', [panel, monitor]), null);
  assert.equal(run('single HDMI-A-2\n', [panel, monitor]), null, 'chosen screen is not there');
  assert.equal(run('single HDMI-A-1\n', [panel, ['HDMI-A-1', 'disconnected', []]]), null);
  assert.equal(run('single DSI-1\n', [panel]), null, 'only one screen');
  assert.equal(run('single $(id)\n', [panel, monitor]), null);
});

test('one chosen output switches the others off', () => {
  assert.deepEqual(run('single DSI-1\n', [panel, monitor]), [{name: 'DSI1', primary: true, virtualIndex: 0}, {name: 'HDMI1', mode: 'off'}]);
});

test('mirroring needs a shared resolution', () => {
  assert.deepEqual(run('mirror DSI-1', [panel, monitor])[1], {name: 'HDMI1', mode: '800x480', clones: 'DSI1', virtualIndex: 1});
  assert.equal(run('mirror DSI-1\n', [panel, ['HDMI-A-1', 'connected', ['1920x1080']]])[1].mode, 'off');
});

test('the service line starts the UI with and without the script', () => {
  const unit = fs.readFileSync(path.join(__dirname, '../../deploy/mupibox-ui.service'), 'utf8');
  const command = unit.match(/^ExecStart=\/bin\/sh -c '(.*)' sh \/usr/m)[1].replace(/\$\$/g, '$');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ui-unit-'));
  const script = path.join(dir, 'ui-start.sh');
  const start = () => execFileSync('/bin/sh', ['-c', command.replace('/opt/mupibox-release/current/scripts/ui-start.sh', script), 'sh', 'echo', 'ui']).toString().trim();
  assert.equal(start(), 'ui');
  fs.writeFileSync(script, 'echo via-script; exec "$@"\n');
  assert.equal(start(), 'via-script\nui');
  fs.rmSync(dir, {recursive: true, force: true});
});

// The unit only uses the wrapper when it is part of the installed release.
const inputs = require('../../release/runtime-inputs.json');
assert.equal(inputs.files['scripts/ui-start.sh']?.mode, 0o755, 'ui-start.sh is not packaged');

test('the update picture uses the same screens', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ui-update-'));
  const script = fs.readFileSync(path.join(__dirname, '../run-update-display.sh'), 'utf8');
  const part = name => script.match(new RegExp(`^${name}\\(\\) \\{\\n[\\s\\S]*?^\\}`, 'm'))[0];
  const start = path.join(dir, 'ui-start.sh');
  const run = () => execFileSync('bash', ['-c', `set -euo pipefail\nUI_START=${start}\nQMLSCENE=echo\nQML=update.qml\n${part('run_qml')}\n${part('run_eglfs')}\nrun_eglfs`]).toString().trim();
  assert.equal(run(), 'update.qml', 'an older release has no script');
  fs.writeFileSync(start, 'echo "$MUPIBOX_KMS_CONFIG"; exec "$@"\n');
  assert.equal(run(), '/var/lib/mupibox-ng/updates/display-kms.json\nupdate.qml');
  fs.rmSync(dir, {recursive: true, force: true});
});
