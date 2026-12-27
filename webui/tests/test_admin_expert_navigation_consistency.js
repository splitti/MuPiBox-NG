'use strict';
// Exercise real client policy and catalog renderers in both UI modes.
const assert=require('node:assert/strict');
const vm=require('node:vm');
const fs=require('node:fs');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const settings=fs.readFileSync(path.join(root,'settings-navigation.js'),'utf8');
const dashboard=fs.readFileSync(path.join(root,'dashboard-customize.js'),'utf8');
class FakeElement {
 constructor(){this.children=[];this.hidden=false;this.dataset={};this.attributes={};this.textContent='';this.className=''}
 append(...items){this.children.push(...items)}
 prepend(...items){this.children.unshift(...items)}
 replaceChildren(...items){this.children=[...items]}
 setAttribute(key,value){this.attributes[key]=value}
}
const registry={
 'admin-settings-categories':new FakeElement(),
 'admin-settings-heading':new FakeElement(),
 'admin-settings-description':new FakeElement(),
 'admin-dashboard-pins':new FakeElement(),
 'admin-dashboard-empty':new FakeElement(),
 'dashboard-customize-toggle':{getAttribute:()=> 'false'}
};
const document={
 documentElement:{dataset:{}},
 createElement:()=>new FakeElement(),
 querySelector:selector=>selector.startsWith('[data-admin-view="')?new FakeElement():null
};
const context={document,localStorage:{getItem:()=>null},console,
 t:(key,fallback)=>fallback||key,
 $:id=>registry[id],
 ttsMode:()=> 'offline',
 location:{hash:''},
 adminBeforeRouteChange:()=>true,
 showView:()=>{},
 adminSubviewIcon:()=> '•'
};
vm.createContext(context);
vm.runInContext(js.match(/^function adminMovedRoute[^\n]*$/m)[0],context);
function snippet(source,start,end){
 const i=source.indexOf(start),j=source.indexOf(end,i);
 assert(i>=0&&j>i,start+' not found');
 vm.runInContext(source.slice(i,j),context)
}
snippet(js,'const ADMIN_GROUPS=','function adminGroupForRoute');
snippet(js,'function adminGroupForRoute','// Browser-local expert mode');
snippet(js,'const ADMIN_EXPERT_KEY=','// One switch row');
snippet(js,'const ADMIN_SUBVIEWS=','let adminNavigationReady=');
snippet(settings,'let adminDashboardFavorites=','function adminBreadButton');
snippet(js,'function navigateAdmin(','function restoreAdminRoute');
snippet(js,'function adminGlobalSearchEntries(','function adminGlobalSearchMatches');
snippet(dashboard,'function dashboardPickerRoutes(','function renderDashboardAddPicker');
snippet(settings,'function renderAdminDashboardPins(){','async function saveAdminDashboardFavorites(next){');

const expert=['providers/music-assistant','providers/sendspin','tts/cache',
 'hardware/fan','system/display','system/performance','system/terminal','maintenance/logs',
 'network/certificate','mqtt','telegram'];
function isVisible(route){
 return vm.runInContext('adminRouteShown({view:'+JSON.stringify(route.split('/')[0])+
  ',subview:'+JSON.stringify(route.split('/')[1]||'')+'})',context);
}
function settingsPages(category){
 vm.runInContext('renderAdminSettingsLanding('+JSON.stringify(category)+')',context);
 const items=registry['admin-settings-categories'].children;
 return items.flatMap(el=>el.className==='admin-settings-tts-group'
  ?el.children.slice(1).map(button=>button.children[0].textContent)
  :[el.children[0]?.textContent]).filter(Boolean);
}
function globalSearchKeys(){return Array.from(vm.runInContext('adminGlobalSearchEntries().map(item=>item.key)',context))}
function pickerKeys(){return Array.from(vm.runInContext('dashboardPickerRoutes().map(item=>item.key)',context))}
for(const key of expert)assert(!isVisible(key),'Normal mode exposed '+key);
assert(isVisible('tts/config'));
assert(isVisible('smart-home'));assert(globalSearchKeys().includes('smart-home'));
for(const key of ['mqtt','telegram'])assert(!globalSearchKeys().includes(key),'Global search exposed '+key);
assert(settingsPages('network').includes('Smart Home'));
assert(!settingsPages('network').includes('MQTT'));assert(!settingsPages('network').includes('Telegram'));
assert(!settingsPages('box').includes('Cache'),'TTS cache appeared in normal Settings landing');
assert(!settingsPages('system').includes('Browser-Terminal'));
assert(!settingsPages('system').includes('Protokolle'));
assert(!globalSearchKeys().includes('tts/cache'),'Global search exposed Cache');
assert(!globalSearchKeys().includes('system/terminal'),'Global search exposed Terminal');
assert(!pickerKeys().includes('tts/cache'),'Start add-picker exposed Cache');
assert(!pickerKeys().includes('providers/sendspin'),'Start add-picker exposed Sendspin');
vm.runInContext('adminDashboardFavorites=["tts/cache","box/general","system/terminal"]',context);
vm.runInContext('renderAdminDashboardPins()',context);
assert.deepEqual(registry['admin-dashboard-pins'].children.map(el=>el.dataset.route),['box/general'],'Existing expert pins should be hidden without deleting');
context.location.hash='';
vm.runInContext("navigateAdmin('tts','cache')",context);
assert.equal(context.location.hash,'#settings/box','Expert TTS bookmark must not open in normal mode');
context.location.hash='';
vm.runInContext("navigateAdmin('providers','sendspin')",context);
assert.equal(context.location.hash,'#providers/overview');
context.location.hash='';
vm.runInContext("navigateAdmin('system','terminal')",context);
assert.equal(context.location.hash,'#settings/system');

document.documentElement.dataset.adminExpert='1';
for(const key of expert)assert(isVisible(key),'Expert mode missed '+key);
assert(settingsPages('box').includes('Cache'),'Expert mode lost TTS cache');
assert(globalSearchKeys().includes('tts/cache'),'Search lost expert cache');
assert(pickerKeys().includes('providers/sendspin'),'Start picker lost expert provider');
vm.runInContext('renderAdminDashboardPins()',context);
assert.deepEqual(registry['admin-dashboard-pins'].children.map(el=>el.dataset.route),['tts/cache','box/general','system/terminal']);
context.location.hash='';
vm.runInContext("navigateAdmin('tts','cache')",context);
assert.equal(context.location.hash,'#tts/cache','Expert mode must retain direct cache route');
console.log('Expert visibility: landing, categories, search, Start picker, persisted pins, routes and 9 expert pages OK');
