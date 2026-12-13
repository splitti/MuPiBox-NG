'use strict';
const assert=require('node:assert/strict');
const vm=require('node:vm');
const fs=require('node:fs');
const path=require('node:path');
const js=fs.readFileSync(path.join(__dirname,'../static/admin/admin.js'),'utf8');
const source=js.slice(js.indexOf('// The box is authoritative;'),js.indexOf('// One switch row'));
(async()=>{
 let legacy='1',server=null,fail=false,errors=0,calls=[];
 const ctx={document:{documentElement:{dataset:{}}},console,
  ADMIN_EXPERT_KEY:'mupibox-admin-expert',
  localStorage:{getItem:()=>legacy,setItem:(_,v)=>legacy=v},
  request:async(_,options)=>{
   const method=options.method||'GET';calls.push(method);
   if(fail)throw new Error('offline');
   if(method==='PUT'||(method==='POST'&&server===null))server=JSON.parse(options.body).enabled;
   return {enabled:server};
  },
  setAdminExpertMode:on=>{if(on)ctx.document.documentElement.dataset.adminExpert='1';else delete ctx.document.documentElement.dataset.adminExpert},
  message:()=>errors++
 };
 vm.createContext(ctx);vm.runInContext(source,ctx);
 const load=()=>vm.runInContext('loadAdminExpertMode()',ctx);
 const save=on=>vm.runInContext('persistAdminExpertMode('+on+')',ctx);
 await load();assert.equal(server,true);assert.deepEqual(calls,['GET','POST']);
 legacy=null;calls=[];await load();assert.equal(ctx.document.documentElement.dataset.adminExpert,'1');assert.deepEqual(calls,['GET']);
 await save(false);assert.equal(server,false);assert.equal(ctx.document.documentElement.dataset.adminExpert,undefined);
 legacy='1';await load();assert.equal(ctx.document.documentElement.dataset.adminExpert,undefined);assert.equal(legacy,'0');
 fail=true;await save(true);assert.equal(errors,1);assert.equal(server,false);assert.equal(ctx.document.documentElement.dataset.adminExpert,undefined);
 console.log('Expert preference migration, browser reset, server precedence, disable and failed save OK');
})().catch(error=>{console.error(error);process.exitCode=1});
