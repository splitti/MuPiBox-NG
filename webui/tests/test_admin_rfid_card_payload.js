'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const js=fs.readFileSync(path.join(__dirname,'../static/admin/admin.js'),'utf8');
const start=js.indexOf('async function saveRFIDBinding(){');
const end=js.indexOf('function renderRFIDCardBindings(){',start);
assert(start>=0&&end>start);
const fields={
 'rfid-save-binding':{disabled:false},
 'rfid-card-kind':{value:'reward'},
 'rfid-card-name':{value:'30 Minuten Bonuszeit'},
 'rfid-card-minutes':{value:'30'},
 'rfid-card-enabled':{checked:true},
 'rfid-learned-uid':{textContent:'1234567890'},
 'rfid-card-action':{value:'next'},
 'rfid-card-app':{value:'test-app'},
 'rfid-target-type':{value:'local-folder'},
 'rfid-target-id':{value:'test-folder'}
};
const calls=[],errors=[];
const ctx={rfidCardEditing:null,$:id=>fields[id],request:async(url,opts)=>calls.push({url,method:opts.method,body:JSON.parse(opts.body)}),
 hideRFIDCardEditor:()=>{},loadRFIDBindings:async()=>{},t:(key,fallback)=>fallback,message:(msg,error)=>{if(error)errors.push(msg)},rfidErrorMessage:e=>String(e)};
vm.createContext(ctx);
vm.runInContext(js.slice(start,end),ctx);
(async()=>{
 const reward={target_type:'reward-daily-time',target_id:'daily-time',name:'30 Minuten Bonuszeit',minutes:30};
 await ctx.saveRFIDBinding();
 assert.deepEqual(calls.pop(),{url:'/api/admin/rfid/cards',method:'POST',body:{...reward,tag_uid:'1234567890'}});
 ctx.rfidCardEditing={id:'reward-id'};
 for(const enabled of [false,true]){
  fields['rfid-card-enabled'].checked=enabled;
  await ctx.saveRFIDBinding();
  assert.deepEqual(calls.pop(),{url:'/api/admin/rfid/cards/reward-id',method:'PUT',body:{...reward,enabled}});
 }
 ctx.rfidCardEditing=null;
 for(const [kind,target_type,target_id] of [['media','local-folder','test-folder'],['control','player-action','next'],['app','community-app','test-app']]){
  fields['rfid-card-kind'].value=kind;
  await ctx.saveRFIDBinding();
  assert.deepEqual(calls.pop(),{url:'/api/admin/rfid/cards',method:'POST',body:{target_type,target_id,tag_uid:'1234567890'}});
 }
 fields['rfid-card-kind'].value='reward';
 fields['rfid-card-minutes'].value='241';
 await ctx.saveRFIDBinding();
 assert.equal(calls.length,0);
 assert.equal(errors.length,1);
 assert.equal(fields['rfid-save-binding'].disabled,false);
 console.log('RFID card create/edit payloads OK');
})().catch(e=>{console.error(e);process.exitCode=1});
