'use strict';
// Every night field the display form reads must also survive the save of that
// page alone, which copies field by field.
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const source = fs.readFileSync(path.join(__dirname, '../static/admin/admin.js'), 'utf8');
const form = source.split('\n').find(line => line.startsWith(' display:{...readEffects()'));
const from = source.indexOf("case 'display-power':\n   next.display=");
const scope = source.slice(from, source.indexOf('break;', from));
const fields = [...new Set(form.match(/\bnight_[a-z_]+(?=:)/g))];
assert.deepStrictEqual(fields.sort(), ['night_brightness', 'night_enabled', 'night_fade_minutes', 'night_place', 'night_windows']);
for (const field of fields) assert.ok(scope.includes(`${field}:form.display.${field}`), `${field} is lost when only this page is saved`);
console.log('admin night place: ok');
