'use strict';
// The pairing button follows the box, and a phone is removed only after asking.
const test=require('node:test'),assert=require('node:assert'),fs=require('node:fs'),vm=require('node:vm');
function node(tag){return{tagName:tag.toUpperCase(),children:[],textContent:'',value:'',disabled:false,hidden:false,
 append(...c){this.children.push(...c)},replaceChildren(...c){this.children=[...c]}}}
test('pairing runs, one phone is listed and can be removed',async()=>{
 const ids={},listeners={},sent=[],asked=[];
 let answer={enabled:true,bluetooth_enabled:true,pair_minutes:2,phones:[{address:'00:11:22:33:44:55',name:'Pixel'}],status:{pairing_seconds:42}};
 const document={getElementById:id=>ids[id]||(ids[id]=node('div')),createElement:node,hidden:false,
  addEventListener:(n,f)=>{listeners[n]=f},querySelector:()=>({hidden:true})};
 const context={document,t:(k,f)=>f||k,setInterval:()=>1,clearInterval(){},encodeURIComponent,
  window:{confirm:text=>{asked.push(text);return true},addEventListener(){}},
  request:async(path,options)=>{if(options?.method&&options.method!=='GET')sent.push([options.method,path]);return structuredClone(answer)}};
 context.globalThis=context;vm.createContext(context);
 vm.runInContext(fs.readFileSync(__dirname+'/../static/admin/phone.js','utf8'),context);
 listeners['mupibox-admin-route']({detail:{view:'hardware',subview:'bluetooth'}});
 await new Promise(r=>setImmediate(r));
 assert.strictEqual(ids['phone-pair'].textContent,'Kopplung beenden (42 s)');
 assert.strictEqual(ids['phone-state'].textContent,'Wähle die Box jetzt in den Bluetooth-Einstellungen des Handys aus.');
 ids['phone-pair'].onclick();
 await new Promise(r=>setImmediate(r));
 const row=ids['phone-list'].children[0];
 assert.match(row.children[0].textContent,/Pixel/);
 row.children[1].onclick();
 await new Promise(r=>setImmediate(r));
 assert.match(asked[0],/Pixel/);
 assert.deepStrictEqual(sent,[['DELETE','/api/admin/phone/pairing'],['DELETE','/api/admin/phone/phones/00%3A11%3A22%3A33%3A44%3A55']]);
});
