'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');

const root=path.resolve(__dirname,'../static/library');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const source=fs.readFileSync(path.join(root,'player.js'),'utf8');

class Node {
 constructor(tag='div') {
  this.tagName=tag;this.children=[];this.listeners={};this.attributes={};this.dataset={};
  this.textContent='';this.hidden=false;this.disabled=false;this.value='0';this.parentElement={hidden:false};
 }
 append(...elements){this.children.push(...elements)}
 replaceChildren(...elements){this.children=elements.flatMap(el=>el.tagName==='#fragment'?el.children:[el])}
 addEventListener(type,fn){this.listeners[type]=fn}
 setAttribute(name,value){this.attributes[name]=String(value)}
 getAttribute(name){return this.attributes[name]||null}
 removeAttribute(name){delete this.attributes[name]}
 click(){this.listeners.click?.()}
}

const settle=()=>new Promise(resolve=>setTimeout(resolve,20));
function setup(){
 const names=['title','meta','source','state-label','cover-image','cover-fallback','prev','toggle','next','toggle-shape',
  'progress','position','duration','volume','volume-value','mute','mute-shape','error','tracklist','tracklist-count','tracklist-items'];
 const elements=Object.fromEntries(names.map(name=>['mupi-player-'+name,new Node()]));
 elements['mupi-web-player']=new Node();
 const listeners={};
 const document={
  hidden:false,
  getElementById:id=>elements[id]||null,
  addEventListener:(event,cb)=>listeners[event]=cb,
  createElement:tag=>new Node(tag),
  createDocumentFragment:()=>new Node('#fragment')
 };
 const payloads=[];
 let currentIndex=0,session=4,sourceName='local';
 const mock=()=>({
  playback:sourceName==='local'?{source:'local',state:'playing',provider:'local',title:'Kapitel '+(currentIndex+1),album:'Buch',duration_ms:50000,position_ms:1000}:{source:'',state:'stopped'},
  volume:20,max_volume:60,queue_session:session,queue_folder_id:'book-id',queue_index:currentIndex,queue_size:sourceName==='local'?3:0
 });
 const fetch=async(url,options={})=>{
  payloads.push([url,options.body||'']);
  let data;
  if(url==='/api/library/player-state')data=mock();
  else if(url==='/api/library/player-tracks')data={available:sourceName==='local',session,folder_id:'book-id',index:currentIndex,
   tracks:[{index:0,title:'Kapitel 1'},{index:1,title:'Kapitel 2'},{index:2,title:'Kapitel 3'}]};
  else if(url==='/api/library/player-track'){
   const command=JSON.parse(options.body);
   assert.equal(command.folder_id,'book-id');assert.equal(command.session,session);
   currentIndex=command.index;data={index:currentIndex};
  }else throw Error('unexpected URL '+url);
  return{ok:true,json:async()=>data};
 };
 const window={MupiLibraryI18n:{t:s=>s},setInterval:()=>0};
 vm.runInNewContext(source,{window,document,fetch,Date,console},{filename:'player.js'});
 return{elements,listeners,payloads,setIndex:n=>currentIndex=n,setSource:n=>sourceName=n,incSession:()=>session++};
}

test('the public library includes an accessible collapsible title list',()=>{
 assert.match(html,/<details id="mupi-player-tracklist"/);
 assert.match(html,/id="mupi-player-tracklist-items"/);
 assert.match(html,/aria-label="Titel auswählen"/);
});

test('title list is fetched on album changes, follows transport and can select a chapter',async()=>{
 const ctx=setup();
 await settle();
 const list=ctx.elements['mupi-player-tracklist'],items=ctx.elements['mupi-player-tracklist-items'];
 assert.equal(list.hidden,false);
 assert.equal(items.children.length,3);
 assert.equal(items.children[0].children[0].dataset.active,'true');
 assert.equal(ctx.payloads.filter(([url])=>url==='/api/library/player-tracks').length,1);
 items.children[1].children[0].click();
 await settle();
 assert.equal(ctx.payloads.some(([url,data])=>url==='/api/library/player-track'&&JSON.parse(data).index===1),true);
 assert.equal(items.children[1].children[0].dataset.active,'true');
 ctx.listeners['mupibox:playback-changed']();
 await settle();
 assert.equal(ctx.payloads.filter(([url])=>url==='/api/library/player-tracks').length,1,
   'ordinary status polls must not refetch whole queue');
 ctx.incSession();
 ctx.listeners['mupibox:playback-changed']();
 await settle();
 assert.equal(ctx.payloads.filter(([url])=>url==='/api/library/player-tracks').length,2);
 ctx.setSource('spotify');
 ctx.listeners['mupibox:playback-changed']();
 await settle();
 assert.equal(list.hidden,true);
});
