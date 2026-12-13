'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.resolve(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const ctx={};vm.createContext(ctx);
const a=js.indexOf('const ADMIN_SUBVIEWS='),b=js.indexOf('let adminNavigationReady=',a);
const groupsA=js.indexOf('const ADMIN_GROUPS='),groupsB=js.indexOf('function adminGroupForRoute',groupsA);
assert(a>=0&&b>a&&groupsA>=0&&groupsB>groupsA);
vm.runInContext(js.slice(groupsA,groupsB),ctx);
vm.runInContext(js.slice(a,b),ctx);
const box=vm.runInContext("ADMIN_SUBVIEWS.box.tabs.find(tab=>tab.id==='audio')",ctx);
const hardware=vm.runInContext("ADMIN_SUBVIEWS.hardware.tabs.find(tab=>tab.id==='audio')",ctx);
assert.equal(box.label,'nav_box_volume_sounds');
assert.equal(box.fallback,'Lautstärke & Sounds');
assert.equal(hardware.label,'audio_output_title','Hardware output label must remain separate');
assert.equal(box.id,'audio','Do not change old route keys or saved settings behavior');
for(const lang of ['de','en','es','fr','it','nl','sv']){
 const t=JSON.parse(fs.readFileSync(path.join(root,'locales',lang+'.json')),'utf8');
 assert(t.nav_box_volume_sounds?.trim(),lang+' translation is missing');
}
console.log('Box & Bedienung > Lautstärke & Sounds; hardware Audio-Ausgabe unchanged');
