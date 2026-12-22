'use strict';
// Cover Memory used to be a native screen with its own Qt Quick test. The box
// now ships it as a community app, so the same behaviour is checked in the
// package that an upgrade installs.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const zlib=require('node:zlib');

function unpack(file){
 const data=fs.readFileSync(file),files={};
 let at=data.readUInt32LE(data.lastIndexOf(Buffer.from('PK\x05\x06','latin1'))+16);
 while(data.readUInt32LE(at)===0x02014b50){
  const method=data.readUInt16LE(at+10),size=data.readUInt32LE(at+20),name=data.readUInt16LE(at+28);
  const local=data.readUInt32LE(at+42),start=local+30+data.readUInt16LE(local+26)+data.readUInt16LE(local+28);
  const raw=data.subarray(start,start+size);
  files[data.toString('utf8',at+46,at+46+name)]=method?zlib.inflateRawSync(raw):raw;
  at+=46+name+data.readUInt16LE(at+30)+data.readUInt16LE(at+32);
 }
 return files;
}
const files=unpack(path.join(__dirname,'../../internal/pluginapps/migration_packages/cover-memory.mupiapp'));

// Just enough of a page for app.js: the buttons come from its index.html.
class Element{
 constructor(dataset={}){this.dataset=dataset;this.children=[];this.handlers={};this.attributes={};this.textContent='';const on=new Set();
  this.classList={toggle:(name,set)=>set?on.add(name):on.delete(name),contains:name=>on.has(name)}}
 addEventListener(name,fn){this.handlers[name]=fn}
 setAttribute(name,value){this.attributes[name]=value}
 replaceChildren(...nodes){this.children=nodes;this.textContent=''}
 click(){if(!this.disabled)this.handlers.click()}
}
async function open(covers){
 const html=files['index.html'].toString(),ids={},buttons={mode:[],theme:[],pairs:[]};
 for(const [,id] of html.matchAll(/id="([^"]+)"/g))ids[id]=new Element();
 for(const [,kind,value] of html.matchAll(/data-(mode|theme|pairs)="([^"]+)"/g))buttons[kind].push(new Element({[kind]:value}));
 const window={MuPiBoxSDK:{on(){},supports:async()=>covers!==null,getContext:async()=>({language:'de'}),
  covers:{sample:async()=>covers}}};
 const context={window,console,setInterval(){},setTimeout(){},clearTimeout(){},
  document:{documentElement:{},getElementById:id=>ids[id],createElement:()=>new Element(),
   querySelectorAll:query=>[...query.matchAll(/data-(\w+)/g)].flatMap(([,kind])=>buttons[kind])}};
 vm.createContext(context);
 for(const name of ['engine.js','app.js'])vm.runInContext(files[name].toString(),context,{filename:name});
 const settle=()=>new Promise(resolve=>setImmediate(resolve));
 await settle();
 return {cards:()=>ids.board.children,status:()=>ids.status.textContent,stats:()=>ids.stats.textContent,
  active:kind=>buttons[kind].filter(b=>b.attributes['aria-pressed']==='true').map(b=>b.dataset[kind]),
  async choose(kind,value){buttons[kind].find(b=>b.dataset[kind]===String(value)).click();await settle()}};
}
const face=card=>card.children[0]?.src||card.textContent;
// Turns every card up once. A wrong pair stays open here because the timer
// that closes it never runs, so each card needs a fresh round.
async function faces(game,kind,value){
 const seen=[];
 for(let i=0;i<game.cards().length;i++){
  await game.choose(kind,value);
  game.cards()[i].click();
  seen.push(face(game.cards()[i]));
 }
 return seen;
}
(async()=>{
 // Classic game without any host service.
 let game=await open(null);
 await game.choose('pairs',4);
 await game.choose('mode','classic');
 assert.deepEqual(game.active('mode'),['classic']);
 assert.equal(game.cards().length,8);
 for(const [theme,pattern] of [['animals',/^art\/animal-\d\.svg$/],['numbers',/^[1-8]$/],['shapes',/^[^\w\s?]$/u]]){
  await game.choose('theme',theme);
  for(const value of await faces(game,'theme',theme))assert.match(value,pattern,theme);
 }

 // A round with the family's own covers.
 const covers='abcdefgh'.split('').map(id=>'/api/cover/'+id);
 game=await open(covers);
 await game.choose('pairs',6);
 assert.deepEqual(game.active('mode'),['covers']);
 assert.equal(game.cards().length,12);
 const card=game.cards()[0];
 card.click();
 assert(covers.includes(face(card)));
 card.click();
 assert.match(game.stats(),/Züge: 0 /,'a repeated tap must not count as a move');
 assert(card.classList.contains('open'));
 // Find the partner by playing on: the first card stays open only for a match.
 let matched=false;
 for(let round=0;round<200&&!matched;round++){
  await game.choose('pairs',6);
  const [first,second]=game.cards();
  first.click();second.click();
  matched=face(first)===face(second);
  assert.match(game.stats(),matched?/Paare: 1\/6/:/Paare: 0\/6/);
  assert.match(game.stats(),/Züge: 1 /);
  assert.equal(first.classList.contains('matched'),matched);
 }
 assert(matched,'no pair in 200 shuffled rounds');

 // Without covers the app says so and stays playable.
 for(const none of [[],null]){
  game=await open(none);
  assert.deepEqual(game.active('mode'),['classic']);
  assert.match(game.status(),/klassisches Memory/);
  assert.equal(game.cards().length,12);
  game.cards()[0].click();
  assert.notEqual(face(game.cards()[0]),'?');
 }
 console.log('bundled Cover Memory: ok');
})().catch(error=>{console.error(error);process.exit(1)});
