'use strict';
// Browser-independent integration check of the Catalog UI: real rendering,
// install confirmation and request payload, without a browser login.
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const ROOT=path.resolve(__dirname,'../static/admin');
class FakeElement{
 constructor(tag='div',id=''){
  this.tagName=tag.toUpperCase();this.id=id;this.children=[];this.listeners={};
  this.textContent='';this.disabled=false;this.className='';this.value='';this.files=[];this.attributes={};
  const classes=new Set();
  this.classList={add:x=>classes.add(x),toggle:(x,on)=>on?classes.add(x):classes.delete(x),contains:x=>classes.has(x)};
 }
 append(...children){this.children.push(...children)}
 replaceChildren(...children){this.children=children}
 close(){}
 showModal(){}
 remove(){}
 setAttribute(name,value){this.attributes[name]=String(value)}
 addEventListener(event,cb){this.listeners[event]=cb}
 click(){return this.listeners.click?.()}
}
function traverse(e,predicate){
 if(predicate(e))return e;
 for(const child of e.children||[]){const found=traverse(child,predicate);if(found)return found}
 return null;
}
function setup(initialInstalled=[],catalogOffline=false,withPrerequisites=false,likesOffline=false){
 const elements=Object.fromEntries(['plugin-apps-category-tiles','plugin-apps-search','plugin-apps-view','plugin-apps-update-all','plugin-apps-catalog','plugin-apps-status','plugin-apps-catalog-status','plugin-apps-refresh','plugin-apps-sort','plugin-apps-install','plugin-apps-upload','plugin-apps-prerequisites-status','plugin-apps-install-webengine','plugin-apps-repair-camera','plugin-apps-rating-erase'].map(id=>[id,new FakeElement('div',id)]));
 const handlers={};
 const themes={catalog:[],installed:[]};
 const integrations={value:{}};
 const body=new FakeElement('body');
 const job={value:null};
 const requests=[];
 const fail={install:false,enabled:false,remove:false};
 const published=[{id:'community.tictactoe',name:'Tic Tac Toe',version:'0.1.0',author:'MuPiBox Community',description:'Two players',category:'games',permissions:['storage','controller'],sha256:'a'.repeat(64)},{id:'official.klang-memory',name:'Klang-Memory',version:'0.1.0',author:'MuPiBox Team',description:'Sound game',category:'games',permissions:['storage','controller','audio'],sha256:'b'.repeat(64)}];
 const local=[...initialInstalled];
 const likes={};const counts={};
 const grants=Object.fromEntries(local.map(app=>[app.id,Object.fromEntries((app.permissions||[]).map(p=>[p,true]))]));
 const doc={
  body,
  documentElement:{lang:'de'},
  getElementById:id=>elements[id]||null,
  createElement:tag=>new FakeElement(tag),
  createTextNode:text=>({textContent:text,children:[]}),
  addEventListener:(type,fn)=>handlers[type]=fn
 };
 const routes=[];
 const window={
  addEventListener:(type,fn)=>handlers[type]=fn,
  confirm:()=>true,open:()=>{},location:{href:''}
 };
 const fetch=async(url,options)=>{
  requests.push({url,options});
  if(url==='/api/admin/plugin-apps/prerequisites' && withPrerequisites) return {
   ok:true,status:200,json:async()=>({webengine:{installed:false,package:'qml6-module-qtwebengine',install_state:'inactive'},camera:{devices:[{id:'video0',name:'Test webcam',accessible:false}],ffmpeg_installed:true,service_user:'mupibox',configured_video_group:false,active_video_group:false,repair_state:'inactive'}})
  };
  if(url==='/api/admin/plugin-apps/prerequisites/webengine/install' || url==='/api/admin/plugin-apps/prerequisites/camera/permissions')
   return{ok:true,status:202,json:async()=>({started:true})};
  if(url==='/api/admin/integrations')return{ok:true,status:200,json:async()=>({integrations:integrations.value})};
  if(url.startsWith('/api/admin/integrations/'))return{ok:true,status:200,json:async()=>({})};
  if(url==='/api/admin/plugin-apps/updates/job')return{ok:true,status:200,json:async()=>({job:job.value})};
  if(url==='/api/admin/plugin-apps')return{ok:true,status:200,json:async()=>({apps:local})};
  if(/\/api\/admin\/plugin-apps\/[^/]+\/enabled$/.test(url)){
   if(fail.enabled)return{ok:false,status:500,json:async()=>({error:'toggle failed'})};
   const app=local.find(a=>a.id===decodeURIComponent(url.split('/')[4]));
   assert.ok(app);assert.equal(options.method,'PUT');
   app.enabled=!!JSON.parse(options.body).enabled;
   return{ok:true,status:200,json:async()=>app};
  }
  if(/^\/api\/admin\/plugin-apps\/[^/]+$/.test(url)&&options?.method==='DELETE'){
   if(fail.remove)return{ok:false,status:500,json:async()=>({error:'remove failed'})};
   const index=local.findIndex(a=>a.id===decodeURIComponent(url.split('/')[4]));
   assert.notEqual(index,-1);local.splice(index,1);
   return{ok:true,status:204,json:async()=>({})};
  }
  if(url.endsWith('/permissions') && url.startsWith('/api/admin/plugin-apps/')){
   const id=decodeURIComponent(url.split('/')[4]);
   if(!grants[id])return{ok:false,status:403,json:async()=>({error:'missing app'})};
   if(options?.method==='PUT'){
    const input=JSON.parse(options.body);
    grants[id][input.permission]=input.enabled;
   }
   return{ok:true,status:200,json:async()=>({permissions:{...grants[id]}})};
  }
  if(url.endsWith('/admin-settings')){
    const id=decodeURIComponent(url.split('/')[4]);
    assert.ok(local.some(app=>app.id===id),'uninstalled app config was requested');
    if(options?.method==='PUT'){
      const data=JSON.parse(options.body);
      assert.equal(data.expectedRevision,'a'.repeat(64));
      assert.deepEqual(data.value,{autoplay:false,language:'de'});
      return{ok:true,status:200,json:async()=>({revision:'b'.repeat(64)})};
    }
    return{ok:true,status:200,json:async()=>({value:{language:'de',autoplay:false},revision:'a'.repeat(64)})};
  }
  if(url==='/api/admin/plugin-apps/catalog/ratings'){
   if(likesOffline)return{ok:false,status:503,json:async()=>({error:'ratings read unavailable'})};
   return{ok:true,status:200,json:async()=>({likes:{...likes},counts:{...counts}})};
  }
  if(url==='/api/admin/plugin-apps/catalog/ratings/erase'){
   assert.equal(JSON.parse(options.body).confirm_delete,true);
   for(const id of Object.keys(likes))delete likes[id];
   for(const id of Object.keys(counts))delete counts[id];
   return{ok:true,status:200,json:async()=>({likes:{}})};
  }
  if(url.includes('/catalog/')&&url.endsWith('/rating')){
   const id=decodeURIComponent(url.split('/')[5]);
   assert.equal(options.method,'POST');
   assert.equal(JSON.parse(options.body).accept_processing,true);
   if(JSON.parse(options.body).liked){likes[id]=true;counts[id]=1;}else{delete likes[id];counts[id]=0;}
   return{ok:true,status:200,json:async()=>({likes:{...likes},liked:!!likes[id],count:counts[id],app_id:id})};
  }
  if(url==='/api/admin/plugin-apps/catalog'||url==='/api/admin/plugin-apps/catalog?fresh=1'){
   if(catalogOffline)return{ok:false,status:502,json:async()=>({error:'offline'})};
   return{ok:true,status:200,json:async()=>({schema:1,apps:published})};
  }
  if(url.startsWith('/api/admin/community-plugin-catalog/')&&url.endsWith('/details')){
   const id=decodeURIComponent(url.split('/')[4]);
   const app=published.find(a=>a.id===id);
   if(!app)return{ok:false,status:404,json:async()=>({error:'unknown catalog app'})};
   return{ok:true,status:200,json:async()=>({...app,permissionReasons:{storage:'Speichert Spielstände'},admin:null})};
  }
  if(url.includes('/catalog/')&&url.endsWith('/install')){
   if(fail.install===true||fail.install===decodeURIComponent(url.split('/')[5]))return{ok:false,status:503,json:async()=>({error:'installation failed'})};
   const input=JSON.parse(options.body);
   const app=published.find(e=>e.id===decodeURIComponent(url.split('/')[5]));
   assert.ok(app);
   assert.equal(input.sha256,app.sha256);
   assert.equal(input.version,app.version);
   assert.deepEqual(Array.from(input.approved_permissions),Array.from(app.permissions));
   const newApp={...app,enabled:true,runtime:'web'};
   const idx=local.findIndex(x=>x.id===app.id);
   if(idx>=0)local[idx]={...newApp,enabled:local[idx].enabled};else local.push(newApp);
   return{ok:true,status:201,json:async()=>newApp};
  }
  return{ok:false,status:404,json:async()=>({error:'unexpected route'})};
 };
 window.mupiStore=require('../static/admin/store-model.js');
 window.mupiThemes={choose:id=>routes.push(['choose',id]),load:async()=>({catalog:[...themes.catalog],installed:[...themes.installed]}),
  install:async pack=>themes.installed.push({id:pack.id,name:pack.name,version:pack.version})};
 window.setTimeout=()=>0;
 const de=JSON.parse(fs.readFileSync(path.join(ROOT,'locales','de.json'),'utf8'));
 const code=fs.readFileSync(path.join(ROOT,'plugin-apps.js'),'utf8');
 vm.runInNewContext(code,{window,t:(key,fallback)=>de[key]||fallback||key,navigateAdmin:(...route)=>routes.push(route),document:doc,navigator:{language:'de'},location:{hash:'#providers/plugins'},fetch,FormData:class {},console,encodeURIComponent,setTimeout:()=>0},{filename:'plugin-apps.js'});
 const init=handlers.DOMContentLoaded;
 handlers.DOMContentLoaded=()=>{init();handlers['mupibox-admin-route']({detail:{view:'providers',subview:'plugins'}})};
 return{integrations,body,themes,job,routes,elements,handlers,requests,local,published,likes,counts,window,fail};
}
const flush=()=>new Promise(done=>setTimeout(done,30));
const named=(ctx,name)=>ctx.elements['plugin-apps-catalog'].children.find(c=>c.children[1]?.children[0]?.textContent===name);
const primary=card=>traverse(card,e=>e.tagName==='BUTTON'&&String(e.className).includes('store-primary'));
const chip=(ctx,label)=>ctx.elements['plugin-apps-category-tiles'].children.find(e=>e.textContent===label);
const stateOf=card=>traverse(card,e=>e.className==='store-state');

