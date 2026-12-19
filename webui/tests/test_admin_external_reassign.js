'use strict';
// A tile whose title Music Assistant no longer finds can be assigned again.
// Only that button may replace a tile; every other search adds a title.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const js=fs.readFileSync(path.join(__dirname,'../static/admin/admin.js'),'utf8');
const start=js.indexOf('async function renderExternalContentManager(');
const end=js.indexOf('// renderRadioStationManager mirrors',start);
assert(start>=0&&end>start);
class Element{
 constructor(tag){this.tag=tag;this.children=[];this.style={};this.hidden=false;this.value='';this.textContent=''}
 append(...nodes){this.children.push(...nodes)}
 replaceChildren(...nodes){this.children=nodes}
 all(test){return [this,...this.children.flatMap(c=>c.all(test))].filter(test)}
}
const calls=[],messages=[],labels=[];
const found={media_type:'album',provider_id:'9',provider_uri:'spotify--new://album/9',source:'spotify--new',name:'Found',subtitle:'Artist',cover:''};
const ctx={document:{createElement:tag=>new Element(tag)},t:(key,fallback)=>fallback||key,message:(text,error)=>messages.push([text,!!error]),
 createAdminArtworkImage:()=>new Element('img'),adoptMediaRowLabel:async(row,name)=>{labels.push(name);return false},
 request:async(url,options={})=>{
  calls.push({url,method:options.method||'GET',body:options.body&&JSON.parse(options.body)});
  if(url.includes('/search?'))return {items:[found]};
  if(url.includes('?row_id='))return {items:[{id:'external-1',name:'Old $& name',media_type:'album'},{id:'external-2',name:'Second',media_type:'album'}]};
  return {};
 }};
vm.createContext(ctx);vm.runInContext(js.slice(start,end),ctx);
const settle=async()=>{for(let i=0;i<10;i++)await Promise.resolve()};
(async()=>{
 const container=new Element('div');
 await ctx.renderExternalContentManager(container,{id:'row'},'music-assistant');
 const button=text=>container.all(e=>e.tag==='button'&&e.textContent===text);
 const input=container.all(e=>e.tag==='input')[0];
 const writes=()=>calls.filter(c=>c.method!=='GET');

 const again=button('Neu zuordnen');
 assert.equal(again.length,2);
 again[0].onclick();await settle();
 assert.equal(writes().length,0,'opening the search must not change anything');
 assert(calls.at(-1).url.endsWith('search?q='+encodeURIComponent('Old $& name')));
 assert(container.all(e=>e.tag==='p').some(e=>e.textContent.includes('„Old $& name“')),'the replaced tile is named');
 await button('Neu zuordnen')[0].onclick();await settle();
 assert.deepEqual(writes(),[{url:'/api/admin/external/music-assistant/content/external-1',method:'PUT',body:{row_id:'row',...found}}]);
 assert.deepEqual(labels,[],'reassigning must not rename the row');

 // Typing another search ends the assignment.
 button('Neu zuordnen')[1].onclick();await settle();
 input.value='something';input.oninput();
 await button('Suchen')[0].onclick();await settle();
 await button('Hinzufügen')[0].onclick();await settle();
 assert.equal(writes().length,2);
 assert.equal(writes()[1].method,'POST');
 assert.equal(writes()[1].url,'/api/admin/external/music-assistant/content');
 assert(messages.every(([,error])=>!error));
 console.log('admin external reassign: ok');
})().catch(error=>{console.error(error);process.exit(1)});
