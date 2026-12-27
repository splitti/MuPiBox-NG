'use strict';
// Picking Home Assistant devices: what is shown and what is saved.
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const code=fs.readFileSync(path.join(__dirname,'../static/admin/community-integrations.js'),'utf8');
const flush=()=>new Promise(done=>setTimeout(done,20));
function element(tag){return{tag,value:'',checked:false,disabled:false,textContent:'',children:[],listeners:{},style:{},
 classList:{toggle(){}},setAttribute(){},addEventListener(type,fn){this.listeners[type]=fn},
 append(...c){this.children.push(...c)},replaceChildren(...c){this.children=c}}}
const all=node=>[node,...node.children.flatMap(all)];
test('approved devices survive a test, new ones are saved with their actions',async()=>{
 const elements=new Map(),handlers={};
 const $=id=>{if(!elements.has(id))elements.set(id,element(id));return elements.get(id)};
 const document={getElementById:$,querySelectorAll:()=>[],createElement:element,addEventListener:(type,fn)=>handlers[type]=fn};
 let saved,failSave='';
 vm.runInNewContext(code,{document,t:(key,fallback)=>fallback||key,fetch:async(url,options={})=>{
  const answer=(data,status=200)=>({ok:status<300,status,json:async()=>data});
  if(url.endsWith('/test'))return answer({entities:[{entity_id:'light.bed',name:'Bed'},{entity_id:'scene.night',name:'Night'}]});
  if(options.method==='PUT'){if(failSave)return answer({error:failSave},400);saved=JSON.parse(options.body);return answer({ok:true})}
  return answer({enabled:true,url:'http://192.168.1.10:8123',tokenConfigured:true,entities:[{entity_id:'switch.gone',name:'Old',actions:['turn_on']}]});
 }});
 handlers.DOMContentLoaded();
 handlers['mupibox-admin-route']({detail:{view:'smart-home'}});await flush();
 $('community-ha-test').listeners.click();await flush();
 const rows=()=>$('community-ha-devices').children;
 const row=text=>rows().find(r=>all(r).some(n=>n.textContent.includes(text)));
 assert.equal(rows().length,3);
 assert.ok(row('switch.gone'),'an approved device that is gone stays visible');
 const boxes=r=>all(r).filter(n=>n.type==='checkbox');
 const night=boxes(row('scene.night'))[0];night.checked=true;night.onchange();
 assert.equal(boxes(row('scene.night')).length,2,'a scene cannot be switched off');
 assert.equal(boxes(row('switch.gone')).length,3);
 $('community-ha-save').listeners.click();await flush();
 assert.deepEqual(saved.entities,[{entity_id:'switch.gone',name:'Old',actions:['turn_on']},{entity_id:'scene.night',name:'Night',actions:['turn_on']}]);
 failSave='homeassistant:address';
 $('community-ha-save').listeners.click();await flush();
 assert.match($('community-ha-status').textContent,/private IP-Adresse/);
});