test('the card installs in place; the switch appears in the details of an installed app',async()=>{
 const ctx=setup();
 ctx.handlers.DOMContentLoaded();await flush();
 assert.equal(ctx.elements['plugin-apps-catalog'].children.length,2);
 const first=named(ctx,'Tic Tac Toe');
 assert.equal(primary(first).textContent,'Installieren');
 assert.equal(traverse(first,e=>e.attributes?.role==='switch'),null);
 assert.equal(traverse(first,e=>e.className==='plugin-app-installed-settings'),null);
 await primary(first).click();await flush();
 assert.equal(ctx.local.length,1);
 assert.equal(ctx.local[0].id,'community.tictactoe');
 assert.equal(ctx.local[0].enabled,true);
 const inspected=ctx.requests.findIndex(r=>r.url.endsWith('/details'));
 const installed=ctx.requests.findIndex(r=>r.url.endsWith('/install'));
 assert.ok(inspected>=0 && installed>inspected,'package permission review must precede install');
 assert.equal(ctx.elements['plugin-apps-catalog'].children.length,2,'installed app is rendered only once');
 const card=named(ctx,'Tic Tac Toe');
 assert.equal(primary(card).textContent,'Öffnen');
 assert.equal(stateOf(card).textContent,'Aktiv');
 assert.equal(traverse(card,e=>e.attributes?.role==='switch').checked,true);
 assert.ok(traverse(card,e=>e.className==='plugin-app-installed-settings'));
 assert.ok(traverse(card,e=>e.tagName==='SUMMARY'&&e.textContent.includes('Weitere Einstellungen')));
 assert.ok(!ctx.requests.some(r=>r.url==='/api/admin/plugin-apps/install'),'manual endpoint should not be used by catalog');
});

