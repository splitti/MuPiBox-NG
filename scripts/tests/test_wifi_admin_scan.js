// Execute the actual scan functions with a simulated stalled fetch, without a DOM.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const source=fs.readFileSync('webui/static/admin/network-control.js','utf8');
const segment=source.slice(source.indexOf(' function cancelScan(){'),source.indexOf(' // Only stores the network'));
const notices=[];
let calls=0;
let expire;
const context=vm.createContext({
 AbortController, setTimeout:(fn,ms)=>{assert.equal(ms,35000);expire=fn;return 1},clearTimeout:()=>{},
 t:(k,f)=>f, say:text=>notices.push(text), renderConfig:()=>{},
 request:(path,{signal})=>{calls++;return new Promise((resolve,reject)=>signal.addEventListener('abort',()=>reject(new Error('aborted')),{once:true}))}
});
vm.runInContext("let scan_=null,scanned=[],config='wlan0',configKey='';"+segment,context);
(async()=>{
 const first=vm.runInContext('scan()',context);
 await vm.runInContext('scan()',context);
 assert.equal(calls,1);
 expire();await first;
 assert.match(notices.at(-1),/interrupted/);assert.equal(vm.runInContext('scan_',context),null);
 const next=vm.runInContext('scan()',context);
 assert.equal(calls,2);vm.runInContext('cancelScan()',context);await next;
 assert.equal(vm.runInContext('scan_',context),null);
 console.log('Wi-Fi scan timeout, cancellation and retry passed');
})().catch(err=>{console.error(err);process.exitCode=1});
