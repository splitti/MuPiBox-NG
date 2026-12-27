'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.resolve(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
assert.match(html,/<section id="box-view" data-admin-view="box" hidden>/,
 'The Box form must never be the visible default before navigation finishes');
const start=js.indexOf('function primeAdminRouteShell(){');
const end=js.indexOf('function restoreAdminRoute(){',start);
assert(start>=0&&end>start,'A synchronous shell route must be available before full bootstrap');
const moved=js.match(/^function adminMovedRoute[^\n]*$/m)[0];
assert(moved);
const source=moved+'\n'+js.slice(start,end);
const showAdmin=js.match(/function showAdmin\(\)\{[^\n]+/)[0];
assert(showAdmin.indexOf('primeAdminRouteShell()')>=0&&showAdmin.indexOf('primeAdminRouteShell()')<showAdmin.indexOf("$('admin-main').hidden=false"),
 'The shell must select its route before the main content becomes visible');
for(const [hash,expectedView,expectedSub] of [
 ['#providers/overview','providers','overview'],
 ['#box/theme','box','theme'],
 ['#box/security','box','security'],
 ['#settings/appearance','settings','appearance'],
 ['','quick',''],
 ['#system/terminal','settings','system']
]){
 const views=['quick','settings','box','network','providers','system'].map(adminView=>({dataset:{adminView},hidden:adminView==='box'?true:true}));
 let rendered='', nav='',breadcrumbs='';
 const context={
  location:{hash},
  document:{
   querySelector:selector=>{const match=selector.match(/data-admin-view="([^"]+)"/);return match?views.find(view=>view.dataset.adminView===match[1]):null},
   querySelectorAll:selector=>selector==='[data-admin-view]'?views:[]
  },
  adminDefaultSubview:view=>({quick:'',settings:'',box:'general',providers:'overview',system:'status'})[view]||'',
  adminExpertMode:()=>false,
  adminExpertRoute:(view,subview)=>view==='system'&&subview==='terminal',
  adminRouteBlocked:(view,subview)=>view==='system'&&subview==='terminal',
  adminExpertFallbackRoute:()=>({view:'settings',subview:'system'}),
  ADMIN_SETTINGS_CATEGORIES:[{id:'appearance'},{id:'system'}],
  renderAdminSettingsLanding:()=>{},
  renderAdminSubview:(view,subview)=>{rendered=view+'/'+subview;return subview},
  updateMobileNav:()=>{},renderAdminGroupNav:(view,subview)=>{nav=view+'/'+subview},
  renderAdminPath:(view,subview)=>{breadcrumbs=view+'/'+subview},
  renderClassicPageOutline:()=>{}
 };
 vm.createContext(context);
 vm.runInContext(source,context);
 context.primeAdminRouteShell();
 assert.equal(views.filter(view=>!view.hidden).length,1,'Only one view can be visible');
 assert.equal(views.find(view=>!view.hidden).dataset.adminView,expectedView,hash);
 assert.equal(nav,expectedView+'/'+expectedSub,hash);
 assert.equal(breadcrumbs,nav,hash);
 if(expectedView==='box'||expectedView==='providers')assert.equal(rendered,nav,hash);
}
console.log('Admin initial route: only the requested page is visible before async initialization.');
