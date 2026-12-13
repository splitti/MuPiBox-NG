'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const base=path.resolve(__dirname,'../static/admin');
const source=fs.readFileSync(path.join(base,'classic-navigation.js'),'utf8');
const settings=fs.readFileSync(path.join(base,'settings-navigation.js'),'utf8');
const css=fs.readFileSync(path.join(base,'classic-navigation.css'),'utf8');
class Element{
 constructor(tag='div'){
  this.tagName=tag;this.children=[];this.attributes={};this.dataset={};this.hidden=false;this.className='';this.textContent='';this.title='';
  this.classList={add:name=>this.className+=' '+name};
 }
 append(...children){this.children.push(...children)}
 setAttribute(name,value){this.attributes[name]=value}
 querySelector(){return null}
}
const store={};
const context={
 document:{createElement:name=>new Element(name)},
 sessionStorage:{getItem:key=>store[key]||null,setItem:(key,value)=>{store[key]=value}},
 t:(key,fallback)=>fallback||key,
 classicIcon:()=>new Element('svg'),
 classicChevron:()=>new Element('svg'),
 adminDashboardFavorites:[],
 adminSettingsRouteAvailable:(view,subview)=>['box/theme','providers/spotify','tts/voices','system/terminal','box/general','parental/'].includes(view+'/'+subview),
 adminRouteShown:({view,subview})=>view+'/'+subview!=='system/terminal',
 adminSettingsRouteLabel:(view,subview)=>view+'/'+subview,
 ttsMode:()=> 'online',
 navigateAdmin:(view,subview)=>{context.lastRoute=[view,subview]},
 adminDefaultSubview:()=> 'general',
 renderClassicSidebar:()=>{context.rerendered=true}
};
vm.createContext(context);
function excerpt(from,to){
 const start=source.indexOf(from),end=source.indexOf(to,start);
 assert(start>=0&&end>start,'Missing '+from);
 vm.runInContext(source.slice(start,end),context);
}
excerpt('let classicFavoritesExpanded=false;','// Explicitly collapsed nested sections');
excerpt('function classicSidebarLink(','// The installed NG version');
excerpt('// The sidebar is a second view of the same server-side favorites as Start.','function renderClassicSidebar(');
vm.runInContext('adminDashboardFavorites=["box/theme","providers/spotify","box/theme","system/terminal","tts/voices","../../evil","box/general","parental"]',context);
assert.deepEqual(Array.from(vm.runInContext('classicFavoriteRoutes().map(route=>route.view+"/"+route.subview)',context)),
 ['box/theme','providers/spotify','box/general','parental/'],'Keep order, filter duplicates, hidden, unavailable and unsafe routes');
vm.runInContext('classicFavoritesExpanded=true',context);
const root=new Element();
context.renderRoot=root;
vm.runInContext("renderClassicFavorites(renderRoot,'box','theme')",context);
assert.equal(root.children.length,1,'One independent favorites group');
const section=root.children[0],heading=section.children[0],list=section.children[1];
assert.equal(heading.attributes['aria-expanded'],'true');
assert.equal(heading.attributes['aria-controls'],'classic-favorites-list');
assert.equal(heading.children[2].textContent,'4');
assert.equal(list.id,'classic-favorites-list');
assert.equal(list.children.length,5,'Four flat favorites and an add action');
assert.equal(list.children[0].children[0].attributes['aria-current'],'page','Current page highlighted');
assert(!list.children.some(el=>el.className==='classic-sidebar-subtree'),'No nested favorites');
list.children[4].onclick();
assert.deepEqual(context.lastRoute,['quick','']);
heading.onclick();
assert.equal(store['mupibox-admin-favorites-expanded'],'0','Expansion persists per session');
assert.equal(context.rerendered,true);
vm.runInContext('adminDashboardFavorites=[];classicFavoritesExpanded=true',context);
const emptyRoot=new Element();context.emptyRoot=emptyRoot;
vm.runInContext("renderClassicFavorites(emptyRoot,'quick','')",context);
assert.equal(emptyRoot.children[0].children[1].children[0].tagName,'p');
assert(css.includes('max-height:min(300px,38vh)')&&css.includes('overflow-y:auto'),'Long lists must be locally scrollable');
assert(settings.includes("request('/api/admin/dashboard/favorites'"),'Reuse persisted favorites API');
assert(settings.includes("renderClassicSidebar(route.view,route.subview)"),'Refresh sidebar when favorites change');
for(const loc of ['de','en','fr','es','it','nl','sv']){
 const translations=JSON.parse(fs.readFileSync(path.join(base,'locales',loc+'.json'),'utf8'));
 for(const key of ['admin_sidebar_favorites','admin_sidebar_favorites_add','admin_sidebar_favorites_empty'])
  assert(translations[key],loc+': '+key);
}
console.log('Sidebar favorites: flat, ordered, filtered, accessible, bounded, persisted and synchronized OK');