test('global counts, consented rating and online vote sorting',async()=>{
 const ctx=setup();
 ctx.handlers.DOMContentLoaded();
 await flush();
 const catalog=ctx.elements['plugin-apps-catalog'];
 const names=()=>catalog.children.map(c=>c.children[1].children[0].textContent);
 assert.deepEqual(names(),['Klang-Memory','Tic Tac Toe']);
 const card=catalog.children[1];
 const like=traverse(card,e=>e.tagName==='BUTTON'&&e.textContent.startsWith('👍'));
 assert.equal(like.textContent,'👍 0');
 const icon=traverse(card,e=>e.tagName==='IMG');
 assert.equal(icon.src,'/admin/icons/community-apps/community.tictactoe.webp');

 await like.click();
 assert.equal(ctx.likes['community.tictactoe'],true);
 // The most liked app comes first without choosing anything.
 assert.deepEqual(names(),['Tic Tac Toe','Klang-Memory']);
 const voted=traverse(catalog.children[0],e=>e.tagName==='BUTTON'&&e.textContent.startsWith('👍'));
 assert.equal(voted.attributes['aria-pressed'],'true');
 assert.equal(voted.textContent,'👍 1');
 await voted.click();
 assert.deepEqual(names(),['Klang-Memory','Tic Tac Toe']);
 assert.equal(ctx.likes['community.tictactoe'],undefined);
 assert.ok(ctx.requests.some(r=>r.url==='/api/admin/plugin-apps/catalog/community.tictactoe/rating'&&r.options.method==='POST'));
});

test('category filter, category sort and localized category labels',async()=>{
 const ctx=setup();
 ctx.published[0].category='creative';
 ctx.published[1].category='learning';
 ctx.published.push({id:'community.mupi-chess',name:'Schach',version:'0.1.0',author:'MuPiBox Community',description:'Chess',category:'games',permissions:[],sha256:'c'.repeat(64)});
 ctx.handlers.DOMContentLoaded();
 await flush();
 const catalog=ctx.elements['plugin-apps-catalog'];
 const names=()=>catalog.children.map(c=>c.children[1].children[0].textContent);
 assert.deepEqual(names(),['Klang-Memory','Schach','Tic Tac Toe'],'no votes: by name');
 const filter={listeners:{change:({target:{value}})=>chip(ctx,{learning:'Lernen',games:'Spiele',all:'Alle',tools:'Werkzeuge',other:'Sonstiges',creative:'Kreativ'}[value]).click()}};
 filter.listeners.change({target:{value:'learning'}});
 assert.deepEqual(names(),['Klang-Memory']);
 const label=traverse(catalog.children[0],e=>e.className==='plugin-catalog-category');
 assert.equal(label.textContent,'Lernen');
 filter.listeners.change({target:{value:'games'}});
 assert.deepEqual(names(),['Schach']);
 filter.listeners.change({target:{value:'all'}});
 ctx.elements['plugin-apps-sort'].listeners.change({target:{value:'category'}});
 assert.deepEqual(names(),['Schach','Klang-Memory','Tic Tac Toe']);
 ctx.published.push({id:'community.funny-mupi',name:'Funny MuPi',version:'0.1.0',author:'MuPiBox Community',description:'Witze',category:'other',permissions:[],sha256:'d'.repeat(64)});
 ctx.published.push({id:'official.utility',name:'Tool',version:'0.1.0',author:'MuPiBox Community',description:'Tool',category:'tools',permissions:[],sha256:'e'.repeat(64)});
 ctx.elements['plugin-apps-search'].listeners.input({target:{value:''}});
 filter.listeners.change({target:{value:'tools'}});
 assert.deepEqual(names(),['Tool'],'tools filter includes official utility apps');
 filter.listeners.change({target:{value:'other'}});
 assert.deepEqual(names(),['Funny MuPi'],'other filter includes Funny MuPi');
 const icon=traverse(catalog.children[0],e=>e.tagName==='IMG');
 assert.equal(icon.src,'/admin/icons/community-apps/community.funny-mupi.webp');
 filter.listeners.change({target:{value:'creative'}});
 assert.deepEqual(names(),['Tic Tac Toe']);
});

test('the cover of an app opens its pictures, with the action of the card',async()=>{
 const sum='0123456789abcdef',ctx=setup([],false,false,false);
 ctx.published[0].previews=[sum,sum];
 const opened=[];
 ctx.window.mupiThemePreview={appPictures:app=>app.previews||[],openApp:(...args)=>opened.push(args)};
 ctx.handlers.DOMContentLoaded();await flush();
 const catalog=ctx.elements['plugin-apps-catalog'];
 const cover=i=>catalog.children[i].children[0];
 assert.equal(cover(0).tagName,'BUTTON');
 assert.equal(cover(0).attributes['data-pictures'],undefined,'nothing to count without pictures');
 assert.equal(cover(1).attributes['data-pictures'],'2');
 assert.ok(cover(1).attributes['aria-label'].includes('Tic Tac Toe'));
 cover(1).click();
 const [app,covers,actions]=opened[0];
 assert.equal(app.id,'community.tictactoe');
 assert.ok(covers.includes('/admin/icons/community-apps/community.tictactoe.webp'));
 assert.equal(actions.length,1);
 assert.equal(actions[0].label,'Installieren');
 assert.equal(actions[0].primary,true);
});

test('likes are the initial catalog sort and latest updated remains selectable',async()=>{
 const html=fs.readFileSync(path.join(ROOT,'index.html'),'utf8');
 assert.match(html,/<option value="likes" selected data-i18n="plugins_catalog_sort_likes">/);
 const ctx=setup();
 ctx.published[0].updatedAt='2026-11-18T08:00:00Z'; // Tic Tac Toe
 ctx.published[1].updatedAt='2026-11-12T08:00:00Z'; // Klang-Memory
 ctx.handlers.DOMContentLoaded();
 await flush();
 const names=()=>ctx.elements['plugin-apps-catalog'].children.map(c=>c.children[1].children[0].textContent);
 assert.deepEqual(names(),['Klang-Memory','Tic Tac Toe'],'Without votes the names decide');
 ctx.elements['plugin-apps-sort'].listeners.change({target:{value:'updated'}});
 assert.deepEqual(names(),['Tic Tac Toe','Klang-Memory']);
 ctx.elements['plugin-apps-sort'].listeners.change({target:{value:'name'}});
 assert.deepEqual(names(),['Klang-Memory','Tic Tac Toe'],'Name sorting must remain selectable');
});

