'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const source=fs.readFileSync(require('node:path').join(__dirname,'../static/admin/admin.js'),'utf8');
const start=source.indexOf('function bindSpotifyWizardSearch(');
const end=source.indexOf('async function openAddMediaWizard(',start);
const requests=[];
const ctx={t:(_,fallback)=>fallback,request:(url,options)=>new Promise((resolve,reject)=>requests.push({url,options,resolve,reject}))};
vm.createContext(ctx);vm.runInContext(source.slice(start,end),ctx);
function harness(){
 let picked=null,connected=true;
 const ui={input:{value:''},button:{disabled:false},status:{},results:{items:[],replaceChildren(){this.items=[]},append(x){this.items.push(x)}}};
 ctx.bindSpotifyWizardSearch(ui,{isCurrent:()=>connected,setPicked:item=>picked=item,resultLine:(name,meta,cover,item)=>({name,meta,cover,item})});
 return {ui,get picked(){return picked},disconnect(){connected=false},input(value){ui.input.value=value;ui.input.oninput()},run:()=>ui.button.onclick()};
}
(async()=>{
 const item={provider_name:'My playlist',provider_type:'playlist',provider_id:'123',provider_uri:'spotify:playlist:123',cover:'cover'};
 for(const value of ['https://open.spotify.com/playlist/123?si=abc','spotify:playlist:123','https://open.spotify.com/intl-de/album/123','open.spotify.com/playlist/123']){
  const h=harness();h.input(' '+value+' ');const pending=h.run(),req=requests.pop();
  assert.equal(req.url,'/api/admin/spotify/resolve');
  assert.equal(req.options.method,'POST');
  assert.equal(JSON.parse(req.options.body).url,value.startsWith('open.')?'https://'+value:value);
  req.resolve(item);await pending;
  assert.equal(h.picked,item);assert.equal(h.ui.results.items.length,1);
  h.input('changed');assert.equal(h.picked,null);assert.equal(h.ui.results.items.length,0);
 }
 const h=harness();h.input('kids music');let pending=h.run(),req=requests.pop();
 assert.equal(req.url,'/api/admin/spotify/search?q=kids%20music');
 req.resolve({items:[item]});await pending;assert.equal(h.picked,null);assert.equal(h.ui.results.items.length,1);
 for(const value of ['', 'ab']){h.input(value);await h.run();assert.equal(requests.length,0);assert.equal(h.picked,null)}
 h.input('https://example.com/not-spotify');pending=h.run();req=requests.pop();
 assert.equal(req.url,'/api/admin/spotify/resolve');req.reject(new Error('Not a Spotify URL'));await pending;
 assert.equal(h.ui.status.textContent,'Not a Spotify URL');assert.equal(h.picked,null);assert.equal(requests.length,0);
 h.input('spotify:playlist:old');const old=h.run(),oldReq=requests.pop();
 h.input('spotify:playlist:new');const newer=h.run(),newReq=requests.pop();
 oldReq.resolve(item);await old;assert.equal(h.picked,null);assert.equal(h.ui.button.disabled,true);
 newReq.resolve({...item,provider_id:'new'});await newer;assert.equal(h.picked.provider_id,'new');
 h.input('spotify:playlist:closed');pending=h.run();req=requests.pop();h.disconnect();req.resolve(item);await pending;
 assert.equal(h.picked,null);assert.equal(h.ui.results.items.length,0);
 const long=harness();assert.equal(long.ui.input.maxLength,2048);
 long.input('https://open.spotify.com/playlist/123?si='+'x'.repeat(300));
 pending=long.run();req=requests.pop();assert(JSON.parse(req.options.body).url.length>160);req.resolve(item);await pending;
 console.log('Spotify wizard: links, URIs, search, validation, stale responses and long URLs OK');
})().catch(e=>{console.error(e);process.exitCode=1});
