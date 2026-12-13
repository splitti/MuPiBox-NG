// Execute the actual scan functions with a simulated stalled fetch, without a DOM.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const source=fs.readFileSync('webui/static/admin/admin.js','utf8');
const segment=source.slice(source.indexOf('let wifiScanController=null;'),source.indexOf('async function connectWifi(){'));
const button={disabled:false,textContent:'Scan'};
const notices=[];
let calls=0;
let expire;
const context=vm.createContext({
 AbortController, setTimeout:(fn,ms)=>{assert.equal(ms,35000);expire=fn;return 1},clearTimeout:()=>{},
 $:id=>id==='scan-wifi'?button:{value:'auto'}, t:(k,f)=>f, message:(text,error)=>notices.push({text,error}),
 request:(path,{signal})=>{calls++;return new Promise((resolve,reject)=>signal.addEventListener('abort',()=>reject(new Error('aborted')),{once:true}))}
});
vm.runInContext(segment,context);
(async()=>{
 const first=vm.runInContext('scanWifi()',context);
 await vm.runInContext('scanWifi()',context);
 assert.equal(calls,1);assert.equal(button.disabled,true);
 expire();await first;
 assert.equal(button.disabled,false);assert.equal(button.textContent,'Scan');assert.equal(notices.at(-1).error,true);
 const next=vm.runInContext('scanWifi()',context);
 assert.equal(calls,2);vm.runInContext('cancelWifiScan()',context);await next;
 assert.equal(button.disabled,false);
 console.log('Wi-Fi scan timeout, cancellation and retry passed');
})().catch(err=>{console.error(err);process.exitCode=1});
