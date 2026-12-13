'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const {Terminal}=require('../static/admin/vendor/xterm.js');
const shared=fs.readFileSync(path.resolve(__dirname,'../static/admin/terminal-legacy.js'),'utf8');
const standalone=fs.readFileSync(path.resolve(__dirname,'../static/admin/terminal-standalone.js'),'utf8');
assert(shared.includes('convertEol:false'),'PTY must not rewrite newline control sequences in full-screen applications');
assert(shared.includes("window.visualViewport?.addEventListener('resize'"),'Viewport changes must resize the PTY');
assert(shared.includes('window.requestAnimationFrame?.('),'Terminal should refit after initial paint');
assert(shared.includes("window.removeEventListener('resize',ngTerminalWindowResize)"),'Resizing listeners must be cleaned up');
assert(shared.includes('ngTerminalFit?.fit()'),'Terminal column/row measurement must come from fit addon');
assert(standalone.includes('ngTerminalFit?.fit()'),'Font size changes must recompute PTY dimensions');

const xterm=new Terminal({cols:100,rows:30,convertEol:false});
const ncurses='\x1b[?1049h\x1b[H\x1b[2J'
 +'\x1b[1;1HCPU 1: 24%\x1b[2;1HMemory 50%'
 +'\x1b[30;1HF1 Help  F2 Setup  F10 Quit'
 +'\x1b[3;1HProcesses\x1b[4;1H  PID USER COMMAND'
 +'\x1b[5;1H  101 mupibox htop';
xterm.write(ncurses,()=>{
 try{
  assert.equal(xterm.buffer.active.type,'alternate','htop requires alternate screen');
  const line=n=>xterm.buffer.active.getLine(n).translateToString(true);
  assert(line(0).includes('CPU 1: 24%'),'htop status must stay in the first row');
  assert(line(4).includes('101 mupibox htop'),'process line must not shift under rendering');
  assert(line(29).includes('F10 Quit'),'htop function keys must remain in the last row');
  xterm.resize(120,40);
  xterm.write('\x1b[40;1HF1 Help  F2 Setup  F10 Quit',()=>{
   try{
    assert(xterm.buffer.active.getLine(39).translateToString(true).includes('F10 Quit'));
    assert.equal(xterm.cols,120);assert.equal(xterm.rows,40);
    console.log('htop/ncurses alternate screen, PTY control characters and resizing verified');
    xterm.dispose();
   }catch(e){console.error(e);process.exitCode=1}
  });
 }catch(e){console.error(e);process.exitCode=1}
});
