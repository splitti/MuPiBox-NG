'use strict';
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const dir=path.join(__dirname,'../static/admin/');
const source=fs.readFileSync(dir+'nas-trash.js','utf8'),admin=fs.readFileSync(dir+'admin.js','utf8'),html=fs.readFileSync(dir+'index.html','utf8');
function element(){return{children:[],hidden:false,disabled:false,textContent:'',listeners:{},append(...n){this.children.push(...n)},replaceChildren(...n){this.children=n},
 addEventListener(k,f){this.listeners[k]=f},querySelectorAll(){return[]}}}
const nodes={'nas-trash':element(),'nas-trash-list':element(),'nas-trash-empty':element()};
let entries=[],calls=[],answer=true,said=[];
const ctx={document:{getElementById:id=>nodes[id],createElement:element},t:(k,f)=>f,locale:'de',formatBytes:n=>n+' B',confirm:()=>answer,message:(text,bad)=>said.push([text,!!bad]),
 request:async(url,o={})=>{calls.push((o.method||'GET')+' '+url);if(!o.method)return{entries};if(o.method==='POST')return{restored:2,kept:1};entries=[];return{ok:true}}};
ctx.window=ctx;vm.createContext(ctx);vm.runInContext(source,ctx);
const settle=()=>new Promise(done=>setTimeout(done,5));
(async()=>{
 await ctx.loadNASTrash();assert.equal(nodes['nas-trash'].hidden,true,'an empty trash stays hidden');
 entries=[{id:'20261231-1',name:'NAS',target:'NAS/Heim',deleted_at:'',files:3,bytes:9,folders:['<b>Alt</b>']}];
 await ctx.loadNASTrash();assert.equal(nodes['nas-trash'].hidden,false);
 const row=nodes['nas-trash-list'].children[0];assert.equal(row.children[0].children[0].textContent,'<b>Alt</b>','names are text, not markup');
 const [restore,remove]=row.children[1].children;
 restore.onclick();await settle();assert(calls.includes('POST /api/admin/nas-trash/20261231-1/restore'));assert(said[0][0].includes('1 bleiben')&&said[0][1]);
 answer=false;calls=[];remove.onclick();nodes['nas-trash-empty'].listeners.click();await settle();assert.deepEqual(calls,[],'nothing is deleted without a yes');
 answer=true;nodes['nas-trash-list'].children[0].children[1].children[1].onclick();await settle();assert.equal(calls[0],'DELETE /api/admin/nas-trash/20261231-1');assert.equal(nodes['nas-trash'].hidden,true);
 // Mirror mode: offered everywhere, asks first, explains a pause.
 assert.equal(html.split('value="mirror" data-i18n="nas_copy_mirror"').length,3);
 const a=admin.indexOf('function nasMirrorPausedText'),b=admin.indexOf('function nasLocalCopyModeLabel'),c=admin.indexOf('function confirmNASMirror'),d=admin.indexOf('async function setNASLocalCopy(');
 vm.runInContext(admin.slice(a,b)+admin.slice(c,d),ctx);
 assert(ctx.nasLocalCopyStateLabel('error',0,0,'','mirror_paused_many').includes('Hälfte'));assert.equal(ctx.nasLocalCopyStateLabel('error'),'Kopierfehler');
 answer=false;assert.equal(ctx.confirmNASMirror('mirror'),false);assert.equal(ctx.confirmNASMirror('sync'),true);
 console.log('nas trash: OK');
})().catch(error=>{console.error(error);process.exit(1)});
