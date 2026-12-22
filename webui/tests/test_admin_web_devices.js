'use strict';
// Renders the pairing part of an installed app and follows its requests.
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const source=fs.readFileSync(path.resolve(__dirname,'../static/admin/plugin-apps.js'),'utf8');

class FakeElement{
 constructor(tag){
  this.tagName=tag.toUpperCase();this.children=[];this.listeners={};this.attributes={};
  this.textContent='';this.className='';this.value='';this.checked=this.hidden=this.disabled=this.open=false;
 }
 get lastChild(){return this.children[this.children.length-1]}
 append(...c){this.children.push(...c)}
 replaceChildren(...c){this.children=c}
 setAttribute(n,v){this.attributes[n]=String(v)}
 addEventListener(e,cb){this.listeners[e]=cb}
 focus(){}
}
const all=(e,ok,found=[])=>{if(ok(e))found.push(e);for(const c of e.children||[])all(c,ok,found);return found};
const text=e=>(e.textContent||'')+(e.children||[]).map(text).join('');

function setup(lang,{confirm=true,devices=[]}={}){
 const from=source.indexOf('  const shareLabels = {'), to=source.indexOf('  function installedControls(app){');
 const elementAt=source.indexOf('  function element(tag, text, className) {');
 assert.ok(from>0&&to>from&&elementAt>0);
 const state={requests:[],messages:[],prompts:[],devices};
 const context=vm.createContext({URL,encodeURIComponent,JSON,Date,Error,state,
  window:{location:{origin:'https://mupibox.local'},confirm:text=>{state.prompts.push(text);return confirm}},
  document:{createElement:t=>new FakeElement(t),createTextNode:t=>({textContent:t,children:[]})},
  lang:()=>lang,tr:key=>key,status:(text,bad)=>state.messages.push([text,!!bad]),
  req:async(url,options={})=>{
   state.requests.push([options.method||'GET',url,options.body?JSON.parse(options.body):null]);
   if(url.endsWith('/web-devices'))return {devices:state.devices};
   if(options.method==='DELETE'){state.devices=state.devices.filter(d=>!url.endsWith('/'+d.id));return null}
   return {url:'https://mupibox.local/plugin-apps/share/community.buecherkiste/join#'+'a'.repeat(64),png:'AA=='};
  }});
 vm.runInContext(source.slice(elementAt,source.indexOf('\n  }\n',elementAt)+5)+source.slice(from,to)+
  ';globalThis.out={appendAppWebShare,webDeviceLabels,shareLabels}',context);
 const panel=new FakeElement('div'),actions=new FakeElement('div');
 const area=context.out.appendAppWebShare(panel,actions,{id:'community.buecherkiste',name:'Books',permissions:['shared-assets']});
 const [files,permanent]=all(panel,e=>e.type==='checkbox');
 return {state,panel,actions,files,permanent,out:context.out,labels:context.out.webDeviceLabels[lang],
  name:all(panel,e=>e.type==='text')[0],area};
}
const device=(id,extra={})=>({id,label:'Kitchen <b>tablet</b>',folders:['books'],created_on:'2026-12-01',last_used_on:'2026-12-18',expires_on:'2027-06-16',...extra});

test('the time-limited pairing stays the default and the choice is not kept',async()=>{
 const ui=setup('en');
 assert.equal(ui.permanent.checked,false);
 const details=all(ui.panel,e=>e.hidden===true);
 assert.equal(details.length,1,'the warning shows only with the choice');
 const show=ui.actions.children[0];
 await show.listeners.click();
 assert.deepEqual(ui.state.requests.pop(),['POST','/api/admin/plugin-apps/community.buecherkiste/web-share',{includeSharedAssets:false}]);
 ui.permanent.checked=true;ui.permanent.listeners.change();
 assert.equal(details[0].hidden,false);
 ui.files.checked=true;ui.name.value='  Kitchen tablet ';
 await show.listeners.click();
 assert.deepEqual(ui.state.requests.pop()[2],{includeSharedAssets:true,permanent:true,label:'Kitchen tablet'});
 assert.equal(ui.permanent.checked,false);
 assert.equal(ui.files.checked,false);
 assert.equal(ui.name.value,'');
 assert.equal(details[0].hidden,true);
});

test('registered browsers load on opening and are revoked one by one',async()=>{
 const ui=setup('de',{devices:[device('1'),device('2',{label:'',folders:[]})]});
 assert.equal(ui.state.requests.length,0,'no request before the list is opened');
 ui.area.open=true;ui.area.listeners.toggle();await new Promise(setImmediate);
 const rows=()=>all(ui.area,e=>e.className==='plugin-app-web-device');
 assert.equal(rows().length,2);
 assert.match(text(rows()[0]),/Kitchen <b>tablet<\/b>.*books.*18\.12\.2026.*16\.6\.2027/);
 assert.match(text(rows()[1]),/Ohne Namen.*keine Ordner/);
 await all(rows()[0],e=>e.tagName==='BUTTON')[0].listeners.click();
 assert.equal(ui.state.prompts.length,1);
 assert.deepEqual(ui.state.requests[1],['DELETE','/api/admin/plugin-apps/community.buecherkiste/web-devices/1',null]);
 assert.equal(rows().length,1);
 await ui.actions.children[1].listeners.click();await new Promise(setImmediate);
 assert.deepEqual(ui.state.requests.slice(-2).map(r=>r[0]),['DELETE','GET'],'the list follows "revoke all"');
});

test('nothing is revoked without confirmation',async()=>{
 const ui=setup('en',{confirm:false,devices:[device('1')]});
 ui.area.open=true;ui.area.listeners.toggle();await new Promise(setImmediate);
 await all(ui.area,e=>e.tagName==='BUTTON')[0].listeners.click();
 assert.ok(!ui.state.requests.some(r=>r[0]==='DELETE'));
});

test('every Admin language has all texts',()=>{
 const {out}=setup('en');
 assert.deepEqual(Object.keys(out.webDeviceLabels).sort(),Object.keys(out.shareLabels).sort());
 for(const [lang,labels] of Object.entries(out.webDeviceLabels)){
  assert.equal(labels.length,out.webDeviceLabels.en.length,lang);
  assert.ok(labels.every(l=>l.trim()),lang);
  if(lang!=='en')labels.forEach((l,i)=>assert.notEqual(l,out.webDeviceLabels.en[i],lang+' '+i));
 }
});
