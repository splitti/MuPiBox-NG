'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '../../internal/server/plugin_apps.go'), 'utf8');
const marker = 'const pluginAppRunnerScript = `';
const start = source.indexOf(marker);
assert.ok(start >= 0, 'runner missing');
const script = source.slice(start + marker.length, source.indexOf('`\n', start + marker.length));

function runner(touch = true, bridgeError, shared = false, playError) {
 const callbacks = new Map(), replies = [], requests = [], players = [], revoked = [];
 const sound = {hidden:true, onclick:null};
 class Audio {
  constructor(){players.push(this);this.plays=0;this.paused=true}
  async play(){this.plays++;if(playError&&this.plays===1)throw Object.assign(Error('x'),{name:playError});this.paused=false}
  pause(){this.paused=true}
  removeAttribute(){this.src=''}
 }
 const timers = [];
 let held = '';
 let focusCount = 0, reloadCount = 0;
 const restart = {hidden:true, focus:()=>{focusCount++;}};
 const frame = {contentWindow: {postMessage: response => replies.push(response)}, addEventListener: () => {}, src: '', dataset: {}}; // a real <iframe> always has a dataset
 const document = {
  body: {dataset: {appId: 'community.buecherkiste', entry: 'index.html', controller: 'false',
                  touch: String(touch), shared: String(shared), token: 'b'.repeat(64)}},
  hidden: false,
  querySelector: selector => ({
   '#sound': shared ? sound : undefined, '#game': frame, '#status': {textContent: '', setAttribute: () => {}},
   '#session-restart': touch ? restart : undefined,
   '#close': {click:()=>{},onclick:null},
   '#camera-live': {hidden:true}, '#camera-consent': {hidden:true}
  })[selector],
  addEventListener:()=>{}
 };
 const window = {addEventListener: (event, callback) => callbacks.set(event, callback)};
 const fetch = async (url, options) => {
  requests.push({url, options});
  if(held&&url.endsWith(held))await new Promise((_,reject)=>options.signal.addEventListener('abort',()=>reject(Error('aborted'))));
  if(bridgeError==="renewable"){
   if(url.endsWith("/renew"))return {ok:true,status:200,json:async()=>({token:"c".repeat(64)})};
   if(options.headers["X-MuPiBox-Touch-Session"]==="b".repeat(64))return {ok:false,status:403,headers:{get:n=>n==="X-MuPiBox-Touch-Renew"?"1":null},json:async()=>({error:"invalid or expired touch session"})};
  }else if(bridgeError)return {ok:false,status:403,json:async()=>({error:bridgeError})};
  return {ok:true,status:200,
    json: async()=>({entries:[{name:'Ole',path:'books/Ole',isDir:true}],revision:'abc',truncated:false}),
    blob: async()=>new Blob(['{"title":"Ole"}'],{type:'application/json'})};
 };
 vm.runInNewContext(script,{window,document,fetch,Blob,console,Audio,crypto,AbortController,setTimeout:(fn)=>{timers.push(fn)},
   URL:{createObjectURL:()=>'blob:x',revokeObjectURL:url=>revoked.push(url)},
   location:{hostname:'127.0.0.1',href:'',reload:()=>{reloadCount++;}},setInterval:()=>{}});
 const send = async (method,payload) => {
  const seq = replies.length+1;
  await callbacks.get('message')({source:frame.contentWindow,data:{kind:'mupi.invoke',seq,method,payload}});
  return replies[replies.length-1];
 };
 return {hold:value=>{held=value},send,players,revoked,sound,timers,callbacks,requests,restart,focusCount:()=>focusCount,reloadCount:()=>reloadCount};
}

test('SMB list stays inside trusted touch bridge; read uses scoped binary URL',async()=>{
 const instance = runner();
 const listed = await instance.send('shared.list',{path:'books'});
 assert.equal(listed.data.entries[0].name,'Ole');
 assert.equal(instance.requests[0].options.headers['X-MuPiBox-Touch-Session'],'b'.repeat(64));
 assert.equal(instance.requests[0].url,'/api/plugin-apps/touch/community.buecherkiste/bridge');
 const read = await instance.send('shared.read',{path:'books/Ole/book.json'});
 assert.equal(read.data.blob.type,'application/json');
 assert.equal(instance.requests[1].url,
   '/api/plugin-apps/touch/community.buecherkiste/shared/books/Ole/book.json');
 assert.equal(instance.requests[1].options.headers['X-MuPiBox-Touch-Session'],'b'.repeat(64));
});

test('preview cannot read shared files; invalid names never reach the host',async()=>{
 const preview = runner(false);
 const denied = await preview.send('shared.read',{path:'books/Ole/book.json'});
 assert.match(denied.error,/only on the MuPiBox touchscreen/);
 assert.equal(preview.requests.length,0);
 const local = runner(true);
 for(const malicious of ['../../etc/shadow','books//book.json','/etc/shadow','books\\config.json','books/file:one.json']){
  const result = await local.send('shared.read',{path:malicious});
  assert.match(result.error,/invalid shared file path/);
 }
 assert.equal(local.requests.length,0);
});

