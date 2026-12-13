'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const {Terminal}=require('../static/admin/vendor/xterm.js');
const root=path.resolve(__dirname,'../static/admin');
const source=fs.readFileSync(path.join(root,'terminal-legacy.js'),'utf8');
const embedded=fs.readFileSync(path.join(root,'terminal.js'),'utf8');
const main=fs.readFileSync(path.join(root,'index.html'),'utf8');
const css=fs.readFileSync(path.join(root,'terminal.css'),'utf8');
const start=source.indexOf('function ngTerminalPreferTextSelection(term){');
const end=source.indexOf('\nfunction ngTerminalSetMaximized(on)',start);
assert(start>=0&&end>start,'Mouse-tracking blocker must exist before the terminal opens');
assert(source.includes('ngTerminalPreferTextSelection(ngTerminalInstance);'),'Both embedded and standalone terminals must install the selection handler');
const context={Set,Array};vm.createContext(context);vm.runInContext(source.slice(start,end)+'\nthis.install=ngTerminalPreferTextSelection',context);
function expectCaptured(flags,mouse){
 const terminal=new Terminal({cols:105,rows:30});
 context.install(terminal);
 return new Promise((resolve,reject)=>{
  terminal.write(flags,()=>{
   try{
    assert.equal(terminal._core.coreMouseService.activeProtocol,mouse,'PuTTY text selection must prevent mouse capture by htop');
    assert.equal(terminal.buffer.active.type,'alternate','ncurses alternate screen must still function');
    terminal.dispose();resolve();
   }catch(error){terminal.dispose();reject(error)}
  });
 });
}
(async()=>{
 await expectCaptured('\x1b[?1049h\x1b[?1006;1000h','NONE');
 await expectCaptured('\x1b[?1049h\x1b[?1000;1002h','NONE');
 await expectCaptured('\x1b[?1049h\x1b[?1003h','NONE');
 assert(main.includes('id="ng-terminal-maximize"'),'Embedded htop needs a larger display button');
 assert(!main.includes('id="ng-terminal-paste-input"'),'Legacy embedded paste dialog must be removed');
 assert(main.includes('id="ng-terminal-screen"'),'Embedded terminal host must remain');
 assert(embedded.includes("iframe.src='/admin/terminal-wterm.html?embedded=1'"),'Embedded shell uses the same proven wterm renderer');
 assert(embedded.includes('ngTerminalCommand('),'Embedded controls must forward to child shell');
 assert(css.includes('ng-terminal-wterm-frame'),'Embedded wterm host must be full-size');
 assert(css.includes('ng-terminal-maximized'),'Embedded terminal can be maximized');
 console.log('PuTTY selection persists in htop mouse mode; ncurses alternate screen, embedded controls OK');
})().catch(err=>{console.error(err);process.exitCode=1});
