'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.resolve(__dirname,'../static/admin');
const code=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const start=code.indexOf('const QUICK_UPDATE_DAY_KEY=');
const end=code.indexOf('let dietPiLastPoll=',start);
assert(start>0&&end>start,'Daily update implementation must exist');
const storage=new Map();
let clock='2026-10-18T08:00:00', available=null, fail=false, count=0;
const Clock=class extends Date{
 constructor(...args){super(...(args.length?args:[clock]));}
 static now(){return new Date(clock).getTime();}
};
const dom={hidden:false,querySelector:()=>null,querySelectorAll:()=>[]};
const ctx={
 Date:Clock,console:{warn(){}},localStorage:{getItem:key=>storage.get(key)||null,setItem:(key,val)=>storage.set(key,val),removeItem:key=>storage.delete(key)},
 authState:{authenticated:true},document:dom,classicInstalledVersion:'0.1.0-test',quickUpdateAvailable:null,
 t:(_key,fallback)=>fallback,$:()=>null,renderClassicVersion(){},
 request:async path=>{
  count++;
  if(fail)throw Error('offline');
  if(path.endsWith('/status'))return {current_version:'0.1.0-test',status:{state:'idle'}};
  if(path.endsWith('/check'))return {update_available:!!available,release:available?{version:available}:null};
  throw Error('Unexpected URL '+path)
 }
};
vm.createContext(ctx);vm.runInContext(code.slice(start,end),ctx);
(async()=>{
 await vm.runInContext('checkQuickUpdateAvailability()',ctx);
 assert.equal(count,2,'First visit must check status and manifest');
 assert.equal(vm.runInContext('quickUpdateState',ctx),'current');
 assert.equal(JSON.parse(storage.get('mupibox-admin-daily-update-v1')).day,'2026-10-18');
 await vm.runInContext('checkQuickUpdateAvailability()',ctx);
 assert.equal(count,2,'Repeat same-day visit must use cache');
 // Cached results survive an Admin page reload in the same browser.
 vm.runInContext("quickUpdateLastCheck=0;quickUpdateState='unknown'",ctx);
 await vm.runInContext('checkQuickUpdateAvailability()',ctx);
 assert.equal(count,2,'Reload on the same day must not fetch the manifest');
 clock='2026-10-19T07:15:00';available='0.1.1';
 await vm.runInContext('checkQuickUpdateAvailability()',ctx);
 assert.equal(count,4,'New local day must check again');
 assert.equal(vm.runInContext('quickUpdateState',ctx),'available');
 assert.equal(ctx.quickUpdateAvailable.version,'0.1.1');
 await vm.runInContext('checkQuickUpdateAvailability()',ctx);
 assert.equal(count,4,'Available-version result is cached until next day');
 vm.runInContext('invalidateQuickUpdateCheck()',ctx);
 // Forced channel change initiates a new check in the background.
 await new Promise(resolve=>setImmediate(resolve));
 assert.equal(count,6,'Changed update channel must bypass daily cache');
 clock='2026-10-20T08:00:00';fail=true;
 await vm.runInContext('checkQuickUpdateAvailability()',ctx);
 assert.equal(vm.runInContext('quickUpdateState',ctx),'error');
 assert.equal(count,7,'Failure must not be cached as up-to-date');
 await vm.runInContext('checkQuickUpdateAvailability()',ctx);
 assert.equal(count,7,'Failure must not trigger an immediate retry storm');
 clock='2026-10-20T08:06:00';fail=false;available=null;
 await vm.runInContext('checkQuickUpdateAvailability()',ctx);
 assert.equal(count,9,'After five minutes retry must be allowed');
 assert.equal(vm.runInContext('quickUpdateState',ctx),'current');
 console.log('Daily update badge: once per day, available, channel change, failure and retry OK');
})().catch(err=>{console.error(err);process.exitCode=1});
