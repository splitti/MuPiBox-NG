'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

class FakeElement {
  constructor(tag='div',id='') {
    this.tagName=tag.toUpperCase(); this.id=id; this.textContent='';
    this.children=[]; this.listeners={}; this.disabled=false; this.hidden=false;
    this.value=''; this.files=[]; this.attributes=new Map();
    const classes=new Set();
    this.classList={add:c=>classes.add(c), toggle:(c,on)=>on?classes.add(c):classes.delete(c), contains:c=>classes.has(c)};
  }
  setAttribute(name,value){this.attributes.set(name,String(value))}
  append(...els){this.children.push(...els)}
  replaceChildren(...els){this.children=els}
  addEventListener(event,fn){this.listeners[event]=fn}
  click(){return this.listeners.click?.()}
}
class FakeFormData {
  constructor(){this.fields=[]}
  append(...fields){this.fields.push(fields)}
}
const tick=()=>new Promise(resolve=>setTimeout(resolve,35));
function setup(mode){
  const ids=['plugin-apps-catalog','plugin-apps-status','plugin-apps-catalog-status',
    'plugin-apps-refresh','plugin-apps-install','plugin-apps-upload','plugin-apps-prerequisites-status'];
  const elements=Object.fromEntries(ids.map(id=>[id,new FakeElement('div',id)]));
  const events={}; const requests=[];const installed=[];
  const selectedFile={name:'fotospass.mupiapp',size:500};
  elements['plugin-apps-upload'].files=[selectedFile];
  elements['plugin-apps-upload'].value='selected';
  const doc={
    documentElement:{lang:'de'},
    getElementById:id=>elements[id]||null,
    createElement:tag=>new FakeElement(tag),
    addEventListener:(type,fn)=>events[type]=fn
  };
  const respond=(code,body)=>({ok:code>=200&&code<300,status:code,json:async()=>body});
  const fetch=async(url,options={})=>{
    requests.push({url,options});
    if(url==='/api/admin/plugin-apps/prerequisites')return respond(200,{
      webengine:{installed:true},camera:{devices:[],ffmpeg_installed:true,service_user:'mupibox',
        active_video_group:true,configured_video_group:true}});
    if(url==='/api/admin/plugin-apps')return respond(200,{apps:[...installed]});
    if(url==='/api/admin/plugin-apps/catalog')return respond(200,{schema:1,apps:[]});
    if(url==='/api/admin/plugin-apps/inspect'){
      if(mode==='inspect-error')return respond(400,{error:'manifest.json: unknown permission "photos"; did you mean "photo-save"?'});
      return respond(200,{id:'community.fotospass',name:'FotoSpaß',version:'0.2.6',permissions:['camera','photo-save']});
    }
    if(url==='/api/admin/plugin-apps/install'){
      if(mode==='install-error')return respond(400,{error:'manifest.json: unknown permission "photos"; allowed: photo-save'});
      const app={id:'community.fotospass',name:'FotoSpaß',version:'0.2.6',runtime:'web',enabled:true,permissions:['camera','photo-save']};
      if(mode==='success')installed.push(app);
      return respond(201,app);
    }
    return respond(404,{error:'unexpected request '+url});
  };
  const window={addEventListener:(type,fn)=>events[type]=fn,confirm:()=>true,open:()=>{}};
  window.mupiStore=require('../static/admin/store-model.js');
  const code=fs.readFileSync(path.join(__dirname,'../static/admin/plugin-apps.js'),'utf8');
  vm.runInNewContext(code,{window,document:doc,location:{hash:'#providers/plugins'},navigator:{language:'de'},fetch,
    FormData:FakeFormData,console,encodeURIComponent,setTimeout:()=>0},{filename:'plugin-apps.js'});
  return {elements,events,requests,installed};
}
async function execute(mode){
  const ctx=setup(mode); ctx.events.DOMContentLoaded(); await tick();
  await ctx.elements['plugin-apps-install'].click();await tick();
  return ctx;
}
test('invalid manifest fails before install and preserves actionable error',async()=>{
  const ctx=await execute('inspect-error');
  const message=ctx.elements['plugin-apps-status'];
  assert.match(message.textContent,/photos/);
  assert.match(message.textContent,/photo-save/);
  assert.ok(message.classList.contains('error'));
  assert.ok(!ctx.requests.some(r=>r.url==='/api/admin/plugin-apps/install'));
  assert.equal(ctx.installed.length,0);
  assert.equal(ctx.elements['plugin-apps-upload'].value,'selected');
});
test('failed second validation never announces success or refreshes away the error',async()=>{
  const ctx=await execute('install-error');
  const message=ctx.elements['plugin-apps-status'];
  assert.match(message.textContent,/photos/);
  assert.ok(message.classList.contains('error'));
  assert.doesNotMatch(message.textContent,/App installiert|Apps installiert/);
  assert.equal(ctx.installed.length,0);
  assert.equal(ctx.elements['plugin-apps-upload'].value,'selected');
});
test('201 alone is not installation success if app is absent from the installed listing',async()=>{
  const ctx=await execute('missing-listing');
  const message=ctx.elements['plugin-apps-status'];
  assert.match(message.textContent,/nicht bestätigt/);
  assert.ok(message.classList.contains('error'));
  assert.equal(ctx.elements['plugin-apps-upload'].value,'selected');
});
test('valid upload only announces success after app appears in installed listing',async()=>{
  const ctx=await execute('success');
  const message=ctx.elements['plugin-apps-status'];
  assert.equal(message.textContent,'App installiert.');
  assert.ok(!message.classList.contains('error'));
  assert.equal(ctx.installed.length,1);
  assert.equal(ctx.elements['plugin-apps-upload'].value,'');
});
