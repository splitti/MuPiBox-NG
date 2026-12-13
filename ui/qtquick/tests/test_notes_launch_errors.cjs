const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const ctx = vm.createContext({});
vm.runInContext(fs.readFileSync(path.join(__dirname, '../game/guest/NotesLaunchErrors.js'), 'utf8'), ctx);
test('each server diagnostic has a safe German and English message', () => {
    const source = fs.readFileSync(path.join(__dirname, '../../../internal/server/plugin_notes_guest.go'), 'utf8');
    for (const match of source.matchAll(/notesLaunchProblem\(w, \d+, "([^"]+)"/g)) {
        const code = match[1];
        assert.equal(ctx.responseCode(403, JSON.stringify({code})), code);
        assert.notEqual(ctx.message(code, true), ctx.message('unknown', true));
        assert.notEqual(ctx.message(code, false), ctx.message('unknown', false));
    }
});
test('early exit, offline and malformed/untrusted responses fail safely', () => {
    assert.equal(ctx.responseCode(204, ''), 'early_exit');
    assert.equal(ctx.responseCode(0, ''), 'launcher_unavailable');
    for (const input of ['<html>private</html>', '{"code":"__proto__"}', '{"code":"constructor"}', '{"code":"secret","error":"private"}', 'null']) {
        assert.equal(ctx.responseCode(503, input), 'unknown');
    }
    assert.equal(ctx.message('constructor', true), ctx.message('unknown', true));
});