test('expired touch bridge prompts for an explicit reload without replaying the write',async()=>{
 const instance = runner(true,'invalid or expired touch session');
 const result = await instance.send('storage.set',{key:'day',value:1});
 assert.equal(result.error,'invalid or expired touch session');
 assert.equal(instance.restart.hidden,false);
 assert.equal(instance.focusCount(),1);
 assert.equal(instance.reloadCount(),0);
 assert.equal(instance.requests.length,1);
 instance.restart.onclick();
 assert.equal(instance.reloadCount(),1);
 assert.equal(instance.requests.length,1);
});

test('other bridge denials do not offer a session restart',async()=>{
 const instance = runner(true,'storage permission not granted');
 const result = await instance.send('storage.set',{key:'day',value:1});
 assert.equal(result.error,'storage permission not granted');
 assert.equal(instance.restart.hidden,true);
});

test('paired browser sends the app bridge call only to the scoped session endpoint',async()=>{
 const instance = runner(false, undefined, true);
 await instance.send('storage.get',{key:'example'});
 assert.equal(instance.requests.length,1);
 assert.equal(instance.requests[0].url,'/plugin-apps/share/community.buecherkiste/bridge');
 assert.equal(instance.requests[0].options.headers['X-MuPiBox-Touch-Session'],undefined);
});

test('paired browser reads only through its own scoped endpoint',async()=>{
 const instance=runner(false,undefined,true);
 await instance.send('shared.list',{path:'books'});
 const read=await instance.send('shared.read',{path:'books/Ole/book.json'});
 assert.equal(read.data.blob.type,'application/json');
 assert.equal(instance.requests[1].url,'/plugin-apps/share/community.buecherkiste/shared/books/Ole/book.json');
 assert.equal(instance.requests[1].options.headers['X-MuPiBox-Shared-Read'],'1');
 assert.equal(instance.requests[1].options.headers['X-MuPiBox-Touch-Session'],undefined);
});

test('timer SDK sends commands through the existing touch bridge',async()=>{
 const instance=runner(true);
 await instance.send('timer.set',{slot:1,delaySeconds:60});
 assert.equal(instance.requests[0].url,'/api/plugin-apps/touch/community.buecherkiste/bridge');
 assert.equal(JSON.parse(instance.requests[0].options.body).method,'timer.set');
 assert.equal(instance.requests[0].options.headers['X-MuPiBox-Touch-Session'],'b'.repeat(64));
});

test("expired web session rotates once and retries only the rejected operation",async()=>{
 const instance=runner(true,"renewable");
 const result=await instance.send("storage.set",{key:"day",value:1});
 assert.ok(result.data);
 assert.equal(instance.requests.length,3);
 assert.match(instance.requests[1].url,/\/renew$/);
 assert.equal(instance.requests[2].options.headers["X-MuPiBox-Touch-Session"],"c".repeat(64));
 assert.equal(instance.requests[0].options.body,instance.requests[2].options.body);
 assert.equal(instance.reloadCount(),0);
 await instance.send("storage.get",{key:"day"});
 assert.equal(instance.requests.length,4);
});

test('paired browser plays recordings itself and only after the box agreed',async()=>{
 const i=runner(false,undefined,true);
 const started=await i.send('audio.recording.play',{path:'books/Ole/page1.ogg'});
 assert.deepEqual(i.requests.map(r=>r.url),['/plugin-apps/share/community.buecherkiste/bridge','/plugin-apps/share/community.buecherkiste/shared/books/Ole/page1.ogg']);
 assert.equal(started.data.playing,true);
 const id=started.data.request_id;
 assert.match(id,/^[0-9a-f]{24}$/);
 assert.equal(i.players[0].paused,false);
 assert.equal((await i.send('audio.recording.status',{})).data.state,'playing');
 const waiting=i.send('audio.recording.wait',{request_id:id});
 i.players[0].onended();
 const ended=(await waiting).data;
 assert.deepEqual([ended.state,ended.done],['completed',true]);
 assert.deepEqual(i.revoked,['blob:x']);
 // The next page replaces the running one; a late stop does not reach it.
 const second=(await i.send('audio.recording.play',{path:'books/Ole/page2.ogg'})).data.request_id;
 const third=(await i.send('audio.recording.play',{path:'books/Ole/page3.ogg'})).data.request_id;
 assert.equal(i.players.length,1);
 assert.equal((await i.send('audio.recording.wait',{request_id:second})).data.state,'stopped');
 assert.equal((await i.send('audio.recording.stop',{request_id:second})).data.stopped,false);
 assert.equal(i.players[0].paused,false);
 assert.equal((await i.send('audio.recording.stop',{request_id:third})).data.stopped,true);
 assert.equal(i.players[0].paused,true);
 // Nothing but approval and file goes to the box.
 assert.equal(i.requests.length,6);
 await i.send('audio.recording.play',{path:'books/Ole/page1.ogg'});
 i.callbacks.get('pagehide')();
 assert.equal(i.players[0].paused,true);
});

