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

function runner(touch = true) {
 const callbacks = new Map(), replies = [], requests = [];
 const frame = {contentWindow: {postMessage: response => replies.push(response)}, addEventListener: () => {}, src: '', dataset: {}}; // a real <iframe> always has a dataset
 const document = {
  body: {dataset: {appId: 'community.buecherkiste', entry: 'index.html', controller: 'false',
                  touch: String(touch), token: 'b'.repeat(64)}},
  hidden: false,
  querySelector: selector => ({
   '#game': frame, '#status': {textContent: ''},
   '#close': {click:()=>{},onclick:null},
   '#camera-live': {hidden:true}, '#camera-consent': {hidden:true}
  })[selector],
  addEventListener:()=>{}
 };
 const window = {addEventListener: (event, callback) => callbacks.set(event, callback)};
 const fetch = async (url, options) => {
  requests.push({url, options});
  return {ok:true,status:200,
    json: async()=>({entries:[{name:'Ole',path:'books/Ole',isDir:true}],revision:'abc',truncated:false}),
    blob: async()=>new Blob(['{"title":"Ole"}'],{type:'application/json'})};
 };
 vm.runInNewContext(script,{window,document,fetch,Blob,console,
   location:{hostname:'127.0.0.1',href:''},setInterval:()=>{}});
 const send = async (method,payload) => {
  const seq = replies.length+1;
  await callbacks.get('message')({source:frame.contentWindow,data:{kind:'mupi.invoke',seq,method,payload}});
  return replies[replies.length-1];
 };
 return {send,requests};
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
