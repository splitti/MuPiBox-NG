'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const css=fs.readFileSync(path.join(root,'terminal-wterm.css'),'utf8');
const main=fs.readFileSync(path.join(root,'index.html'),'utf8');
const terminal=fs.readFileSync(path.join(root,'terminal-wterm.js'),'utf8');
assert.match(css,/@media\s*\(forced-colors:\s*active\)\s*\{[\s\S]*?#wterm-terminal\.wterm\s*\{\s*forced-color-adjust:\s*none;\s*\}/,
  'Scope ANSI color preservation to the WTerm surface in Windows high-contrast mode');
assert(!main.includes('forced-color-adjust: none'), 'Do not disable forced colors across Admin');
assert(terminal.includes('applyMuPiTerminalTheme(terminalCore'), 'Keep 16 ANSI colors synced');
assert(terminal.includes('startCellWidthRepair(terminal)'), 'Keep proven cell-width repair');
assert(terminal.includes('terminal.bridge.mouseTracking = () => 0'), 'Keep PuTTY-style mouse selection');
console.log('Forced-colors regression: scoped ANSI palette protection, no Admin override');
