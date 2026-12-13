'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');

const root=path.join(__dirname,'..','..','webapp');
const js=fs.readFileSync(path.join(root,'app.js'),'utf8');
const start=js.indexOf('// Keep compatibility with older boxes');
const end=js.indexOf('async function refreshStatus(',start);
assert(start>0 && end>start,'companion player implementation not found');
const elements=Object.fromEntries(['player-source','track-title','track-subtitle','track-context','play-toggle'].map(id=>[id,{textContent:'',hidden:false}]));
let available=true;
const sandbox={
 $:id=>elements[id],
 t:key=>({playing:'Wiedergabe läuft',ready:'Bereit',localPlayer:'Lokaler Player'})[key]||key,
 playerStateLabel:state=>state,
 boxJSON:async()=>{if(!available)throw Object.assign(new Error('Not Found'),{status:404});return {title:'Hello'}},
};
const {renderPlayerStatus,optionalNowPlaying}=vm.runInNewContext(js.slice(start,end)+'\n({renderPlayerStatus,optionalNowPlaying})',sandbox);
renderPlayerStatus({state:'stopped',track:{}},{source:'spotify',state:'playing',title:'La-le-Lu',artist:'Benjamin Blümchen',album:'Schlaflieder'});
assert.equal(elements['player-source'].textContent,'Spotify');
assert.equal(elements['track-title'].textContent,'La-le-Lu');
assert.equal(elements['track-subtitle'].textContent,'Benjamin Blümchen');
assert.equal(elements['track-context'].textContent,'Schlaflieder · playing');
assert.equal(elements['play-toggle'].textContent,'Ⅱ');
renderPlayerStatus({state:'stopped',track:{}},{source:'spotify',state:'paused',title:'Podcast',album:'Folgen'});
assert.equal(elements['track-context'].textContent,'paused');
assert.equal(elements['track-subtitle'].textContent,'Folgen');
assert.equal(elements['play-toggle'].textContent,'▶');
renderPlayerStatus({state:'playing',track:{title:'Lokales Album',artist:'Artist'}},{source:'local',state:'playing',title:'Lokaler Titel',artist:'Band'});
assert.equal(elements['player-source'].textContent,'Lokaler Player');
assert.equal(elements['track-title'].textContent,'Lokaler Titel');
renderPlayerStatus({state:'stopped',track:{title:'Fallback Song'}},null);
assert.equal(elements['track-title'].textContent,'Fallback Song');
assert.equal(elements['track-context'].hidden,true);
assert.match(js,/boxJSON\(activeBox,'\/api\/transport'/,'Spotify-aware transport endpoint missing');

(async()=>{
 assert.equal((await optionalNowPlaying({})).title,'Hello');
 available=false;
 assert.equal(await optionalNowPlaying({}),null,'old boxes must remain online when unified status is missing');
 console.log('Companion player: Spotify, paused, local, legacy fallback OK');
})().catch(error=>{console.error(error);process.exitCode=1});
