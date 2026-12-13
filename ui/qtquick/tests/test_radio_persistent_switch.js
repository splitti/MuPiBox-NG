'use strict';
// Regression: a second radio selection in persistent mode must not keep the
// full-screen Player behind the cover artwork animation while mini updates.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const qml = fs.readFileSync(__dirname+'/../App.qml','utf8');
assert.match(qml, /function prepareCoverLaunch\(coverItem, coverSource\)\s*\{[^}]*root\.miniPlayerVisible\s*&&\s*root\.isRadioActive\(\)/);
assert.match(qml, /root\.cancelCoverLaunch\(\)\s*\n\s*return/);
assert.match(qml, /requestJson\("POST", "\/api\/resume", target,[\s\S]*?\}, target\.provider === "spotify"[\s\S]*?\? 60000 : 48000\)/);
console.log('Persistent radio artwork handoff and album (48s) / sorted-playlist (60s) resume timeouts: OK');
