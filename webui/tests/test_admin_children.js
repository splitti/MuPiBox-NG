'use strict';
// A tick adds one entry to one child; "only for this child" never hides what
// somebody already has, and new own rows are offered to the children.
const test=require('node:test'),assert=require('node:assert'),fs=require('node:fs'),vm=require('node:vm');
function node(tag){return{tagName:tag.toUpperCase(),children:[],textContent:'',value:'',hidden:false,style:{},dataset:{},
 classList:{toggle(){}},setAttribute(){},append(...c){this.children.push(...c)},replaceChildren(...c){this.children=[...c]}}}
const all=(n,match,out=[])=>{if(match(n))out.push(n);for(const c of n.children||[])all(c,match,out);return out};
const source=fs.readFileSync(__dirname+'/../static/admin/children.js','utf8');
async function page(){
 const ids={},listeners={},sent=[],asked=[];
 const view={colors:['#f00'],bin:[],bin_days:30,unused:[],private:[],children:[
  {id:'mia',name:'Mia',color:'#f00',own:true,rows:[],items:[],subscriptions:[],hidden:[],podcasts:{}},
  {id:'ben',name:'Ben',color:'#0f0',own:true,rows:['shared'],items:[],subscriptions:[],hidden:[],podcasts:{}},
  {id:'all',name:'Alle',color:'#00f',own:false,rows:[],items:[],subscriptions:[],hidden:[],podcasts:{}}]};
 const document={getElementById:id=>ids[id]||(ids[id]=node('div')),createElement:node,documentElement:{lang:'de'},addEventListener:(n,f)=>{listeners[n]=f}};
 document.getElementById('parent-profile-select').value='mia';
 const context={document,setTimeout,t:(k,f)=>f||k,message(){},window:{confirm:text=>{asked.push(text);return true}},
  request:async(path,options)=>{
   if(options?.method==='POST'){sent.push(JSON.parse(options.body));return structuredClone(view)}
   if(path==='/api/admin/parental/children')return structuredClone(view);
   if(path==='/api/admin/navigation')return{categories:[{id:'c',labels:{de:'Musik'},rows:[{id:'shared',provider:'local-library',labels:{de:'A'}},{id:'new',provider:'nas-library',labels:{de:'B'}}]}]};
   return{items:[],cards:[]};
  }};
 context.globalThis=context;vm.createContext(context);vm.runInContext(source,context);
 listeners['mupibox-admin-route']({detail:{view:'profiles'}});
 await new Promise(r=>setImmediate(r));
 const toggle=text=>{const label=all(ids['children-body'],n=>n.tagName==='LABEL'&&n.children[1]?.textContent.startsWith(text))[0];return label.children[0]};
 return{ids,sent,asked,context,toggle};
}
const tick=async(box,on)=>{box.checked=on;box.onchange();await new Promise(r=>setImmediate(r))};

test('only what no child has yet becomes private',async()=>{
 const p=await page();
 await tick(p.toggle('Neu Angehaktes'),true);
 await tick(p.toggle('Musik › B'),true);
 await tick(p.toggle('Musik › A'),true);
 assert.deepStrictEqual(p.sent.map(s=>[s.add,s.private]),[[['row:new'],true],[['row:shared'],false]]);
});

test('nothing is private unless the parent asks for it',async()=>{
 const p=await page();
 await tick(p.toggle('Musik › B'),true);
 assert.strictEqual(p.sent[0].private,false);
});

test('a new own row is offered to the children with a library of their own',async()=>{
 const p=await page();
 await p.context.mupiboxNewRows(['new']);
 assert.match(p.asked[0],/Mia, Ben/);
 assert.deepStrictEqual(p.sent,[{action:'assign',id:'mia',add:['row:new']},{action:'assign',id:'ben',add:['row:new']}]);
});
