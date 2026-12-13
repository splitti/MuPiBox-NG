'use strict';
const assert=require('node:assert/strict');
const vm=require('node:vm');
const fs=require('node:fs');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const admin=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const settings=fs.readFileSync(path.join(root,'settings-navigation.js'),'utf8');
class Element{
 constructor(tag='div'){this.tag=tag;this.children=[];this.dataset={};this.hidden=false;this.textContent='';this.className='';this.attributes={}}
 append(...items){this.children.push(...items)}
 replaceChildren(...items){this.children=[...items]}
 setAttribute(k,v){this.attributes[k]=v}
}
const registry=Object.fromEntries(['admin-settings-categories','admin-settings-heading','admin-settings-description'].map(k=>[k,new Element()]));
let navRenders=0;
const doc={
 documentElement:{dataset:{}},
 createElement:tag=>new Element(tag),
 querySelector:selector=>selector==='[data-admin-view]:not([hidden])'
  ?{dataset:{adminView:'settings',activeSubview:'system'}}
  :selector.startsWith('[data-admin-view="')?new Element():null,
 getElementById:id=>registry[id]||null
};
const ctx={document:doc,console,ADMIN_SUBVIEWS:{},localStorage:{getItem:()=>null,setItem:()=>{}},
 $:id=>registry[id],t:(key,fallback)=>fallback||key,
 adminSettingsRouteAvailable:()=>true,
 adminSettingsRouteLabel:(view,subview)=>view+'/'+subview,
 renderAdminGroupNav:()=>navRenders++,renderMobileMore:()=>{},
 renderAdminDashboardPins:()=>{},renderAdminDashboardAddPicker:()=>{},
 closeNGTerminal:()=>{},renderAdminSubview:()=>{},
 adminBeforeRouteChange:()=>true,location:{hash:''},
 adminGlobalSearchDialog:null,
 ttsMode:()=> 'offline'};
vm.createContext(ctx);
function snippet(source,start,end){
 const a=source.indexOf(start),b=source.indexOf(end,a);
 assert(a>=0&&b>a,start+' missing');vm.runInContext(source.slice(a,b),ctx)
}
snippet(admin,'const ADMIN_GROUPS=','function adminGroupForRoute');
snippet(admin,'const ADMIN_SETTINGS_CATEGORIES=','let adminNavigationReady=');
snippet(admin,'function adminGroupForRoute','// Browser-local expert mode');
snippet(admin,'const ADMIN_EXPERT_KEY=','// One switch row');
snippet(settings,'function adminSettingsCategoryTitle','function adminBreadButton');
function visibleTiles(){
 return registry['admin-settings-categories'].children.map(el=>el.children[0].textContent)
}
vm.runInContext("renderAdminSettingsLanding('system')",ctx);
const regular=visibleTiles();
assert.equal(regular.length,7,'Normal mode must show seven System & Maintenance tiles: '+regular);
for(const hidden of ['system/display','system/performance','system/terminal','maintenance/logs']){
 assert(!regular.includes(hidden),'Normal mode must hide '+hidden)
}
for(const expected of ['system/status','system/power','maintenance/diagnostics','maintenance/ui','maintenance/backup','maintenance/updates','about/']){
 assert(regular.includes(expected),'Regular mode should keep '+expected)
}
vm.runInContext('setAdminExpertMode(true)',ctx);
const advanced=visibleTiles();
assert.equal(advanced.length,11,'Expert mode must show all eleven tiles: '+advanced);
for(const expected of ['system/display','system/performance','system/terminal','maintenance/logs']){
 assert(advanced.includes(expected),'Expert mode must display '+expected)
}
vm.runInContext('setAdminExpertMode(false)',ctx);
assert.deepEqual(visibleTiles(),regular,'Disabling expert mode must refresh the right-hand tiles immediately');
assert(navRenders>=2,'Expert switch must also refresh left navigation');
vm.runInContext("renderAdminSettingsLanding('box')",ctx);
const box=registry['admin-settings-categories'].children;
const ttsGroup=box.find(element=>element.className==='admin-settings-tts-group');
assert(ttsGroup,'TTS group should remain available');
assert(!ttsGroup.children.some(element=>element.children[0]?.textContent==='tts/cache'),'TTS cache must be hidden');
vm.runInContext('setAdminExpertMode(true)',ctx);
vm.runInContext("renderAdminSettingsLanding('box')",ctx);
const expertTTS=registry['admin-settings-categories'].children.find(el=>el.className==='admin-settings-tts-group');
assert(expertTTS.children.some(el=>el.children[0]?.textContent==='tts/cache'),'TTS cache must return in expert mode');
console.log('Expert mode: right-hand category tiles, sidebar refresh, TTS subgroup and immediate switching OK');
