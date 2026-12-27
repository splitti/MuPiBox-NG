'use strict';
// A settings page loads again after a new login and cannot be saved before.
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const code=fs.readFileSync(path.join(__dirname,'../static/admin/community-integrations.js'),'utf8');
const flush=()=>new Promise(done=>setTimeout(done,20));
test('401, login, same page: loaded again, saving only after a successful load',async()=>{
 const elements=new Map(),handlers={};
 const element=()=>({value:'',checked:false,disabled:false,textContent:'',open:false,
  classList:{toggle(){}},addEventListener(){},replaceChildren(){},append(){},setAttribute(){},style:{}});
 const $=id=>{if(!elements.has(id))elements.set(id,element());return elements.get(id)};
 let loggedIn=false,loads=0;
 const document={getElementById:$,querySelectorAll:()=>[],createElement:element,addEventListener:(type,fn)=>handlers[type]=fn};
 vm.runInNewContext(code,{document,t:key=>key,fetch:async url=>{
  if(!url.endsWith('/homeassistant'))throw Error('unexpected '+url);
  loads++;
  return loggedIn?{ok:true,status:200,json:async()=>({url:'http://192.168.1.10:8123',tokenConfigured:true,entities:[]})}
   :{ok:false,status:401,json:async()=>({error:'login required'})};
 }});
 handlers.DOMContentLoaded();
 const enter=()=>handlers['mupibox-admin-route']({detail:{view:'smart-home',subview:''}});
 enter();await flush();
 assert.equal($('community-ha-save').disabled,true);
 loggedIn=true;
 handlers['mupibox-admin-logout']();
 enter();await flush();
 assert.equal(loads,2);
 assert.equal($('community-ha-save').disabled,false);
 assert.equal($('community-ha-url').value,'http://192.168.1.10:8123');
 enter();await flush();
 assert.equal(loads,2,'a repeated notification does not overwrite input');
});
