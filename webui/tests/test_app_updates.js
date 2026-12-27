'use strict';
// The page for updating all community apps: what it sends, what it shows, and
// that it only follows a job of the box.
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const source=fs.readFileSync(path.join(__dirname,'../static/admin/app-updates.js'),'utf8');
class Element{
 constructor(tag='div'){this.tag=tag;this.children=[];this.dataset={};this.textContent='';this.hidden=false;this.disabled=false}
 append(...c){this.children.push(...c)}
 replaceChildren(...c){this.children=c}
}
const text=e=>[e.textContent,...e.children.map(text)].join(' ');
const find=(e,p)=>p(e)?e:e.children.map(c=>find(c,p)).find(Boolean);
const settle=async()=>{for(let i=0;i<20;i++)await Promise.resolve()};
function page(server){
 const elements={},handlers={},timers=[],calls=[];
 const document={documentElement:{lang:'en'},hidden:false,createElement:tag=>new Element(tag),
  getElementById:id=>elements[id]||=new Element(),addEventListener:(type,fn)=>{handlers[type]=fn}};
 const window={addEventListener:()=>{},mupiPermissionName:name=>'<'+name+'>'};
 const request=async(url,options)=>{calls.push([options?.method||'GET',url,options?.body&&JSON.parse(options.body)]);return structuredClone(server(url,options))};
 vm.runInNewContext(source,{document,window,request,t:(key,fallback)=>fallback,setTimeout:fn=>timers.push(fn),clearTimeout:()=>{timers.length=0},structuredClone});
 const at=id=>elements['app-updates-'+id];
 const route=(view,subview)=>handlers['mupibox-admin-route']({detail:{view,subview}});
 return{at,route,calls,timers,document,tick:async()=>{timers.shift()();await settle()}};
}
const app=(id,more)=>({id,name:id.toUpperCase(),installed:'1.0.0',available:'1.1.0',sha256:'x',state:'update',enabled:true,...more});
const item=(id,state,more)=>({id,name:id.toUpperCase(),from:'1.0.0',to:'1.1.0',state,...more});

test('approvals belong to one app, and the box is asked only while a job runs',async()=>{
 let job=null,apps=[app('a'),app('b',{new_permissions:['audio']}),app('c',{state:'incompatible',minNg:'1.3.0'}),app('d',{state:'current'})];
 const p=page((url,options)=>{
  if(options?.method==='POST')job={state:'running',apps:[item('a','running',{step:'download'}),item('b','waiting')]};
  return url.endsWith('/job')||options?.method==='POST'?{job}:{apps,job};
 });
 p.route('maintenance','updates');await settle();
 assert.match(text(p.at('state')),/2 of 4 apps have an update/);
 assert.match(text(p.at('list')),/A 1\.0\.0 → 1\.1\.0.*<audio>.*Needs MuPiBox NG 1\.3\.0/);
 assert.equal(p.timers.length,0,'nothing to follow');
 const box=find(p.at('list'),e=>e.type==='checkbox');
 p.at('start').onclick();await settle();
 assert.deepEqual(p.calls.at(-1)[2].apps.map(a=>[a.id,a.approved_new_permissions]),[['a',[]],['b',[]]],'no approval by default');
 assert.ok(box);assert.equal(p.at('start').disabled,true);
 assert.match(p.at('job').textContent,/0 of 2 done · A: downloading/);
 job.apps[0]=item('a','done');job.apps[1]=item('b','running',{step:'install'});await p.tick();
 assert.equal(p.at('progress').value,1);assert.equal(p.at('progress').max,2);
 assert.match(p.at('job').textContent,/1 of 2 done · B: installing/);
 job={state:'finished',finished_at:'2026-12-25T12:00:00Z',apps:[item('a','done',{camera_reset:true,qt_reset:true,symbol_reset:true}),item('b','skipped',{reason:'permissions',needs:['audio','admin.files.write']})]};
 apps=apps.map(a=>a.id==='a'?{...a,state:'current'}:a);await p.tick();
 assert.equal(p.timers.length,0,'stops with the job');
 assert.match(p.at('job').textContent,/1 updated, 1 skipped, 0 failed/);
 assert.match(text(p.at('result')),/A: Approve the camera.*A: Approve the status bar.*A: Approve the Qt runtime.*B: Needs new permissions/);
 // The box found an Admin function in the package: now it can be agreed to.
 const wanted=find(p.at('list'),e=>e.type==='checkbox');
 assert.match(text(p.at('list')),/<audio>, <admin\.files\.write>/);
 wanted.checked=true;wanted.onchange();p.at('start').onclick();await settle();
 assert.deepEqual(p.calls.at(-1)[2].apps,[{id:'b',version:'1.1.0',sha256:'x',approved_new_permissions:['audio','admin.files.write']}]);
});

test('a job of another browser shows without the catalog; leaving the page ends the questions',async()=>{
 const job={state:'running',apps:[item('a','running',{step:'install'})]};
 const p=page(url=>{if(!url.endsWith('/job'))throw Error('offline');return{job}});
 p.route('maintenance','updates');await settle();
 assert.match(p.at('job').textContent,/A: installing/);
 assert.match(p.at('state').textContent,/not available.*offline/);
 assert.equal(p.timers.length,1);
 p.document.hidden=true;const before=p.calls.length;await p.tick();
 assert.equal(p.calls.length,before,'a hidden page does not ask');
 p.route('quick','');assert.equal(p.timers.length,0);
});

test('a refused start says why and loads the current state',async()=>{
 const p=page((url,options)=>{if(options?.method==='POST')throw Error('a MuPiBox update is running');return{apps:[app('a')],job:null}});
 p.route('maintenance','updates');await settle();
 p.at('start').onclick();await settle();
 assert.equal(p.at('job').textContent,'a MuPiBox update is running');
 assert.deepEqual(p.calls.at(-1).slice(0,2),['GET','/api/admin/plugin-apps/updates?fresh=1']);
 assert.equal(p.at('start').disabled,false);
});