test('status sorts updates, installed, uninstalled; published and updated dates sort without displaying dates',async()=>{
 const installed=[
  {id:'community.tictactoe',name:'Tic Tac Toe',version:'0.0.9',runtime:'web',enabled:true},
  {id:'official.klang-memory',name:'Klang-Memory',version:'0.1.0',runtime:'web',enabled:true}
 ];
 const ctx=setup(installed);
 ctx.published[0].publishedAt='2026-11-01T10:00:00Z';
 ctx.published[0].updatedAt='2026-11-17T10:00:00Z';
 ctx.published[1].publishedAt='2026-11-02T10:00:00Z';
 ctx.published[1].updatedAt='2026-11-17T12:00:00Z';
 ctx.published.push({id:'community.mupi-klavier',name:'Alpha',version:'0.1.0',author:'MuPiBox Community',description:'Learn',category:'learning',permissions:[],sha256:'c'.repeat(64),publishedAt:'2026-11-12T10:00:00Z',updatedAt:'2026-11-12T10:00:00Z'});
 ctx.handlers.DOMContentLoaded();
 await flush();
 const host=ctx.elements['plugin-apps-catalog'];
 const names=()=>host.children.map(c=>c.children[1].children[0].textContent);
 const sort=option=>ctx.elements['plugin-apps-sort'].listeners.change({target:{value:option}});
 sort('status');
 assert.deepEqual(names(),['Tic Tac Toe','Klang-Memory','Alpha']);
 sort('published');
 assert.deepEqual(names(),['Alpha','Klang-Memory','Tic Tac Toe']);
 sort('updated');
 assert.deepEqual(names(),['Klang-Memory','Tic Tac Toe','Alpha']);
 assert.ok(!host.children.some(c=>JSON.stringify(c).includes('2026-11-')));
});

test('offline catalog leaves locally installed apps manageable',async()=>{
 const ctx=setup([{id:'community.tictactoe',name:'Tic Tac Toe',version:'0.1.0',runtime:'web',enabled:true}],true);
 ctx.handlers.DOMContentLoaded();
 await flush();
 assert.equal(ctx.elements['plugin-apps-catalog'].children.length,1);
 assert.ok(traverse(ctx.elements['plugin-apps-catalog'].children[0],e=>e.className==='plugin-app-installed-settings'));
 assert.match(ctx.elements['plugin-apps-catalog-status'].textContent,/Katalog nicht erreichbar/);
});
test('catalog view has all seven locales and developer upload remains collapsed',()=>{
 const html=fs.readFileSync(path.join(ROOT,'index.html'),'utf8');
 assert.match(html,/<details class="plugin-developer-upload" id="plugin-apps-developer" data-admin-no-dirty>/);
 assert.match(html,/id="plugin-apps-upload"/);
 assert.match(html,/id="plugin-apps-catalog"/);
 assert.match(html,/id="plugin-apps-catalog-status"/);
 assert.ok(!html.includes('id="plugin-apps-list"'),'no second installed-app list');
 assert.ok(!html.includes('id="plugin-apps-installed-heading"'));
 assert.ok(!html.includes('<details class="plugin-developer-upload" id="plugin-apps-developer" open'));
 const keys=['plugins_catalog_heading','plugins_catalog_refresh','plugins_catalog_intro','plugins_installed_heading','plugins_developer_heading','plugins_developer_hint','plugins_catalog_sort_status','plugins_catalog_sort_published','plugins_catalog_sort_updated','plugins_catalog_sort_category','plugins_catalog_category_filter','plugins_catalog_category_all','plugins_catalog_category_games','plugins_catalog_category_learning','plugins_catalog_category_creative','plugins_catalog_category_tools','plugins_catalog_category_other'];
 for(const lang of ['de','en','es','fr','it','nl','sv']){
  const locale=JSON.parse(fs.readFileSync(path.join(ROOT,'locales',lang+'.json'),'utf8'));
  for(const key of keys)assert.ok(locale[key],lang+' missing '+key);
 }
});

