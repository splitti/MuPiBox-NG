'use strict';
// Audit E6: the private direct TIDAL test page must not appear in the public
// build (backend reports available:false), in normal or expert mode, while a
// developer build with the experiment compiled in keeps it.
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
 // Fail-closed before the backend answered.
 assert.equal(shown('providers','tidal'),false,'TIDAL test page visible before the build check');
 assert.equal(contentEnabled(),false,'TIDAL wizard source offered before the build check');

 // Public build: hidden in normal and expert mode, even with old settings on.
 await vm.runInContext('refreshAdminBuildRoutes()',context);
 for(const expert of [false,true]){
  setExpert(expert);
  assert.equal(shown('providers','tidal'),false,`public build exposed TIDAL test page (expert=${expert})`);
 }
 assert.equal(contentEnabled(),false,'public build offered the private TIDAL wizard source');
 // Unrelated provider pages and expert rules stay as before.
 setExpert(false);
 assert.equal(shown('providers','spotify'),true);
 assert.equal(shown('providers','music-assistant'),false,'expert-only route changed');
 setExpert(true);
 assert.equal(shown('providers','music-assistant'),true,'Music Assistant (public TIDAL path) hidden in expert mode');

 // A deep link to the hidden page is redirected away.
 context.currentRoute={view:'providers',subview:'tidal'};
 await vm.runInContext('refreshAdminBuildRoutes()',context);
 assert.equal(calls.navigate.length,1,'hidden TIDAL deep link was not redirected');

 // Backend unreachable: stay hidden.
 context.tidalState={fail:true};
 await vm.runInContext('refreshAdminBuildRoutes()',context);
 assert.equal(shown('providers','tidal'),false);

 // Developer build with the experiment enabled keeps its page.
 context.currentRoute={view:'providers',subview:'overview'};
 context.tidalState={available:true};
 await vm.runInContext('refreshAdminBuildRoutes()',context);
 setExpert(false);
 assert.equal(shown('providers','tidal'),false,'legacy route became visible');
 assert.equal(contentEnabled(),false,'removed provider became enabled');
 console.log('ok - private TIDAL test page hidden in public builds');
})().catch(error=>{console.error(error);process.exit(1)});
