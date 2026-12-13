'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.resolve(__dirname,'../static/admin');
const nav=fs.readFileSync(path.join(root,'classic-navigation.js'),'utf8');
const css=fs.readFileSync(path.join(root,'classic-navigation.css'),'utf8');
const terminal=fs.readFileSync(path.join(root,'terminal-legacy.js'),'utf8');
const embedded=fs.readFileSync(path.join(root,'terminal.js'),'utf8');
const icons=nav.slice(nav.indexOf('const CLASSIC_ICONS='),nav.indexOf('function classicIcon'));
assert(icons.includes("settings:'<path d=\"M12 8a4"),'Settings must have toothed gear, not a sun/rays icon');
assert(css.includes('.classic-settings-subtree > .classic-sidebar-entry::after'),'Vertical tree branches missing');
assert(css.includes('.classic-settings-subtree > .classic-sidebar-entry:last-child::after'),'Last tree branch should end halfway');
assert(css.includes('.classic-settings-tts-subtree > .classic-sidebar-entry'),'TTS fourth-level tree needs joints too');
assert(css.includes('content:""!important;display:block!important'),'Tree joints must override previous content:none !important');
assert(terminal.includes('ngTerminalPreflight()'),'Terminal must retry transient transport errors');
assert(embedded.includes('ngTerminalFrame=null'),'Embedded shell must unload on route changes');
assert(terminal.includes("cache:'no-store'"),'Terminal check should not use a cache');
// Isolate the pure retry function with a fake request; no real credentials or network.
const start=terminal.indexOf('async function ngTerminalPreflight(){');
const end=terminal.indexOf('\nfunction ngTerminalSendSize()',start);
assert(start>=0&&end>start);
const preflight=terminal.slice(start,end);
async function run({responses=[]}){
 let attempts=0;
 const sandbox={
  fetch:async()=>{
   const result=responses[attempts++];
   if(result instanceof Error)throw result;
   return {ok:result?.ok??true,status:result?.status??200,
     json:async()=>result?.data??{ready:true}};
  },
  t:(_key,def)=>def,
  setTimeout:(fn)=>fn(),
  Promise,Error
 };
 vm.createContext(sandbox);vm.runInContext(preflight+'\nthis.check=ngTerminalPreflight',sandbox);
 try{return {result:await sandbox.check(),attempts}}catch(error){return {error:String(error.message),attempts}}
}
(async()=>{
 const transient=await run({responses:[new TypeError('Failed to fetch'),new TypeError('Failed to fetch'),{ok:true}]});
 assert.equal(transient.attempts,3);assert.equal(transient.result?.ready,true);
 const refused=await run({responses:[{ok:false,status:401,data:{error:'admin login required'}}]});
 assert.equal(refused.attempts,1);assert.match(refused.error,/admin login required/);
 const offline=await run({responses:[new TypeError('Failed to fetch'),new TypeError('Failed to fetch'),new TypeError('Failed to fetch')]});
 assert.equal(offline.attempts,3);
 assert.match(offline.error,/Terminal-API nicht erreichen/);
 assert.doesNotMatch(offline.error,/MuPiBox ist momentan nicht erreichbar/);
 console.log('Settings gear, tree lines and terminal readiness retry diagnostics OK');
})().catch(error=>{console.error(error);process.exitCode=1});
