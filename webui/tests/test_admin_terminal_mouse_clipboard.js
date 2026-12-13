'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const raw=fs.readFileSync(path.resolve(__dirname,'../static/admin/terminal-standalone.js'),'utf8');
assert(raw.includes("addEventListener('mouseup',onMouseUp)"));
assert(raw.includes("addEventListener('contextmenu',onContextMenu)"));
assert(raw.includes("document.execCommand('copy')"));
assert(raw.includes('ngTerminalInstance.paste(text)'));
assert(raw.includes("addEventListener('paste',onPaste)"));

function nodeStub(id){
 const events={};
 return {
  id,hidden:true,style:{},textContent:'',value:'',disabled:false,
  events,focus(){this.focused=true},select(){this.selected=true},remove(){this.removed=true},
  setAttribute(){},
  addEventListener(type,fn){events[type]=fn},
  removeEventListener(type){delete events[type]}
 };
}
const elements=Object.fromEntries([
 'ng-terminal-screen','ng-shell-hint','ng-shell-paste-help',
 'ng-shell-paste-input','ng-shell-paste-cancel','ng-shell-overlay',
 'ng-shell-message','ng-terminal-open'
].map(id=>[id,nodeStub(id)]));
const copied=[],pasted=[];
let shortcut;
const terminal={
 getSelection:()=> 'hello from selection',
 hasSelection:()=>true,
 focus(){},
 paste(value){pasted.push(value)},
 attachCustomKeyEventHandler(fn){shortcut=fn},
 options:{fontSize:15}
};
const docEvents={},windowEvents={};
const document={
 getElementById:id=>elements[id]||null,
 body:{append(area){this.lastArea=area}},
 createElement(){return nodeStub('textarea')},
 execCommand(cmd){
  assert.equal(cmd,'copy');
  copied.push(document.body.lastArea.value);
  return true;
 },
 addEventListener(type,fn){docEvents[type]=fn},
 removeEventListener(type){delete docEvents[type]}
};
const windowMock={
 NG_TERMINAL_STANDALONE:true,isSecureContext:false,innerWidth:900,innerHeight:600,
 addEventListener(type,fn){windowEvents[type]=fn},
 removeEventListener(type){delete windowEvents[type]}
};
const sandbox={
 window:windowMock,document,
 navigator:{clipboard:undefined},
 ngTerminalInstance:terminal,
 ngTerminalSocket:{readyState:1},ngTerminalFit:{fit(){}},ngTerminalSendSize(){},
 WebSocket:{OPEN:1},fetch:async()=>{},
 URLSearchParams,location:{},TextEncoder,clearTimeout,setTimeout:()=>1,
 console
};
vm.createContext(sandbox);
vm.runInContext(raw,sandbox);
vm.runInContext('ngStandaloneInstallKeys()',sandbox);
const prevent={preventDefault(){this.prevented=true}};
elements['ng-terminal-screen'].events.mousedown({button:0});
windowEvents.mouseup({button:0});
assert.deepEqual(copied,['hello from selection'],'Mouse release must copy exact xterm selection');
elements['ng-terminal-screen'].events.contextmenu({clientX:40,clientY:60,...prevent});
assert.equal(elements['ng-shell-paste-help'].hidden,false,'HTTP must show clipboard paste fallback');
assert(elements['ng-shell-paste-input'].focused,'Native browser paste target must receive focus');
const pasteEvent={clipboardData:{getData:()=> 'from system clipboard'},preventDefault(){this.handled=true}};
elements['ng-shell-paste-input'].events.paste(pasteEvent);
assert(pasteEvent.handled,'Native paste event must be handled');
assert.deepEqual(pasted,['from system clipboard'],'Paste must use xterm API and preserve Bash semantics');
assert.equal(elements['ng-shell-paste-help'].hidden,true,'Successful paste closes fallback');
shortcut({type:'keydown',ctrlKey:true,shiftKey:true,code:'KeyC',preventDefault(){}});
assert.deepEqual(copied,['hello from selection','hello from selection'],'Keyboard copy must also work');
vm.runInContext('ngStandaloneCleanup()',sandbox);
assert.equal(windowEvents.mouseup,undefined,'Listeners must be removed between sessions');

(async()=>{
 windowMock.isSecureContext=true;
 const active={...sandbox.navigator,clipboard:{readText:async()=> 'secure clipboard'}};
 sandbox.navigator=active;
 vm.runInContext('ngStandaloneInstallKeys()',sandbox);
 elements['ng-terminal-screen'].events.contextmenu({clientX:20,clientY:30,...prevent});
 await new Promise(setImmediate);
 assert.deepEqual(pasted,['from system clipboard','secure clipboard'],'Secure right click pastes directly');
 console.log('Mouse-selection auto-copy; HTTP fallback Ctrl+V; HTTPS right-click; cleanup tested');
})().catch(e=>{console.error(e);process.exitCode=1});
