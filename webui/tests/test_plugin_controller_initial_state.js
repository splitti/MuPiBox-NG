'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const go = fs.readFileSync(path.resolve(__dirname, '../../internal/server/plugin_apps.go'), 'utf8');
const found = go.match(/const pluginAppRunnerScript = `([\s\S]*?)`\n/);
assert.ok(found, 'embedded app runner missing');

function testRunner() {
 const snapshots = [], emitted = [];
 let onFrameLoad;
 const frame = {
  contentWindow: {postMessage: data => emitted.push(data)},
  addEventListener: (event,fn) => {if(event==='load')onFrameLoad=fn}, dataset: {}, src: ''
 };
 const controls = {
  '#game': frame,
  '#status': {textContent: ''},
  '#close': {onclick:null,click:()=>{}},
  '#camera-live': {hidden:true,onclick:null},
  '#camera-consent': {hidden:true},
  '#camera-allow': {onclick:null},
  '#camera-deny': {onclick:null},
 };
 const document = {
  body: {dataset: {appId:'official.klang-memory',entry:'index.html',controller:'true',
                   touch:'true',token:'b'.repeat(64),background:'app'}},
  hidden:false, querySelector: s => controls[s] || null, addEventListener:()=>{}
 };
 const window = {addEventListener:()=>{},close:()=>{},closed:true};
 let poll, clockMs=0;
 const fetch = async () => ({
   ok:true,status:200,json:async () => snapshots.shift()
 });
 vm.runInNewContext(found[1], {
  document,window,fetch,console,
  location:{hostname:'127.0.0.1',href:''},
  setInterval: fn => {poll=fn; return 1;},
  Date: class extends Date { static now() { return clockMs; } }
 });
 onFrameLoad(); // Only loaded apps receive controller events.
 return {
  emitted,
  async snapshot(state) {
   // The upgraded runner polls disconnected pads at most every 400ms.
   // Simulate real elapsed time instead of invoking its 25ms callback
   // repeatedly at the exact same wall-clock instant.
   clockMs+=500;
   snapshots.push(state);
   assert.equal(typeof poll, 'function', 'controller poll not installed');
   await poll();
   // This legacy regression asserts that the original B alias still obeys
   // the initial held-key baseline. New SPRINT/MUSIC edges are tested in
   // their separate contract test.
   return emitted.filter(m=>m.event==='input'&&m.payload.button==='B').map(m=>m.payload.button+':'+m.payload.action);
  }
 };
}

test('already-held B at app start does not cause immediate exit', async () => {
 const runner=testRunner();
 assert.deepEqual(await runner.snapshot({connected:true,sprint:true}),[]);
 assert.deepEqual(await runner.snapshot({connected:true,sprint:true}),[]);
 assert.deepEqual(await runner.snapshot({connected:true,sprint:false}),['B:release']);
 assert.deepEqual(await runner.snapshot({connected:true,sprint:true}),['B:release','B:press']);
});

test('already-held B at later controller connection is not an exit', async () => {
 const runner=testRunner();
 assert.deepEqual(await runner.snapshot({connected:false}),[]);
 assert.deepEqual(await runner.snapshot({connected:true,sprint:true}),[]);
 assert.deepEqual(await runner.snapshot({connected:true,sprint:true}),[]);
 assert.deepEqual(await runner.snapshot({connected:true,sprint:false}),['B:release']);
 assert.deepEqual(await runner.snapshot({connected:true,sprint:true}),['B:release','B:press']);
});