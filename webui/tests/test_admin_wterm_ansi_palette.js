'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const script=fs.readFileSync(path.resolve(__dirname,'../static/admin/terminal-wterm.js'),'utf8');
const begin=script.indexOf('const MUPI_TERMINAL_THEME = Object.freeze(');
const end=script.indexOf('const encoder = new TextEncoder();',begin);
assert(begin>0&&end>begin,'WTerm host/engine palette setup should be present');
const vmContext={Object,Number};
vm.createContext(vmContext);
vm.runInContext(script.slice(begin,end)+
 '\nthis.applyTheme=applyMuPiTerminalTheme;this.theme=MUPI_TERMINAL_THEME',vmContext);
const changes=new Map();
const host={style:{setProperty:(name,value)=>changes.set(name,value)}};
let options=null;
const core={setThemeColors:next=>{options=next;}};
vmContext.applyTheme(core,host);
assert(options&&options.palette,'Ghostty must receive the ANSI palette, not CSS alone');
assert.equal(options.palette.length,16,'exactly sixteen indexed ANSI entries');
for(const key of ['foreground','background','cursor']){
 assert(Number.isInteger(options[key])&&options[key]>=0&&options[key]<=0xffffff);
 assert.equal(changes.get('--term-'+(key==='foreground'?'fg':key==='background'?'bg':key)),
  '#'+options[key].toString(16).padStart(6,'0'),
  'DOM and Ghostty theme defaults must match');
}
for(let index=0;index<16;index++){
 const hex=changes.get('--term-color-'+index);
 assert.match(hex,/^#[0-9a-f]{6}$/i);
 assert.equal(Number.parseInt(hex.slice(1),16),options.palette[index],
  'ANSI '+index+' must match between Ghostty and DOM');
}
assert.notEqual(options.palette[1],options.palette[2]);
assert.notEqual(options.palette[2],options.palette[6]);
assert(options.palette[1]!==options.foreground,'Red should stand out from ordinary white text');
assert(script.indexOf('applyMuPiTerminalTheme(terminalCore')<
       script.indexOf('terminal=new WTerm('),
       'Palette must be in place before any PTY output is rendered');
assert(script.includes('startCellWidthRepair(terminal)'),
 'Keep the proven width fix unchanged');
console.log('WTerm theme: Ghostty and DOM share distinct 16-color ANSI palette; width repair retained');