test('webcam prerequisite UI names missing dependencies and requires explicit repair clicks',async()=>{
 const ctx=setup([{id:'official.webcam-preview',name:'Webcam-Vorschau',version:'0.1.0',runtime:'web',enabled:true,permissions:['camera']}],false,true);
 ctx.handlers.DOMContentLoaded();
 await flush();
 const status=ctx.elements['plugin-apps-prerequisites-status'];
 assert.ok(status.children.some(e=>e.textContent.includes('Qt6 WebEngine')));
 assert.ok(status.children.some(e=>e.textContent.includes('video0')));
 const card=ctx.elements['plugin-apps-catalog'].children.find(c=>c.children[1]?.children[0]?.textContent==='Webcam-Vorschau');
 assert.ok(traverse(card,e=>e.textContent.includes('Kamera: Zugriff verweigert')));
 assert.equal(ctx.elements['plugin-apps-install-webengine'].hidden,false);
 assert.equal(ctx.elements['plugin-apps-repair-camera'].hidden,false);
 assert.ok(!ctx.requests.some(r=>r.url.endsWith('/webengine/install')||r.url.endsWith('/camera/permissions')),'repairs started without consent');
 await ctx.elements['plugin-apps-install-webengine'].click();
 await ctx.elements['plugin-apps-repair-camera'].click();
 assert.ok(ctx.requests.some(r=>r.url==='/api/admin/plugin-apps/prerequisites/webengine/install'&&r.options.method==='POST'));
 assert.ok(ctx.requests.some(r=>r.url==='/api/admin/plugin-apps/prerequisites/camera/permissions'&&r.options.method==='POST'));
});
test('manual uses a fixed corner book icon without changing card actions or no-README layout',async()=>{
 const ctx=setup([{id:'community.tictactoe',name:'Tic Tac Toe',version:'0.1.0',runtime:'web',enabled:true}]);
 ctx.published.push({id:'community.unknown',name:'No Manual',version:'0.1.0',category:'other',permissions:[],sha256:'d'.repeat(64)});
 ctx.handlers.DOMContentLoaded();
 await flush();
 const catalog=ctx.elements['plugin-apps-catalog'].children;
 const documented=catalog.find(card=>card.children[1].children[0].textContent==='Tic Tac Toe');
 const undocumented=catalog.find(card=>card.children[1].children[0].textContent==='No Manual');
 const manual=traverse(documented,e=>e.className==='plugin-app-manual');
 assert.equal(manual.tagName,'A');
 assert.match(manual.innerHTML,/<svg /);
 assert.equal(manual.attributes['aria-label'],'Bedienungsanleitung öffnen');
 assert.match(manual.href,/MuPiBox-NG-Plugins\/blob\/main\/examples\/tic-tac-toe\/README\.md$/);
 assert.equal(manual.target,'_blank');
 assert.equal(manual.rel,'noopener noreferrer');
 const buttons=card=>card.children[2].children.map(e=>e.textContent.startsWith('👍')?'rating':'action');
 assert.deepEqual(buttons(documented),['action','rating'],'one main action per card, the rating next to it');
 assert.equal(traverse(undocumented,e=>e.className==='plugin-app-manual'),null);
 assert.deepEqual(buttons(undocumented),['action','rating']);
 assert.ok(traverse(documented,e=>e.className==='plugin-app-installed-settings'));
 assert.equal(traverse(documented,e=>e.className==='plugin-app-manual').tagName,'A');
 assert.equal(ctx.elements['plugin-apps-catalog'].children.length,3,'each app appears only once');
 const css=fs.readFileSync(path.join(ROOT,'admin.css'),'utf8');
 assert.match(css,/\.plugin-app-card\{position:relative;/);
 assert.match(css,/\.plugin-app-manual\{position:absolute;/);
 assert.match(css,/padding:14px 54px 14px 14px/);
});
test('Lost Notes links to its illustrated guide in the catalog and on the installed card',async()=>{
 const notes={id:'official.mupi-lost-notes',name:'MuPi und die verlorenen Noten',version:'0.1.0-alpha.10',
  category:'games',runtime:'qtquick',enabled:true,permissions:['controller','audio','storage'],sha256:'c'.repeat(64)};
 for(const {installed,offline} of [
  {installed:false,offline:false},{installed:true,offline:false},{installed:true,offline:true}
 ]){
  const ctx=setup(installed?[notes]:[],offline);
  ctx.published.push(notes);
  ctx.handlers.DOMContentLoaded();
  await flush();
  const card=ctx.elements['plugin-apps-catalog'].children.find(card=>card.children[1].children[0].textContent===notes.name);
  assert.ok(card,'Lost Notes card is visible');
  const manual=traverse(card,e=>e.className==='plugin-app-manual');
  assert.equal(manual?.href,'https://github.com/splitti/MuPiBox-NG-Plugins/blob/main/examples/lost-notes/README.md');
  assert.equal(manual.attributes['aria-label'],'Bedienungsanleitung öffnen');
 }
});
test('failed likes load does not display misleading zero votes',async()=>{
 const ctx=setup([],false,false,true);
 ctx.handlers.DOMContentLoaded();
 await flush();
 const catalog=ctx.elements['plugin-apps-catalog'];
 const like=traverse(catalog.children[0],e=>e.tagName==='BUTTON'&&e.textContent.startsWith('👍'));
 assert.equal(like.textContent,'👍 –');
 assert.equal(like.disabled,true);
 assert.ok(ctx.elements['plugin-apps-catalog-status'].textContent.includes('ratings read unavailable'));
});

test('global counts come from the server, not from the local selected state',async()=>{
 const ctx=setup();
 ctx.counts['official.klang-memory']=17;ctx.counts['community.tictactoe']=4;
 ctx.handlers.DOMContentLoaded();await flush();
 const catalog=ctx.elements['plugin-apps-catalog'];
 assert.equal(traverse(catalog.children[0],e=>e.tagName==='BUTTON'&&e.textContent.startsWith('👍')).textContent,'👍 17');
 assert.equal(traverse(catalog.children[1],e=>e.tagName==='BUTTON'&&e.textContent.startsWith('👍')).textContent,'👍 4');
});
test('delete action erases server votes and the selected state',async()=>{
 const ctx=setup();ctx.handlers.DOMContentLoaded();await flush();
 const like=traverse(ctx.elements['plugin-apps-catalog'].children[1],e=>e.tagName==='BUTTON'&&e.textContent.startsWith('👍'));
 await like.click();assert.equal(ctx.likes['community.tictactoe'],true);
 await ctx.elements['plugin-apps-rating-erase'].click();await flush();
 assert.equal(ctx.likes['community.tictactoe'],undefined);
 assert.ok(ctx.requests.some(r=>r.url==='/api/admin/plugin-apps/catalog/ratings/erase'&&r.options.method==='POST'));
});

test('native Qt Quick scene installs without browser preview or WebEngine prerequisite',async()=>{
 const ctx=setup([{id:'community.native-demo',name:'Native Demo',version:'0.1.0',
   runtime:'qtquick-scene',enabled:true,permissions:[]}],false,true);
 ctx.handlers.DOMContentLoaded();
 await flush();
 const card=named(ctx,'Native Demo');
 assert.ok(!traverse(card,e=>e.textContent.includes('Touch-Start: Qt6 WebEngine fehlt')));
 assert.equal(primary(card),null,'nothing to open in the browser');
 assert.equal(stateOf(card).textContent,'Aktiv · nur am Touchdisplay');
 assert.equal(traverse(card,e=>e.tagName==='BUTTON'&&e.textContent==='Starten'),null);
});


test('protected Community App admin settings editor requires explicit load and optimistic-lock save',async()=>{
 const ctx=setup([{id:'community.tictactoe',name:'Tic Tac Toe',version:'0.1.0',runtime:'web',enabled:true}]);
 ctx.handlers.DOMContentLoaded(); await flush();
 const card=ctx.elements['plugin-apps-catalog'].children.find(c=>c.children[1]?.children[0]?.textContent==='Tic Tac Toe');
 const editor=traverse(card,e=>e.tagName==='DETAILS' && e.className==='plugin-app-presentation' &&
   e.children.some(child=>child.tagName==='SUMMARY' && child.textContent.includes('Weitere Einstellungen')));
 assert.ok(editor,'missing Admin settings editor in installed app card');
 assert.equal(ctx.requests.filter(r=>r.url.endsWith('/admin-settings')).length,0,'admin data fetched eagerly');
 await editor.children[0].click();
 const textarea=editor.children.find(child=>child.tagName==='TEXTAREA');
 const save=editor.children.find(child=>child.tagName==='BUTTON');
 assert.match(textarea.value,/"language": "de"/);
 assert.equal(save.disabled,false);
 await save.click();
 assert.equal(ctx.requests.filter(r=>r.url.endsWith('/admin-settings') && r.options.method==='PUT').length,1);
 assert.ok(editor.children.some(child=>child.textContent==='Einstellungen gespeichert.'));
});

test('installed app switch disables and re-enables without uninstalling or losing settings',async()=>{
 const ctx=setup([{id:'community.tictactoe',name:'Tic Tac Toe',version:'0.1.0',runtime:'web',enabled:true}]);
 ctx.handlers.DOMContentLoaded();await flush();
 const card=()=>ctx.elements['plugin-apps-catalog'].children.find(c=>c.children[1]?.children[0]?.textContent==='Tic Tac Toe');
 let toggle=traverse(card(),e=>e.tagName==='INPUT'&&e.attributes.role==='switch');
 assert.equal(toggle.checked,true);
 toggle.checked=false;await toggle.listeners.change();await flush();
 assert.equal(ctx.local.length,1);
 assert.equal(ctx.local[0].enabled,false);
 assert.ok(traverse(card(),e=>e.className==='plugin-app-installed-settings'));
 assert.equal(primary(card()).textContent,'Aktivieren');
 assert.equal(stateOf(card()).textContent,'Deaktiviert');
 toggle=traverse(card(),e=>e.tagName==='INPUT'&&e.attributes.role==='switch');
 toggle.checked=true;await toggle.listeners.change();await flush();
 assert.equal(ctx.local[0].enabled,true);
 assert.equal(ctx.local.length,1);
 assert.ok(ctx.requests.some(r=>r.url.endsWith('/enabled')&&r.options.method==='PUT'));
 assert.ok(!ctx.requests.some(r=>r.options?.method==='DELETE'));
});

test('off switch does not uninstall, explicit delete removes app from merged catalog',async()=>{
 const ctx=setup([{id:'community.tictactoe',name:'Tic Tac Toe',version:'0.1.0',runtime:'web',enabled:false}]);
 ctx.handlers.DOMContentLoaded();await flush();
 const card=ctx.elements['plugin-apps-catalog'].children[1];
 const remove=traverse(card,e=>e.tagName==='BUTTON'&&e.textContent==='Deinstallieren');
 assert.ok(remove);await remove.click();await flush();
 assert.equal(ctx.local.length,0);
 assert.equal(ctx.elements['plugin-apps-catalog'].children.length,2);
 assert.equal(traverse(ctx.elements['plugin-apps-catalog'].children[1],e=>e.className==='plugin-app-installed-settings'),null);
 assert.ok(ctx.requests.some(r=>r.options?.method==='DELETE'));
});

test('a failed installation leaves the card as it was and says why',async()=>{
 const ctx=setup();
 ctx.fail.install=true;
 ctx.handlers.DOMContentLoaded();await flush();
 await primary(named(ctx,'Tic Tac Toe')).click();await flush();
 assert.equal(ctx.local.length,0);
 assert.equal(primary(named(ctx,'Tic Tac Toe')).textContent,'Installieren');
 assert.equal(traverse(named(ctx,'Tic Tac Toe'),e=>e.className==='plugin-app-installed-settings'),null);
 assert.match(ctx.elements['plugin-apps-catalog-status'].textContent,/installation failed/);
});

test('catalog update keeps disabled app disabled',async()=>{
 const ctx=setup([{id:'community.tictactoe',name:'Tic Tac Toe',version:'0.0.9',runtime:'web',enabled:false}]);
 ctx.handlers.DOMContentLoaded();await flush();
 const card=ctx.elements['plugin-apps-catalog'].children[1];
 const update=traverse(card,e=>e.tagName==='BUTTON'&&e.textContent==='Aktualisieren');
 assert.ok(update);await update.click();await flush();
 assert.equal(ctx.local[0].version,'0.1.0');
 assert.equal(ctx.local[0].enabled,false);
 assert.ok(!ctx.requests.some(r=>r.url.endsWith('/enabled')),'server preserves disabled state without extra write');
});

test('one installed card offers app-scoped management and independently revocable permissions',async()=>{
 const app={id:'community.buecherkiste',name:'Bücherkiste',version:'1.1.0',
   runtime:'web',enabled:true,permissions:['shared-assets','audio'],
   permissionReasons:{audio:'Liest Seiten vor', 'shared-assets':'Eigener Bücherordner'},
   admin:{entry:'admin/index.html',capabilities:['files.list','files.read'],
     directories:['books']}};
 const ctx=setup([app]);
 ctx.handlers.DOMContentLoaded();await flush();
 const card=ctx.elements['plugin-apps-catalog'].children.find(e=>
   e.children[1]?.children[0]?.textContent==='Bücherkiste');
 assert.ok(card,'installed app missing from consolidated catalog');
 const button=traverse(card,e=>e.tagName==='BUTTON'&&e.textContent==='App-Verwaltung öffnen');
 assert.ok(button,'embedded app manager missing');
 await button.click();
 assert.equal(ctx.window.location.href,'/plugin-apps/admin?id=community.buecherkiste');
 const editor=traverse(card,e=>e.tagName==='DETAILS'&&
   e.children.some(x=>x.tagName==='SUMMARY'&&x.textContent==='Berechtigungen & Freigaben'));
 assert.ok(editor,'permission editor missing');
 await editor.children[0].click();
 const first=traverse(editor,e=>e.tagName==='INPUT'&&e.type==='checkbox');
 assert.ok(first);
 assert.equal(first.checked,true);
 first.checked=false;await first.listeners.change();
 const change=ctx.requests.find(x=>x.url.endsWith('/permissions')&&x.options?.method==='PUT');
 assert.ok(change);
 assert.deepEqual(JSON.parse(change.options.body),{permission:'shared-assets',enabled:false});
 assert.equal(first.checked,false);
});

test('community app settings expose scoped responsive cards and retain photo privacy defaults',async()=>{
 const app={id:'community.tictactoe',name:'Tic Tac Toe',version:'0.1.0',runtime:'web',enabled:true,
   permissions:['controller','audio','storage'],permissionReasons:{controller:'Steuert das Spiel'}};
 const ctx=setup([app]);
 ctx.handlers.DOMContentLoaded();await flush();
 const card=ctx.elements['plugin-apps-catalog'].children.find(c=>c.children[1]?.children[0]?.textContent==='Tic Tac Toe');
 const management=traverse(card,e=>e.tagName==='DETAILS'&&e.className==='plugin-app-management');
 assert.ok(management);
 const permissions=traverse(management,e=>e.attributes['data-panel']==='permissions');
 const appearance=traverse(management,e=>e.attributes['data-panel']==='appearance');
 const json=traverse(management,e=>e.attributes['data-panel']==='json');
 assert.ok(permissions&&appearance&&json);
 assert.equal(ctx.requests.filter(r=>r.url.endsWith('/permissions')).length,0,'permissions loaded eagerly');
 await permissions.children[0].click();
 const controller=traverse(permissions,e=>e.attributes['data-permission']==='controller');
 assert.ok(traverse(controller,e=>e.textContent==='Steuert das Spiel'));
 assert.ok(traverse(json,e=>e.className==='plugin-app-json-editor'));
 const gallery=traverse(appearance,e=>e.name==='galleryPhotos');
 assert.equal(gallery.disabled,true);
 assert.equal(gallery.checked,false);
 const background=traverse(appearance,e=>e.name==='background');
 assert.deepEqual(background.children.map(option=>option.value),['system','app']);
 assert.ok(traverse(appearance,e=>e.name==='showBackButton'));
 assert.ok(traverse(appearance,e=>e.name==='showSystemInfo'));
 assert.ok(traverse(appearance,e=>e.name==='fullScreen'));
});

test('custom app management is offered only for active apps with a declared entry',async()=>{
 const admin={entry:'admin/index.html',capabilities:['settings.read','settings.write']};
 const ctx=setup([
   {id:'community.admin-test',name:'Admin Test',version:'1.0.0',runtime:'web',enabled:true,admin},
   {id:'community.admin-disabled',name:'Admin Disabled',version:'1.0.0',runtime:'web',enabled:false,admin},
   {id:'community.plain-test',name:'Plain Test',version:'1.0.0',runtime:'web',enabled:true}
 ]);
 ctx.handlers.DOMContentLoaded();await flush();
 const launch=e=>e.tagName==='BUTTON'&&e.textContent==='App-Verwaltung öffnen';
 const cards=ctx.elements['plugin-apps-catalog'].children;
 for(const [name,visible] of [['Admin Test',true],['Admin Disabled',false],['Plain Test',false]]){
   const card=cards.find(c=>c.children[1]?.children[0]?.textContent===name);
   assert.ok(card,name);
   assert.equal(Boolean(traverse(card,launch)),visible,name);
 }
 const card=cards.find(c=>c.children[1]?.children[0]?.textContent==='Admin Test');
 await traverse(card,launch).click();
 assert.equal(ctx.window.location.href,'/plugin-apps/admin?id=community.admin-test');
});

test('catalog refreshes on every authenticated page entry, not on duplicate route notifications',async()=>{
 const ctx=setup();ctx.handlers.DOMContentLoaded();await flush();
 const count=()=>ctx.requests.filter(r=>r.url==='/api/admin/plugin-apps/catalog').length;
 assert.equal(count(),1);
 ctx.handlers['mupibox-admin-route']({detail:{view:'providers',subview:'plugins'}});
 await flush();assert.equal(count(),1);
 ctx.handlers['mupibox-admin-route']({detail:{view:'quick',subview:''}});
 ctx.handlers['mupibox-admin-route']({detail:{view:'providers',subview:'plugins'}});
 await flush();assert.equal(count(),2);
 ctx.handlers['mupibox-admin-logout']();
 ctx.handlers['mupibox-admin-route']({detail:{view:'providers',subview:'plugins'}});
 await flush();assert.equal(count(),3);
 // Only the button skips the copy the box keeps.
 const fresh=()=>ctx.requests.filter(r=>r.url==='/api/admin/plugin-apps/catalog?fresh=1').length;
 assert.equal(fresh(),0);
 ctx.elements['plugin-apps-refresh'].listeners.click({type:'click'});
 await flush();assert.equal(fresh(),1);
});


test('store category tiles, search and status filters compose',async()=>{
 const ctx=setup([{id:'community.tictactoe',name:'Tic Tac Toe',version:'0.0.9',runtime:'web',enabled:false,permissions:[]}]);
 ctx.published[1].storeCategory='music';
 ctx.handlers.DOMContentLoaded();await flush();
 const host=ctx.elements['plugin-apps-catalog'];
 const tiles=ctx.elements['plugin-apps-category-tiles'];
 assert.ok(tiles.children.some(e=>e.textContent==='Streaming & Medien'),'the old group music is shown with streaming');
 const search=ctx.elements['plugin-apps-search'];
 search.listeners.input({target:{value:'Two players'}});
 assert.equal(host.children.length,1);
 assert.equal(host.children[0].children[1].children[0].textContent,'Tic Tac Toe');
 search.listeners.input({target:{value:''}});
 ctx.elements['plugin-apps-view'].listeners.change({target:{value:'updates'}});
 assert.equal(host.children.length,1);
 assert.equal(host.children[0].children[1].children[0].textContent,'Tic Tac Toe');
 assert.match(ctx.elements['plugin-apps-update-all'].textContent,/\(1\)/);
 assert.equal(ctx.elements['plugin-apps-update-all'].hidden,false);
});

test('the store group declared by an installed app is used when the catalog has none',async()=>{
 const tiles=ctx=>ctx.elements['plugin-apps-category-tiles'].children.map(e=>e.textContent);
 const local={id:'community.tictactoe',name:'Tic Tac Toe',version:'0.1.0',runtime:'web',enabled:true,permissions:[]};
 const plain=setup([{...local}]);
 plain.handlers.DOMContentLoaded();await flush();
 // Empty groups are not offered (F17).
 assert.ok(!tiles(plain).includes('Werkzeuge'));
 const declared=setup([{...local,storeCategory:'information'}]);
 declared.handlers.DOMContentLoaded();await flush();
 assert.ok(tiles(declared).includes('Werkzeuge'));
 const curated=setup([{...local,storeCategory:'information'}]);
 curated.published.find(app=>app.id===local.id).storeCategory='music';
 curated.handlers.DOMContentLoaded();await flush();
 assert.ok(tiles(curated).includes('Streaming & Medien')&&!tiles(curated).includes('Werkzeuge'),'the curated catalog wins');
});

test('an app is listed under its main and further groups from the metadata file',async()=>{
 const ctx=setup([{id:'community.tictactoe',name:'Tic Tac Toe',version:'0.1.0',runtime:'web',enabled:true,permissions:[]}]);
 ctx.published.find(app=>app.id==='community.tictactoe').storeCategories=['audiobooks','learning','unknown'];
 ctx.handlers.DOMContentLoaded();await flush();
 const tiles=ctx.elements['plugin-apps-category-tiles'].children.map(e=>e.textContent);
 for(const name of ['Hörspiele','Lernen'])assert.ok(tiles.includes(name),name);
 assert.ok(!tiles.some(text=>text.includes('Streaming')));
 // The main group decides the order: audio dramas come after games.
 ctx.published.push({id:'community.mupi-chess',name:'Schach',version:'0.1.0',author:'A',description:'Chess',category:'games',permissions:[],sha256:'c'.repeat(64)});
 ctx.elements['plugin-apps-sort'].listeners.change({target:{value:'category'}});
 const names=ctx.elements['plugin-apps-catalog'].children.map(c=>c.children[1].children[0].textContent);
 assert.ok(names.indexOf('Schach')<names.indexOf('Tic Tac Toe'),names.join());
});

test('the store leaves updates to the page under System, where the box does them',async()=>{
 const ctx=setup([
  {id:'community.tictactoe',name:'Tic Tac Toe',version:'0.0.9',runtime:'web',enabled:false,permissions:[]},
  {id:'official.klang-memory',name:'Klang-Memory',version:'0.0.9',runtime:'web',enabled:true,permissions:[]}
 ]);
 ctx.handlers.DOMContentLoaded();await flush();
 const button=ctx.elements['plugin-apps-update-all'];
 assert.match(button.textContent,/^Alle aktualisieren \(2\)$/);
 await button.click();
 assert.deepEqual(ctx.routes,[['maintenance','updates']]);
 assert.ok(!ctx.requests.some(r=>r.url.endsWith('/install')));
});

test('an app for a newer release is shown but cannot be installed or updated',async()=>{
 const ctx=setup([{id:'community.tictactoe',name:'Tic Tac Toe',version:'0.0.9',runtime:'web',enabled:true,permissions:[]}]);
 Object.assign(ctx.published[0],{incompatible:true,minNg:'1.3.0',permissions:[]});
 ctx.published.push({id:'community.later',name:'Later',version:'1.0.0',category:'tools',permissions:[],incompatible:true,minNg:'1.4.0',sha256:'c'.repeat(64)});
 ctx.handlers.DOMContentLoaded();await flush();
 const cards=ctx.elements['plugin-apps-catalog'].children;
 const card=name=>cards.find(c=>c.children[1].children[0].textContent===name);
 const texts=e=>[e.textContent,...(e.children||[]).flatMap(texts)].join(' ');
 assert.match(texts(card('Later')),/Benötigt MuPiBox NG 1\.4\.0/);
 assert.equal(traverse(card('Later'),e=>e.attributes?.role==='switch'),null);
 // The installed version stays usable; only its update waits.
 assert.match(texts(card('Tic Tac Toe')),/Update benötigt MuPiBox NG 1\.3\.0/);
 assert.equal(primary(card('Tic Tac Toe')).textContent,'Öffnen');
 assert.ok(traverse(card('Tic Tac Toe'),e=>e.attributes?.role==='switch'));
 assert.equal(ctx.elements['plugin-apps-update-all'].disabled,true);
});

test('themes are offered in the store and used from there',async()=>{
 const ctx=setup();
 ctx.themes.catalog=[{id:'community.stars',name:'Sterne',version:'1.0.0',description:'Ein Theme.'}];
 ctx.handlers.DOMContentLoaded();await flush();
 chip(ctx,'Themes').click();
 assert.equal(ctx.elements['plugin-apps-catalog'].children.length,1);
 let card=named(ctx,'Sterne');
 assert.equal(traverse(card,e=>e.attributes?.role==='switch'),null);
 assert.equal(primary(card).textContent,'Installieren');
 const like=()=>traverse(named(ctx,'Sterne').children[2],e=>e.tagName==='BUTTON'&&e.textContent.startsWith('👍'));
 assert.equal(like().textContent,'👍 0','themes show their rating on the card');
 await like().click();
 assert.equal(ctx.likes['community.stars'],true);
 assert.equal(like().textContent,'👍 1');
 card=named(ctx,'Sterne');
 await primary(card).click();await flush();
 card=named(ctx,'Sterne');
 assert.equal(primary(card).textContent,'Theme verwenden');
 await primary(card).click();
 assert.deepEqual(ctx.routes,[['choose','community.stars'],['box','theme']]);
 assert.equal(ctx.elements['plugin-apps-update-all'].hidden,true,'themes are not part of update all');
});

test('a running update and an app that is not set up show their state',async()=>{
 const ctx=setup([{id:'community.tictactoe',name:'Tic Tac Toe',version:'0.0.9',runtime:'web',enabled:true,permissions:[]},
  {id:'community.light',name:'Licht',version:'1.0.0',runtime:'web',enabled:false,needs_setup:true,permissions:['wled']}]);
 ctx.job.value={state:'running',apps:[{id:'community.tictactoe',state:'running',to:'0.1.0'}]};
 ctx.handlers.DOMContentLoaded();await flush();
 assert.equal(stateOf(named(ctx,'Tic Tac Toe')).textContent,'Wird aktualisiert …');
 assert.equal(primary(named(ctx,'Tic Tac Toe')),null);
 assert.ok(chip(ctx,'Smart Home'));
 assert.equal(primary(named(ctx,'Licht')).textContent,'Einrichten');
 await primary(named(ctx,'Licht')).click();
 assert.deepEqual(ctx.routes,[['smart-home','']]);
});

test('uninstalling the only app of an integration asks about its settings; keeping is preselected',async()=>{
 const app={id:'community.light',name:'Licht',version:'1.0.0',runtime:'web',enabled:true,permissions:['wled']};
 for(const [pick,deleted] of [[null,false],['delete',true],['cancel',false]]){
  const ctx=setup([{...app}]);
  // Stored, although not complete: still asked about.
  ctx.integrations.value={wled:{installed:true,active:true,configured:false,stored:true,apps:[app.id]}};
  ctx.handlers.DOMContentLoaded();await flush();
  const clicked=traverse(named(ctx,'Licht'),e=>e.tagName==='BUTTON'&&e.textContent==='Deinstallieren').click();
  await flush();
  const dialog=ctx.body.children.at(-1);
  assert.equal(traverse(dialog,e=>e.type==='radio'&&e.checked).value,'keep');
  if(pick==='delete'){
   traverse(dialog,e=>e.value==='keep').checked=false;traverse(dialog,e=>e.value==='delete').checked=true;
  }
  traverse(dialog,e=>e.tagName==='BUTTON'&&e.textContent===(pick==='cancel'?'Abbrechen':'Deinstallieren')).click();
  await clicked;await flush();
  assert.equal(ctx.local.length,pick==='cancel'?1:0);
  assert.equal(ctx.requests.some(r=>r.url==='/api/admin/integrations/wled'&&r.options?.method==='DELETE'),deleted,String(pick));
 }
});
