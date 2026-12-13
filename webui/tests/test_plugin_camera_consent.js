'use strict';
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const source=fs.readFileSync(path.resolve(__dirname,'../../internal/server/plugin_apps.go'),'utf8');
const match=source.match(/const pluginAppRunnerScript = `([\s\S]*?)`\n/);
assert.ok(match,'embedded browser runtime JS missing');
function setup(touch,autoApproved=false){
 const listeners={},requests=[],messages=[];
 const frame={contentWindow:{postMessage:(data)=>messages.push(data)},addEventListener:()=>{},src:'',dataset:{}}; // a real <iframe> always has a dataset
 const elements={
  '#game':frame,'#status':{textContent:''},'#camera-live':{hidden:true,onclick:null},'#camera-consent':{hidden:true},
  '#camera-allow':{onclick:null},'#camera-deny':{onclick:null},'#close':{onclick:null}
 };
 const doc={
  body:{dataset:{appId:'official.webcam-preview',entry:'index.html',controller:'false',touch:String(touch),token:'a'.repeat(64),cameraAuto:String(autoApproved)}},
  querySelector:sel=>elements[sel]||null,
  addEventListener:(type,fn)=>listeners['document.'+type]=fn,
  hidden:false
 };
 const win={addEventListener:(type,fn)=>listeners[type]=fn,close:()=>{},closed:true};
 const fetch=async(url,options)=>{
  requests.push({url,options});
  const body=JSON.parse(options.body);
  if(body.method==='camera.enable')return {ok:true,json:async()=>({enabled:true})};
  if(body.method==='camera.disable')return {ok:true,json:async()=>({enabled:false})};
  if(body.method==='camera.frame')return {ok:true,json:async()=>({image:'data:image/jpeg;base64,/9j/2Q=='})};
  return {ok:true,json:async()=>({devices:[]})};
 };
 vm.runInNewContext(match[1],{window:win,document:doc,fetch,console,location:{hostname:'127.0.0.1'},setInterval:()=>1});
 return {elements,frame,listeners,requests,messages,doc};
}
const tick=()=>new Promise(resolve=>setImmediate(resolve));
test('camera.start waits for a real trusted parent button click, never auto-enables',async()=>{
 const f=setup(true);
 f.listeners.message({source:f.frame.contentWindow,data:{kind:'mupi.invoke',seq:1,method:'camera.start',payload:{id:'video0'}}});
 assert.equal(f.elements['#camera-consent'].hidden,false);
 assert.equal(f.requests.length,0,'webcam enabled without explicit user action');
 assert.equal(typeof f.elements['#camera-allow'].onclick,'function');
 f.elements['#camera-allow'].onclick();await tick();
 assert.equal(f.requests.length,1);
 const body=JSON.parse(f.requests[0].options.body);
 assert.equal(body.method,'camera.enable');
 assert.equal(body.payload.id,'video0');
 assert.equal(body.payload.parental_approved,false);
 assert.equal(f.elements['#camera-live'].hidden,false);
 assert.equal(f.messages.at(-1).kind,'mupi.reply');
 f.listeners.message({source:f.frame.contentWindow,data:{kind:'mupi.invoke',seq:2,method:'camera.capture',payload:{}}});
 await tick();
 assert.equal(JSON.parse(f.requests.at(-1).options.body).method,'camera.frame');
 f.elements['#camera-live'].onclick();await tick();
 assert.equal(JSON.parse(f.requests.at(-1).options.body).method,'camera.disable');
 assert.equal(f.elements['#camera-live'].hidden,true);
});
test('approved app starts camera without a second popup but retains indicator and stop',async()=>{
 const f=setup(true,true);
 f.listeners.message({source:f.frame.contentWindow,data:{kind:'mupi.invoke',seq:6,method:'camera.start',payload:{id:'video0'}}});
 await tick();
 assert.equal(f.elements['#camera-consent'].hidden,true);
 assert.equal(f.requests.length,1);
 const body=JSON.parse(f.requests[0].options.body);
 assert.equal(body.method,'camera.enable');
 assert.equal(body.payload.id,'video0');
 assert.equal(body.payload.parental_approved,true);
 assert.equal(f.elements['#camera-live'].hidden,false);
 f.elements['#camera-live'].onclick();await tick();
 assert.equal(JSON.parse(f.requests.at(-1).options.body).method,'camera.disable');
 assert.equal(f.elements['#camera-live'].hidden,true);
});
test('camera permission may be denied; child cannot call camera.enable directly',async()=>{
 const f=setup(true);
 f.listeners.message({source:f.frame.contentWindow,data:{kind:'mupi.invoke',seq:3,method:'camera.enable',payload:{id:'video0'}}});
 assert.equal(f.requests.length,0,'untrusted iframe invoked privileged method');
 f.listeners.message({source:f.frame.contentWindow,data:{kind:'mupi.invoke',seq:4,method:'camera.start',payload:{id:'video0'}}});
 f.elements['#camera-deny'].onclick();await tick();
 assert.equal(f.requests.length,0);
 assert.match(String(f.messages.at(-1).error),/denied/);
});
test('remote admin preview cannot request box camera',async()=>{
 const f=setup(false);
 f.listeners.message({source:f.frame.contentWindow,data:{kind:'mupi.invoke',seq:5,method:'camera.start',payload:{id:'video0'}}});
 await tick();
 assert.equal(f.requests.length,0);
 assert.match(String(f.messages.at(-1).error),/local MuPiBox touchscreen/);
});
