'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');

const root=path.join(__dirname,'..','static','admin');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const go=fs.readFileSync(path.join(__dirname,'..','..','internal','server','podcast.go'),'utf8');
const apple=fs.readFileSync(path.join(__dirname,'..','..','internal','providers','applepodcasts','client.go'),'utf8');

const start=js.indexOf('const podcastMetadataCache=new Map();');
const end=js.indexOf('function userMediaArtworkEndpoint(',start);
assert(start>=0&&end>start,'Podcast metadata cache helpers must exist');
let calls=0,queued=0;
const context={console,Date,navAutosaveReady:true,
 activeContentLanguage:()=>'de',ensureLabels:row=>row.labels,
 queueNavigationAutosave:()=>queued++,t:(key,fallback)=>fallback,request:async url=>{
 calls++;
 assert.match(url,/^\/api\/admin\/podcast\/metadata\?url=/);
 return {title:'Die Maus zum Hören',cover:'https://example.org/maus.jpg'};
}};
vm.createContext(context);
vm.runInContext(js.slice(start,end),context);
const key='https://feeds.example.org/kids/rss.xml';
const category={rows:[
 {id:'first',provider:'podcast',source_ref:key,offline_cache_mode:'5'},
 {id:'second',provider:'podcast',source_ref:'https://feeds.example.org/other.xml',offline_cache_mode:'off'}
]};
assert.equal(vm.runInContext('podcastAlreadyInCategory',context)(category,key),true);
assert.equal(vm.runInContext('podcastAlreadyInCategory',context)(category,key,'first'),false);
assert.equal(vm.runInContext('podcastAlreadyInCategory',context)(category,'https://feeds.example.org/new.xml'),false);
assert.notEqual(category.rows[0].offline_cache_mode,category.rows[1].offline_cache_mode,
 'Each podcast row must keep independent cache settings');
const persist=vm.runInContext('persistPodcastTitleIfGeneric',context);
const generic={labels:{de:'Podcast'},collection:false};
persist(generic,'Wissensradio');
assert.equal(generic.labels.de,'Wissensradio');
assert.equal(queued,1,'Replacing a placeholder title should schedule persistence');
const custom={labels:{de:'Mein eigener Name'},collection:false};
persist(custom,'Fremder Titel');
assert.equal(custom.labels.de,'Mein eigener Name','Custom titles must be preserved');
const collection={labels:{de:'Meine Sammlung'},collection:true};
persist(collection,'Einzelner Podcast');
assert.equal(collection.labels.de,'Meine Sammlung','Do not overwrite collection titles');
context.navAutosaveReady=false;
const notReady={labels:{de:'Podcast'},collection:false};
persist(notReady,'Nicht gespeichert');
assert.equal(notReady.labels.de,'Podcast','Do not mark unsaved data as already persisted');
context.navAutosaveReady=true;

const notified=[];
const ensure=vm.runInContext('ensurePodcastMetadata',context);
ensure(key,item=>notified.push(item.title));
ensure(key,item=>notified.push(item.title));
setImmediate(()=>{
 assert.equal(calls,1,'Parallel summary updates should share one metadata request');
 assert.deepEqual(notified,['Die Maus zum Hören','Die Maus zum Hören']);
 const cached=vm.runInContext('podcastMetadata',context)(key);
 assert.equal(cached.cover,'https://example.org/maus.jpg');

 assert.match(js,/if\(row\.provider==='podcast'\)\{[\s\S]*?ensurePodcastMetadata\(feedURL,updatePodcastHeader\)/);
 assert.match(js,/const append=document\.createElement\('button'\);append\.type='button';append\.className='primary'/);
 assert.match(js,/createMediaFromWizard\('podcast',category\.id,\{name:item\.title/);
 assert.match(js,/createMediaFromWizard\('podcast',categorySelect\.value,selectedPicked,\{stayOpen:true(?:,mixedParentID)?\}\)/);
 assert.match(js,/advancedGrid\.append\(labeledInput\(row\.source_ref/,'RSS URL belongs under Advanced');
 assert.match(js,/podcastMetadata\(row\.source_ref\)\?\.title\|\|''/,'Never use a raw feed URL as podcast summary');
 assert.match(apple,/ArtworkURL600/,'Apple search results should offer real cover artwork');
 assert.match(go,/GET \/api\/admin\/podcast\/metadata/,'Backend has a lightweight feed info route');
 for(const lang of ['de','en','fr','es','it','nl','sv']){
  const messages=JSON.parse(fs.readFileSync(path.join(root,'locales',lang+'.json'),'utf8'));
  for(const key of ['podcast_add','podcast_replace','podcast_add_new','podcast_duplicate','podcast_add_another','podcast_add_more_hint'])
   assert(messages[key],lang+' missing '+key);
 }
 console.log('Podcast admin: multiple feeds per category, metadata cache, covers, UI paths and translations OK.');
});
