'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const script=fs.readFileSync(path.join(__dirname,'admin.js'),'utf8');
const start=script.indexOf('const ardSoundsShowMetadataCache=new Map();');
const end=script.indexOf('function podcastAlreadyInCategory(',start);
assert.ok(start>=0&&end>start,'ARD metadata helpers must be in admin.js');
const summaryStart=script.indexOf('function mediaEditorSummary(row)');
const summaryEnd=script.indexOf('function categoryEditorSummary(',summaryStart);
assert.ok(summaryStart>=0&&summaryEnd>summaryStart,'mediaEditorSummary must exist');
function setup(request=async()=>({title:'Die Sendung mit der Maus',cover:'https://img.example/cover.jpg'})){
 const saved=[];
 const context={
   Map,Set,Promise,Date,console,
   navAutosaveReady:true,
   queueNavigationAutosave:()=>saved.push('saved'),
   activeContentLanguage:()=> 'de',
   labelFor:(labels,id)=>labels?.de||labels?.en||Object.values(labels||{})[0]||id,
   ensureLabels:row=>(row.labels||(row.labels={})),
   request,
   providerCatalog:{'ard-sounds':{label:'source_ard_sounds'}},
   t:(key,fallback)=>key==='source_ard_sounds'?'ARD Sounds (Audiothek)':fallback,
 };
 vm.createContext(context);
 vm.runInContext(script.slice(start,end)+'\n'+script.slice(summaryStart,summaryEnd),context);
 return {context,saved};
}
const tick=()=>new Promise(resolve=>setImmediate(resolve));
test('newly saved ARD show title wins over URN and technical detail never appears',()=>{
 const {context}=setup();
 const row={id:'media-1',provider:'ard-sounds',collection:false,source_ref:'urn:ard:show:a80ac8b5dd8f130c',labels:{de:'Die Sendung mit der Maus'}};
 assert.equal(context.ardSoundsRowTitle(row),'Die Sendung mit der Maus');
 assert.equal(context.mediaEditorSummary(row),'ARD Sounds (Audiothek)');
});
test('legacy rows fetch only the title once, then persist it',async()=>{
 let calls=0;
 const {context,saved}=setup(async()=>{calls++;return {title:'Hörspielzeit',cover:''}});
 const row={id:'media-old',provider:'ard-sounds',collection:false,source_ref:'urn:ard:show:a80ac8b5dd8f130c',labels:{de:'ARD Sounds (Audiothek)'}};
 assert.equal(context.ardSoundsRowTitle(row),'');
 const resolved=[];
 context.ensureARDSoundsShowMetadata(row.source_ref,data=>{
   context.persistARDSoundsTitleIfGeneric(row,data.title);
   resolved.push(context.ardSoundsRowTitle(row));
 });
 context.ensureARDSoundsShowMetadata(row.source_ref,data=>resolved.push(data.title));
 await tick();
 assert.equal(calls,1);
 assert.equal(row.labels.de,'Hörspielzeit');
 assert.deepEqual(resolved,['Hörspielzeit','Hörspielzeit']);
 assert.equal(saved.length,1);
 assert.equal(context.mediaEditorSummary(row),'ARD Sounds (Audiothek)');
});
test('collection names are not overwritten, but show title appears in subtitle',async()=>{
 const {context,saved}=setup();
 const row={id:'media-collection',provider:'ard-sounds',collection:true,source_ref:'urn:ard:show:a80ac8b5dd8f130c',labels:{de:'Lieblingshörspiele'}};
 assert.equal(context.ardSoundsRowTitle(row),'');
 context.ensureARDSoundsShowMetadata(row.source_ref,data=>context.persistARDSoundsTitleIfGeneric(row,data.title));
 await tick();
 assert.equal(row.labels.de,'Lieblingshörspiele');
 assert.equal(context.ardSoundsRowTitle(row),'Die Sendung mit der Maus');
 assert.equal(context.mediaEditorSummary(row),'ARD Sounds (Audiothek) · Die Sendung mit der Maus');
 assert.equal(saved.length,0);
});
test('technical URLs and IDs do not leak into header',()=>{
 const {context}=setup();
 for(const label of ['urn:ard:show:abc','https://www.ardsounds.de/sendung/abc/','Neues Medium','ARD Sounds (Audiothek)','']){
   const row={id:'media-1',provider:'ard-sounds',source_ref:'urn:ard:show:abc',labels:{de:label}};
   assert.equal(context.ardSoundsRowTitle(row),'');
   assert.equal(context.mediaEditorSummary(row),'ARD Sounds (Audiothek)');
 }
});
