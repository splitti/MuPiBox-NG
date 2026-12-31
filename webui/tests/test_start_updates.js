'use strict';
// The three update buttons on the start page: one click looks and installs.
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const source=fs.readFileSync(path.join(__dirname,'../static/admin/start-updates.js'),'utf8');
const URLS={ng:'/api/admin/system/update/',apps:'/api/admin/plugin-apps/updates',os:'/api/admin/system/os-update'};
function page(server,more={}){
 const elements={},handlers={},calls=[],log={reloads:0,reboots:0,popup:[]};
 const document={addEventListener:(type,fn)=>{handlers[type]=fn},
  getElementById:id=>elements[id]||=({textContent:'',dataset:{},hidden:false,disabled:false,removeAttribute(name){delete this[name]}})};
 const request=async(url,options)=>{const method=options?.method||'GET';calls.push([method,url,options?.body&&JSON.parse(options.body)]);return structuredClone(await server(method,url))};
 vm.runInNewContext(source,{document,request,t:(key,fallback)=>fallback,setTimeout:fn=>setImmediate(fn),structuredClone,location:{reload:()=>log.reloads++},
  setMupiLoading:(key,on,message,detail,percent,dismissible,blocking)=>{assert.equal(key,'start-update');log.popup.push(on?{message,detail,percent,dismissible,blocking}:null)},
  navigateAdmin:(...to)=>{log.to=to},quickPowerAction:async action=>{assert.equal(action,'reboot');log.reboots++},...more});
 const at=id=>elements['start-update-'+id];
 return{at,calls,log,handlers,posts:()=>calls.filter(c=>c[0]==='POST'),
  click:async name=>{at(name).onclick();while(['ng','apps','os'].some(n=>at(n).disabled))await new Promise(setImmediate)},
  open:async()=>{handlers['mupibox-admin-route']({detail:{view:'quick'}});for(let i=0;i<40;i++)await new Promise(setImmediate)}};
}

test('MuPiBox NG: nothing new, then an update across the restart of the box',async()=>{
 let release=null,step=0;
 const p=page((method,url)=>{
  if(url.endsWith('/check'))return{update_available:!!release,release};
  if(url.endsWith('/install')){step=1;return{started:true}}
  if(!url.startsWith(URLS.ng))return{};
  if(!step)return{current_version:'1.0',status:{state:'failed',error:'last week'}};
  step++;
  if(step<4)return{current_version:'1.0',status:{state:'failed',error:'last week'}}; // not started yet
  if(step<6)return{current_version:'1.0',status:{state:'running',progress:40}};
  if(step<8)throw Error('offline');
  return{current_version:'1.1',status:{state:'complete'}};
 });
 await p.open();await p.click('ng');
 assert.equal(p.at('ng-state').textContent,'Alles aktuell · 1.0');
 assert.ok(!p.calls.some(c=>c[1].endsWith('/install')));
 release={version:'1.1'};await p.click('ng');
 assert.deepEqual(p.posts().at(-1),['POST',URLS.ng+'install',{version:'1.1'}]);
 assert.match(p.at('ng-state').textContent,/Fertig · 1\.1/);assert.equal(p.log.reloads,1);
});

test('a failed MuPiBox update says why',async()=>{
 let started=false;
 const p=page((method,url)=>url.endsWith('/check')?{update_available:true,release:{version:'2'}}:url.endsWith('/install')?(started=true,{}):
  {current_version:'1',status:{state:started?'failed':'',error:'disk full'}});
 await p.click('ng');
 assert.match(p.at('ng-state').textContent,/Hat nicht geklappt: disk full/);assert.equal(p.log.reloads,0);assert.equal(p.at('ng').disabled,false);
});

test('community apps: new permissions are never granted by the button',async()=>{
 const items=[{id:'a',name:'A',state:'running'},{id:'b',name:'B',state:'waiting'}];let asked=0;
 const p=page((method,url)=>{
  if(method==='POST')return{job:{state:'running',apps:items}};
  if(url.endsWith('/job'))return{job:++asked<2?{state:'running',apps:items}:{state:'finished',apps:[{id:'a',state:'done'},{id:'b',state:'skipped',reason:'permissions'}]}};
  return{apps:[{id:'a',available:'2',sha256:'x',state:'update'},{id:'b',available:'2',sha256:'y',state:'update',new_permissions:['audio']},{id:'c',state:'current'}]};
 });
 await p.click('apps');
 assert.deepEqual(p.posts()[0][2].apps.map(a=>[a.id,a.approved_new_permissions]),[['a',[]],['b',[]]]);
 assert.equal(p.at('apps-state').textContent,'1 aktualisiert · 1 noch ohne deine Zustimmung');
 assert.equal(p.at('apps-more').hidden,false);p.at('apps-more').onclick();assert.deepEqual(p.log.to,['maintenance','updates']);
});

