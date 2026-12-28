'use strict';
// The buttons page sends the whole stored settings back: what the user did not
// touch must survive, and nothing may be saved before it was loaded.
const test=require('node:test'),assert=require('node:assert'),fs=require('node:fs'),vm=require('node:vm');
function node(tag){
 const n={tagName:tag.toUpperCase(),children:[],textContent:'',value:'',disabled:false,hidden:false,
  append(...c){this.children.push(...c)},replaceChildren(...c){this.children=[...c]},replaceWith(){},click(){this.onclick?.()}};
 return n;
}
const all=(n,match,out=[])=>{if(match(n))out.push(n);for(const c of n.children||[])all(c,match,out);return out};
async function page(stored){
 const ids={},listeners={},sent=[];
 const document={getElementById:id=>ids[id]||(ids[id]=node('div')),createElement:node,documentElement:{lang:'de'},
  addEventListener:(name,f)=>{listeners[name]=f},querySelector:()=>({hidden:true})};
 const context={document,t:(key,fallback)=>fallback||key,console,
  request:async(path,options)=>{
   if(options?.method==='PUT'){sent.push(JSON.parse(options.body));return{...stored,settings:JSON.parse(options.body)}}
   if(path==='/api/admin/inputs')return structuredClone(stored);
   if(path==='/api/admin/parental/profiles')return{profiles:[{id:'mia',name:'Mia',pin_set:true}]};
   return{categories:[]};
  }};
 context.globalThis=context;
 vm.createContext(context);
 for(const file of ['media-target.js','inputs.js'])vm.runInContext(fs.readFileSync(__dirname+'/../static/admin/'+file,'utf8'),context,{filename:file});
 return{ids,listeners,sent,enter:async()=>{listeners['mupibox-admin-route']({detail:{view:'hardware',subview:'controls'}});await new Promise(r=>setImmediate(r))}};
}
const stored={settings:{
  keys:[{pin:17,hold_ms:1200,short:{do:'play',target_type:'navigation-row',target:'gone'},long:{do:'volume_up',step:3}}],
  double_keys:[],dials:[{pin_a:5,pin_b:6,pin_press:0,right:{do:'next'},left:{do:'previous'},press:{do:'title_select'}}],
  profiles:[{profile:'mia',pin:22,ask_pin:true},{profile:'binned',pin:23}]},
 conflicts:{},labels:{},actions:['none','play','volume_up','next','previous'],dial_actions:['none','next','previous'],max_keys:6,max_double_keys:2,max_dials:5};

test('saving returns every stored entry, also those the page does not show',async()=>{
 const p=await page(stored);
 await p.ids['inputs-save'].onclick();
 assert.strictEqual(p.sent.length,0,'nothing loaded, nothing to save');
 await p.enter();
 await p.ids['inputs-save'].onclick();
 assert.deepStrictEqual(p.sent[0],stored.settings);
});

test('removing a button keeps the others',async()=>{
 const p=await page(stored);
 await p.enter();
 const remove=all(p.ids['inputs-body'],n=>n.tagName==='BUTTON'&&n.textContent==='Entfernen')[0];
 remove.onclick();
 await p.ids['inputs-save'].onclick();
 assert.deepStrictEqual(p.sent[0].keys,[]);
 assert.deepStrictEqual(p.sent[0].dials,stored.settings.dials);
 assert.deepStrictEqual(p.sent[0].profiles,stored.settings.profiles);
});

test('a button that is not complete yet can be added and saved',async()=>{
 const p=await page(stored);
 await p.enter();
 all(p.ids['inputs-body'],n=>n.tagName==='BUTTON'&&n.textContent==='+ Hinzufügen')[1].onclick();
 await p.ids['inputs-save'].onclick();
 assert.strictEqual(p.sent[0].double_keys.length,1);
 assert.strictEqual(p.sent[0].double_keys[0].pin_a,0);
});
