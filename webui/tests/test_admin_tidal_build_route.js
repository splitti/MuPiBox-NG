'use strict';
// TIDAL plays through Music Assistant: the page is public, the add-media source
// follows Music Assistant, and the removed direct provider stays switched off.
const assert=require('node:assert/strict');
const vm=require('node:vm');
const fs=require('node:fs');
const path=require('node:path');
const js=fs.readFileSync(path.resolve(__dirname,'../static/admin/admin.js'),'utf8');

const calls={navigate:[],nav:0};
const context={
 document:{documentElement:{dataset:{}},querySelector:()=>null},
 localStorage:{getItem:()=>null},
 console,
 settings:{providers:{tidal:{enabled:true,acknowledged:true}}},
 navigateAdmin:(view,subview)=>calls.navigate.push(view+'/'+subview),
 renderAdminGroupNav:()=>{calls.nav++},
 renderAdminSubview:()=>{},
 adminSettingsCategoryForRoute:()=>null,
 currentRoute:{view:'providers',subview:'overview'},
 tidalState:{available:false}
};
vm.createContext(context);
function snippet(start,end,inclusive=false){
 const i=js.indexOf(start),j=js.indexOf(end,i);
 assert(i>=0&&j>i,start+' not found');
 vm.runInContext(js.slice(i,inclusive?j+end.length:j),context);
}
snippet('const ADMIN_EXPERT_KEY=','// One switch row');
snippet('function providerEnabledForContent(','\n}\n',true);
vm.runInContext(`
 adminCurrentRoute=()=>currentRoute;
 request=async()=>{if(tidalState.fail)throw new Error('offline');return tidalState};
 var ADMIN_SUBVIEWS={providers:{tabs:[]}};
`,context);
const shown=(view,subview)=>vm.runInContext(`adminRouteShown({view:${JSON.stringify(view)},subview:${JSON.stringify(subview)}})`,context);
const contentEnabled=()=>vm.runInContext(`providerEnabledForContent('tidal')`,context);
const setExpert=on=>{if(on)context.document.documentElement.dataset.adminExpert='1';else delete context.document.documentElement.dataset.adminExpert};

(async()=>{
 const enabled=provider=>vm.runInContext(`providerEnabledForContent('${provider}')`,context);
 for(const expert of [false,true]){
  setExpert(expert);
  assert.equal(shown('providers','tidal'),true,`TIDAL page missing (expert=${expert})`);
 }
 assert.equal(enabled('tidal'),false,'direct TIDAL offered without its app');
 assert.equal(enabled('tidal-ma'),false,'TIDAL offered without Music Assistant');
 context.settings.providers.music_assistant={enabled:true};
 assert.equal(enabled('tidal-ma'),true);
 assert.equal(enabled('tidal'),false);
 setExpert(false);
 assert.equal(shown('providers','music-assistant'),false,'expert-only route changed');
 // The direct way needs the TIDAL app and a signed-in account.
 for(const [state,expected] of [['{active:true,configured:false}',false],['{active:false,configured:true}',false],['{active:true,configured:true}',true]]){
  vm.runInContext(`adminIntegrations={tidal:${state}}`,context);
  assert.equal(enabled('tidal'),expected,'direct TIDAL with '+state);
 }
 assert(js.includes("const savedProvider=provider==='tidal-ma'?'music-assistant':provider;"),'TIDAL rows must be Music Assistant rows');
 assert(js.includes("'/api/admin/tidal/music-assistant/search?q='"),'TIDAL search must stay scoped to TIDAL');
 console.log('ok - TIDAL page and add-media source follow Music Assistant');
})().catch(error=>{console.error(error);process.exit(1)});