test('DietPi: progress, result, then the same button restarts',async()=>{
 let polls=0;
 const p=page((method,url)=>url!==URLS.os?{}:method==='POST'?{job:{state:'running',step:'dietpi-check'}}:
  {job:p.log.reboots?null:++polls<3?{state:'running',step:'packages-install',progress:50}:{state:'done',dietpi:'10.8.2',packages:7,reboot:true}});
 await p.click('os');
 assert.equal(p.posts().length,1);
 assert.equal(p.at('os-state').textContent,'DietPi 10.8.2 · 7 Pakete aktualisiert · Bitte einmal neu starten');
 assert.equal(p.at('os').textContent,'Jetzt neu starten');
 await p.click('os');assert.equal(p.log.reboots,1);assert.equal(p.posts().length,1);
 await p.open();assert.equal(p.at('os').textContent,'DietPi aktualisieren','after the restart');
});

test('opening the page only looks; a running update is followed',async()=>{
 let polls=0;
 const p=page((method,url)=>url===URLS.os?{dietpi:'10.7.2',job:++polls<3?{state:'running',step:'packages-check'}:{state:'done',packages:0}}:url.startsWith(URLS.ng)?{current_version:'1',status:{state:''}}:{job:null});
 await p.open();
 assert.equal(p.posts().length,0);assert.equal(p.at('os-state').textContent,'Alles aktuell');assert.equal(p.at('ng').disabled,false);
});

test('without an admin password the box is not asked in vain',async()=>{
 const p=page(()=>({}),{authState:{protected:false}});
 await p.click('os');await p.click('apps');
 assert.equal(p.calls.length,0);assert.match(p.at('os-state').textContent,/Passwort/);
});

test('a restart of the core in between is reported',async()=>{
 const p=page((method,url)=>url!==URLS.os?{}:method==='POST'?{job:{state:'running',step:'dietpi-install'}}:{job:null});
 await p.click('os');assert.match(p.at('os-state').textContent,/Unterbrochen/);
});

test('a window asks to wait and closes with the result',async()=>{
 let polls=0,on=false;
 const p=page((method,url)=>url!==URLS.os?{}:method==='POST'?(on=true,{job:{state:'running',step:'dietpi-check'}}):{job:!on?null:++polls<3?{state:'running',step:'packages-install',progress:50}:{state:'done',packages:7,reboot:true}});
 await p.open();await p.click('os');
 const seen=p.log.popup.filter(Boolean);
 assert.ok(seen.length);assert.ok(seen.every(w=>w.message==='Bitte warten …'&&w.blocking&&w.dismissible&&/nicht aus/.test(w.detail)));
 assert.ok(seen.some(w=>w.percent===50&&/Pakete werden installiert/.test(w.detail)));
 assert.equal(p.log.popup.at(-1),null);
 const before=seen.length;await p.click('os');
 assert.equal(p.log.reboots,1);assert.equal(p.log.popup.filter(Boolean).length,before,'the restart question stays visible');
});

test('the window closes on an error, on another page and at the login',async()=>{
 const p=page((method,url)=>{if(url===URLS.os&&method==='POST')throw Error('busy');return{}});
 await p.open();await p.click('os');
 assert.equal(p.log.popup.at(-1),null);assert.match(p.at('os-state').textContent,/busy/);
 for(const [type,detail] of[['mupibox-admin-route',{view:'maintenance'}],['mupibox-admin-logout']]){
  let go;const gate=new Promise(done=>go=done);
  const q=page((method,url)=>url!==URLS.os?{}:method==='POST'?{job:{state:'running',step:'dietpi-check'}}:gate.then(()=>({job:{state:'done',packages:0}})));
  await q.open();q.at('os').onclick();for(let i=0;i<20;i++)await new Promise(setImmediate);
  assert.ok(q.log.popup.at(-1),type);q.handlers[type]({detail});assert.equal(q.log.popup.at(-1),null,type);
  go();while(q.at('os').disabled)await new Promise(setImmediate);
 }
});

test('signed out during an update: no retries for minutes',async()=>{
 let asked=0;
 const p=page((method,url)=>{if(url!==URLS.os)return{};if(method==='POST')return{job:{state:'running',step:'dietpi-check'}};asked++;throw Object.assign(Error('sign in'),{status:401})});
 await p.click('os');assert.equal(asked,1);assert.equal(p.at('os').disabled,false);
});