test('a waiting app hears from a long recording every 15 seconds',async()=>{
 const i=runner(false,undefined,true);
 const id=(await i.send('audio.recording.play',{path:'books/a.ogg'})).data.request_id;
 const waiting=i.send('audio.recording.wait',{request_id:id});
 await Promise.resolve();
 i.timers.splice(0).forEach(fn=>fn());
 const state=(await waiting).data;
 assert.deepEqual([state.state,state.done],['playing',false]);
});

test('a browser that wants a touch first shows the sound button',async()=>{
 const i=runner(false,undefined,true,'NotAllowedError');
 const started=await i.send('audio.recording.play',{path:'books/a.ogg'});
 assert.equal(started.data.playing,true);
 assert.equal(i.sound.hidden,false);
 i.sound.onclick();
 assert.equal(i.sound.hidden,true);
 assert.equal(i.players[0].plays,2);
 assert.equal(i.players[0].paused,false);
});

test('a revoked pairing or an unplayable file is an error',async()=>{
 const revoked=runner(false,'community app session expired or revoked',true);
 assert.match((await revoked.send('audio.recording.play',{path:'books/a.ogg'})).error,/expired or revoked/);
 assert.equal(revoked.players.length,0);
 const broken=runner(false,undefined,true,'NotSupportedError');
 assert.match((await broken.send('audio.recording.play',{path:'books/a.ogg'})).error,/could not be played/);
 assert.equal((await broken.send('audio.recording.status',{})).data.playing,false);
});

test('paired browser speaks itself and the box stays out of it',async()=>{
 const i=runner(false,undefined,true);
 const spoken=(await i.send('tts.speak',{text:'Guten Morgen',after_clip:'assets/a.wav'})).data;
 assert.deepEqual(i.requests.map(r=>r.url),['/plugin-apps/share/community.buecherkiste/speech']);
 assert.equal(i.requests[0].options.body,'{"text":"Guten Morgen"}');
 assert.deepEqual([spoken.speaking,spoken.after_clip_queued],[true,false]);
 const status=(await i.send('tts.status',{})).data;
 assert.deepEqual([status.state,status.speaking,status.request_id],['playing',true,spoken.request_id]);
 assert.equal(status.preRenderingEnabled,false);
 // Speech and recordings share the one player but not their answers.
 assert.equal((await i.send('audio.recording.status',{})).data.playing,false);
 assert.equal((await i.send('audio.recording.stop',{})).data.stopped,false);
 assert.equal(i.players[0].paused,false);
 const waiting=i.send('tts.wait',{request_id:spoken.request_id});
 i.players[0].onended();
 const ended=(await waiting).data;
 assert.deepEqual([ended.state,ended.done],['completed',true]);
 await i.send('tts.speak',{text:'Zweite Seite'});
 await i.send('audio.recording.play',{path:'books/a.ogg'});
 assert.equal(i.players.length,1);
 assert.equal((await i.send('tts.status',{})).data.speaking,false);
 await i.send('tts.speak',{text:'Dritte Seite'});
 assert.equal((await i.send('tts.stop',{})).data.stopped,true);
 assert.equal(i.players[0].paused,true);
});

test('stopped speech is not waited for and the next one starts at once',async()=>{
 const i=runner(false,undefined,true);
 i.hold('/speech');
 const first=i.send('tts.speak',{text:'Erste Seite'});
 await Promise.resolve();
 assert.equal(i.requests[0].options.signal.aborted,false);
 await i.send('tts.stop',{});
 assert.match((await first).error,/stopped/);
 assert.equal(i.requests[0].options.signal.aborted,true);
 i.hold('');
 assert.equal((await i.send('tts.speak',{text:'Zweite Seite'})).data.speaking,true);
 assert.equal(i.requests[1].options.signal.aborted,false);
 assert.equal(i.players[0].paused,false);
});

test('speech the box refuses is an error for the app',async()=>{
 const i=runner(false,'audio permission not granted',true);
 assert.match((await i.send('tts.speak',{text:'a'})).error,/permission not granted/);
 assert.equal(i.players.length,0);
});

test('the display still speaks through the box',async()=>{
 const i=runner(true);
 await i.send('tts.speak',{text:'a'});
 assert.deepEqual(i.requests.map(r=>r.url),['/api/plugin-apps/touch/community.buecherkiste/bridge']);
 assert.equal(i.players.length,0);
});

test('the display still plays through the box',async()=>{
 const i=runner(true);
 await i.send('audio.recording.play',{path:'books/a.ogg'});
 assert.deepEqual(i.requests.map(r=>r.url),['/api/plugin-apps/touch/community.buecherkiste/bridge']);
 assert.equal(i.players.length,0);
});
