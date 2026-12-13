'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.resolve(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const svg=fs.readFileSync(path.join(root,'icons/providers/random-playback.svg'),'utf8');
const png=fs.readFileSync(path.join(root,'icons/providers/random-playback.png'));
for(const key of ['random_playback_enabled','random_playback_title','random_playback_sources'])
 assert(html.includes(key),'missing admin config: '+key);
assert(js.includes("{id:'random-playback',label:'random_playback_title'"));
assert(js.includes("case 'random-playback': next.services="));
assert(js.includes("'random-playback': return !!state?.services?.random_playback?.enabled"));
assert(js.includes("{provider:'random-playback',iconSrc:'/admin/icons/providers/random-playback.svg'"));
assert(png.subarray(0,8).equals(Buffer.from('89504e470d0a1a0a','hex')),'PNG cover required for Qt');
assert(svg.includes('viewBox="0 0 512 512"'));
const expected=['local-library','nas-library','spotify','radio','podcast','ard-sounds','audible','jellyfin','music-assistant'];
for(const name of expected)assert(html.includes('data-random-provider="'+name+'"'),'missing source '+name);
for(const ignored of ['gallery','games','coloring-book','piano'])
 assert(!html.includes('data-random-provider="'+ignored+'"'),'app must not be selectable: '+ignored);
for(const lang of ['de','en','fr','es','it','nl','sv']){
 const messages=JSON.parse(fs.readFileSync(path.join(root,'locales',lang+'.json')));
 for(const key of ['random_playback_title','random_playback_description','random_playback_enable','random_playback_sources','random_playback_hint'])
  assert(messages[key],`${lang}: missing ${key}`);
}
console.log('Surprise Play: provider list, admin/save wiring, seven locales, vector icon and PNG cover OK');

// Regression: the media wizard used to display the Surprise Play source but
// never populated selectedPicked, leaving "Add media source" disabled.
(async()=>{
 const ctx={
  details:{hidden:true,children:[],replaceChildren(){this.children=[]},append(...items){this.children.push(...items)}},
  selectedPicked:null,selectedProvider:'random-playback',
  sectionTitle:(title,hint)=>({title,hint}),
  setPicked:picked=>{ctx.selectedPicked=picked;ctx.addEnabled=!!picked},
  setCreateEnabled:()=>{},
  t:(_key,fallback)=>fallback,
  navigation:{categories:[{id:'cat',rows:[],labels:{de:'Hörspiele'},sort_mode:'manual'}]},
  providerCatalog:{'random-playback':{types:[]}},
  providerEnabledForContent:provider=>provider==='random-playback',
  activeContentLanguage:()=> 'de', idCounter:0,
  saveNavigationPending:async()=>{ctx.savedCount=(ctx.savedCount||0)+1;return true},
  expandedCategories:new WeakSet(),expandedMedia:new WeakSet(),
  renderNavigation:()=>{},refreshContentStorage:async()=>{},closeMediaWizard:()=>{ctx.closed=true},
  message:()=>{},requestAnimationFrame:()=>{},document:{querySelector:()=>null}
 };
 vm.createContext(ctx);
 const start=js.indexOf('const renderProviderDetails=async provider=>{');
 const end=js.indexOf(' categorySelect.addEventListener(',start);
 assert(start>=0&&end>start,'media wizard provider details must exist');
 vm.runInContext(js.slice(start,end),ctx);
 await vm.runInContext("renderProviderDetails('random-playback')",ctx);
 assert(ctx.addEnabled,'the wizard must enable Add media source without extra selection');
 assert.equal(ctx.selectedPicked.name,'Zufallswiedergabe');
 assert.equal(ctx.selectedPicked.source_ref,'');
 assert.equal(ctx.details.children.length,1,'show a short explanation instead of an empty detail box');
 const createStart=js.indexOf('async function createMediaFromWizard(provider,categoryID,picked=null,');
 const createEnd=js.indexOf('async function openAddMediaWizard(',createStart);
 assert(createStart>=0&&createEnd>createStart);
 vm.runInContext(js.slice(createStart,createEnd),ctx);
 await vm.runInContext("createMediaFromWizard('random-playback','cat',selectedPicked)",ctx);
 assert.equal(ctx.savedCount,1,'wizard must persist the navigation');
 const row=ctx.navigation.categories[0].rows[0];
 assert.equal(row.provider,'random-playback');
 assert.equal(row.labels.de,'Zufallswiedergabe');
 assert.equal(row.source_type,'');
 assert.equal(row.source_ref,'');
 assert.equal(row.collection,false);
 assert(ctx.closed,'wizard must close on successful save');
 console.log('Surprise Play wizard: immediate selection, enabled save and persisted category row OK');
})().catch(err=>{console.error(err);process.exitCode=1});
