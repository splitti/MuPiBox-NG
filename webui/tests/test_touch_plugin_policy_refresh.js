'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const qml=fs.readFileSync(path.join(__dirname,'../../ui/qtquick/App.qml'),'utf8');
const start=qml.indexOf('    function refreshTouchPlugins()');
const end=qml.indexOf('    Timer {',start);
assert(start>=0&&end>start);
const info=[],warnings=[],exits=[];
let response={status:403,error:'parental control: playback is currently unavailable'};
const root={backendOnline:true,touchPlugins:[{id:'example'}],lastTouchPluginDenial:'',
 activeTouchPlugin:{id:'example'},pluginActive:()=>true,
 exitTouchPlugin:reason=>exits.push(reason),
 requestJson(method,url,payload,done,failed){
  if(response.status===200)done({apps:response.apps});
  else failed(response.status,{responseText:JSON.stringify({error:response.error})});
 }};
const ctx={root,console:{info:v=>info.push(v),warn:v=>warnings.push(v)}};
vm.createContext(ctx);vm.runInContext(qml.slice(start,end),ctx);
ctx.refreshTouchPlugins();ctx.refreshTouchPlugins();
assert.equal(info.length,1);assert.equal(warnings.length,0);assert.equal(exits.length,0);
assert.equal(root.touchPlugins.length,1);
response={status:403,error:'touch plugin API is local-only'};
ctx.refreshTouchPlugins();assert.equal(warnings.length,1);
response={status:403,error:'community apps disabled'};
ctx.refreshTouchPlugins();assert.equal(root.touchPlugins.length,0);
assert.deepEqual(exits,['community_apps_disabled']);
response={status:200,apps:[{id:'example'}]};
ctx.refreshTouchPlugins();assert.equal(root.lastTouchPluginDenial,'');
assert.equal(root.touchPlugins.length,1);
console.log('Touch plugin refresh: expected denials, real failures and recovery OK');
