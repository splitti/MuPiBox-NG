'use strict';
// Pages that belong to an app are offered once it is installed or keeps settings.
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const js=fs.readFileSync(path.join(__dirname,'../static/admin/admin.js'),'utf8');
const start=js.indexOf('function adminRouteShown('),end=js.indexOf('async function refreshAdminBuildRoutes(');
function setup(integrations){
 const blocks=['wled','homeassistant'].map(name=>({dataset:{integrationBlock:name},hidden:false}));
 const hints=['wled','audiobookshelf'].map(name=>{const span={},button={},forget={hidden:true};return{dataset:{integration:name},hidden:true,span,button,forget,querySelector:s=>s==='span'?span:s==='button'?button:forget}});
 const context={adminRouteBlocked:()=>false,t:(key)=>key,routes:[],navigateAdmin:(...r)=>context.routes.push(r),
  adminCurrentRoute:()=>({view:'smart-home',subview:''}),renderAdminGroupNav:()=>{},ADMIN_SUBVIEWS:{},
  document:{addEventListener(){},querySelectorAll:s=>s==='[data-integration-block]'?blocks:hints},
  fetch:async()=>integrations?{ok:true,json:async()=>({integrations})}:{ok:false,json:async()=>({})}};
 vm.createContext(context);
 vm.runInContext(js.slice(start,end),context);
 const shown=(view,subview)=>vm.runInContext('adminRouteShown({view:'+JSON.stringify(view)+',subview:'+JSON.stringify(subview)+'})',context);
 return{context,blocks,hints,shown,load:()=>vm.runInContext('refreshAdminIntegrations()',context)};
}
const state=(installed,active,stored)=>({installed,active,stored});
test('menu entries and blocks follow installed or kept settings',async()=>{
 const page=setup({wled:state(true,false,false),homeassistant:state(false,false,false),audiobookshelf:state(false,false,true),links:state(false,false,false)});
 assert.equal(page.shown('providers','audiobookshelf'),false,'nothing known yet');
 await page.load();
 assert.equal(page.shown('providers','audiobookshelf'),true,'kept settings stay reachable');
 assert.equal(page.shown('providers','links'),false);
 assert.equal(page.shown('smart-home',''),true,'the native Home Assistant page is always there');
 assert.deepEqual(page.blocks.map(b=>b.hidden),[false,true]);
 assert.equal(page.hints[0].hidden,false);
 assert.equal(page.hints[0].span.textContent,'integration_inactive');
 assert.equal(page.hints[1].span.textContent,'integration_missing');
 assert.equal(page.hints[1].forget.hidden,false,'leftovers can be removed');
 assert.equal(page.hints[0].forget.hidden,true,'not while an app is installed');
 page.hints[0].button.onclick();
 assert.deepEqual(page.context.routes,[['providers','plugins']]);
});
test('an active app shows no hint; a refused request changes nothing',async()=>{
 const active=setup({wled:state(true,true,true),audiobookshelf:state(true,true,true)});
 await active.load();
 assert.deepEqual(active.hints.map(h=>h.hidden),[true,true]);
 const refused=setup(null);
 await refused.load();
 assert.equal(refused.shown('providers','links'),false);
 assert.equal(refused.hints[0].hidden,true);
});
