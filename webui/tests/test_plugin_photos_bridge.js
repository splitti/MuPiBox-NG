'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const core=fs.readFileSync(path.join(__dirname,'../../internal/server/plugin_apps.go'),'utf8');
const tick=String.fromCharCode(96);
const marker='const pluginAppRunnerScript = '+tick;
const begin=core.indexOf(marker);
assert.notEqual(begin,-1);
const start=begin+marker.length;
const finish=core.indexOf(tick+'\n',start);
assert.notEqual(finish,-1);
const runner=core.slice(start,finish);
const photo='20261105T163201.123456789Z-0123456789abcdef.png';

function setup(touch=true){
 const messages=new Map(),replies=[],requests=[];
 const frame={contentWindow:{postMessage:response=>replies.push(response)},addEventListener:()=>{},src:'',dataset:{}}; // a real <iframe> always has a dataset
 const close={onclick:null,click:()=>{}},status={textContent:''};
 const cameraLive={hidden:true,onclick:null};
 const document={
  body:{dataset:{appId:'community.photobox',entry:'index.html',controller:'false',touch:String(touch),token:'a'.repeat(64)}},
  hidden:false,
  querySelector:id=>({'#game':frame,'#close':close,'#status':status,'#camera-live':cameraLive,'#camera-consent':{hidden:true}})[id],
  addEventListener:()=>{}
 };
 const window={addEventListener:(name,cb)=>messages.set(name,cb)};
 const fetch=async(url,options)=>{
  requests.push({url,options});
  return {
   ok:true,status:200,
   json:async()=>options.method==='GET'?{photos:[{id:photo}]}:{id:photo,ok:true},
   blob:async()=>new Blob(['data'],{type:'image/png'})
  };
 };
 vm.runInNewContext(runner,{window,document,fetch,Blob,location:{hostname:'127.0.0.1',href:''},console,setInterval:()=>{}});
 const send=async(method,payload)=> {
  const seq=replies.length+1;
  await messages.get('message')({source:frame.contentWindow,data:{kind:'mupi.invoke',seq,method,payload}});
  return replies[replies.length-1];
 };
 return {send,replies,requests,frame};
}

test('trusted parent transfers binary Blob and scopes all methods to local session',async()=>{
 const h=setup(true),blob=new Blob(['png bytes'],{type:'image/png'});
 const saved=await h.send('photos.save',{blob});
 assert.equal(saved.data.id,photo);
 assert.equal(h.requests[0].options.body,blob);
 assert.equal(h.requests[0].options.method,'POST');
 assert.equal(h.requests[0].options.headers['X-MuPiBox-Touch-Session'],'a'.repeat(64));
 assert.equal(h.requests[0].url,'/api/plugin-apps/touch/community.photobox/photos');
 const listed=await h.send('photos.list',{});
 assert.equal(listed.data.photos[0].id,photo);
 const read=await h.send('photos.get',{id:photo});
 assert.equal(read.data.blob.type,'image/png');
 const deleted=await h.send('photos.delete',{id:photo});
 assert.equal(deleted.data.ok,true);
 assert.equal(h.requests[3].url,'/api/plugin-apps/touch/community.photobox/photos/'+photo);
 assert.equal(h.requests[3].options.method,'DELETE');
 assert.equal(h.requests.every(request=>request.options.headers['X-MuPiBox-Touch-Session']),true);
});

test('remote preview and untrusted photo IDs cannot access host photo URLs',async()=>{
 const remote=setup(false);
 const denied=await remote.send('photos.list',{});
 assert.match(denied.error,/only on the MuPiBox touchscreen/);
 assert.equal(remote.requests.length,0);
 const local=setup();
 const invalid=await local.send('photos.get',{id:'../../../etc/passwd'});
 assert.match(invalid.error,/invalid photo ID/);
 assert.equal(local.requests.length,0);
});
