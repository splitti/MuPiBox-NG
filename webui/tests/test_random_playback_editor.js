'use strict';
// The Surprise Play media tile is a launcher, not another source editor.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const source=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');

class FakeNode{
 constructor(tag){
  this.tag=tag;this.children=[];this.dataset={};this.hidden=false;this.textContent='';this.type='';this.className='';
  this.classList={classes:new Set(),toggle:(name,enabled)=>{if(enabled)this.classList.classes.add(name);else this.classList.classes.delete(name)}};
 }
 append(...nodes){this.children.push(...nodes)}
}
const ctx={
 settings:{services:{random_playback:{enabled:true,providers:['spotify','radio']}}},
 providerCatalog:{'random-playback':{label:'random_playback_title'},spotify:{label:'spotify'},radio:{label:'source_radio'}},
 t:(key,fallback)=>fallback,
 mediaWizardProviderLabel:provider=>({'random-playback':'Zufallswiedergabe',spotify:'Spotify',radio:'Webradio'})[provider]||provider,
 document:{createElement:tag=>new FakeNode(tag)},
 navigateAdmin:(view,subview)=>{ctx.route=[view,subview]},
 expandedMedia:new Set(),
 createProviderIcon:provider=>new FakeNode('icon-'+provider),
 actions:()=>new FakeNode('actions'),
 labelFor:labels=>labels?.de||'Zufallswiedergabe',
};
vm.createContext(ctx);
function runSection(start,end){
 const i=source.indexOf(start),j=source.indexOf(end,i);
 assert(i>=0&&j>i,`missing code from ${start} to ${end}`);
 vm.runInContext(source.slice(i,j),ctx);
}
runSection('function randomPlaybackConfiguredSourceNames(', 'function categoryEditorSummary(category){');
runSection('function renderMediaSource(row,category,index,options={}){', 'function categoryRowsForDisplay(category){');
const row={id:'random',provider:'random-playback',source_type:'',source_ref:'',collection:false,labels:{de:'Zufallswiedergabe'}};
const category={id:'stories',rows:[row]};
ctx.expandedMedia.add(row);
ctx.row=row;ctx.category=category;
const box=vm.runInContext('renderMediaSource(row,category,0)',ctx);
assert(box,'expanded launcher should render');
const grid=box.children.find(c=>c.className==='row-grid');
assert(grid,'expected media details');
assert.equal(grid.children.length,1,'only one source summary should render for random launcher');
const summary=grid.children[0];
assert.equal(summary.className,'random-media-summary');
assert.equal(summary.children[2].className,'random-media-chips');
assert.deepEqual(summary.children[2].children.map(x=>x.textContent),['Spotify','Webradio']);
assert(!JSON.stringify(box).includes('Quelle / ID / Link'));
assert(!JSON.stringify(box).includes('Erweiterte Einstellungen'));
assert(!JSON.stringify(box).includes('Medienquelle'));
const edit=summary.children.at(-1);
assert.equal(edit.type,'button');
edit.onclick();
assert.deepEqual(ctx.route,['providers','random-playback'],'direct settings navigation');
assert.equal(row.provider,'random-playback');
assert.equal(row.source_ref,'');
assert.equal(row.collection,false);
assert.equal(vm.runInContext('mediaEditorSummary(row)',ctx),'Spotify, Webradio');
ctx.settings.services.random_playback={enabled:false,providers:[]};
const unconfigured=vm.runInContext('renderRandomPlaybackSourceSummary()',ctx);
assert.equal(unconfigured.children.length,3,'no fake source or provider select for unconfigured tile');
assert(unconfigured.children[1].textContent.includes('noch nicht eingerichtet'));
assert.equal(ctx.settings.services.random_playback.enabled,false,'editing the tile must not change global settings');
assert(html.includes('random_sources_central_hint'),'single source of truth needs explanation');
for(const lang of ['de','en','es','fr','it','nl','sv']){
 const locale=JSON.parse(fs.readFileSync(path.join(root,'locales',lang+'.json')));
 for(const key of ['random_media_sources_title','random_media_sources_global','random_media_sources_missing','random_media_edit_sources','random_media_not_configured','random_sources_central_hint'])assert(locale[key],`missing ${key} in ${lang}`);
}
console.log('Random media row: only a source summary and one edit link; global settings unchanged; all locales OK.');
