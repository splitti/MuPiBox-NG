'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const src=fs.readFileSync(path.join(__dirname,'../static/admin/first-run.js'),'utf8');
class Element {
 constructor(tag){this.tag=tag;this.children=[];this.dataset={};this.open=false;this.checked=false}
 append(...items){this.children.push(...items)}
 replaceChildren(){this.children=[]}
 setAttribute(){} addEventListener(){} focus(){} showModal(){this.open=true} close(){this.open=false}
}
function descendants(node){return [node,...node.children.flatMap(descendants)]}
async function test(){
 const nodes=new Map(),calls=[];let active='',loaded=0,dirty=false,confirmed=true,installed=true;
 let permissions=['storage','playback-control'];
 const sha='a'.repeat(64);
 let stored={content_display:{classic_layout:'three',classic_home:false,classic_categories:{kids:'book'}},audio:{startup_volume_percent:35},mupihat:{enabled:true},services:{community_apps:{enabled:false}}};
 const get=id=>{if(!nodes.has(id))nodes.set(id,new Element(id));return nodes.get(id)};
 const clone=v=>JSON.parse(JSON.stringify(v));
 const app='/api/admin/plugin-apps/',appID='community.five-buttons';
 const context={document:{getElementById:get,createElement:tag=>new Element(tag),addEventListener(){}},t:k=>k,authState:{protected:true,authenticated:true},window:{confirm:()=>confirmed},adminHasUnsavedSettings:()=>dirty,message(){},load:async()=>{loaded++},restoreAdminRoute(){},request:async(url,opt)=>{
  const method=opt?.method||'GET',body=opt?.body?JSON.parse(opt.body):undefined;calls.push({url,method,body});
  if(url==='/api/admin/settings'){if(method==='PUT'){stored=clone(body);return {settings:clone(stored)}}return clone(stored)}
  if(url===app+'autostart'){if(method==='PUT')active=body.app_id;return {app_id:active}}
  if(url==='/api/admin/plugin-apps')return {apps:installed?[{id:appID,enabled:true,permissions}]:[]};
  if(url==='/api/admin/community-plugin-catalog/'+appID+'/details')return {id:appID,version:'0.2.0-beta.4',sha256:sha,permissions,permissionReasons:{'media-library-control':'Favorite album'}};
  if(url===app+'catalog/'+appID+'/install'){assert.equal(method,'POST');assert.equal(body.version,'0.2.0-beta.4');assert.equal(body.sha256,sha);assert.deepEqual(body.approved_permissions,permissions);installed=true;return {}}
  if(url===app+appID+'/permissions')return {permissions:Object.fromEntries(permissions.map(p=>[p,true]))};
  if(url===app+'prerequisites')return {webengine:{installed:true}};
  throw Error('Unexpected API '+url)
 }};
 vm.runInNewContext(src,context);
 const open=()=>get('interface-style-open').onclick();
 const getCard=id=>descendants(get('first-run-body')).find(n=>n.dataset.style===id);
 const next=()=>get('first-run-next').onclick();
 dirty=true;await open();assert.equal(get('first-run-dialog').open,false);assert.equal(calls.length,0);dirty=false;
 await open();assert.equal(get('first-run-dialog').open,true);assert.equal(get('first-run-back').hidden,true);assert.equal(get('first-run-skip').hidden,true);
 await getCard('classic').onclick();await next();assert.equal(stored.content_display.classic_home,true);assert.equal(stored.content_display.classic_layout,'three');assert.equal(stored.content_display.classic_categories.kids,'book');assert.equal(stored.audio.startup_volume_percent,35);assert.equal(stored.mupihat.enabled,true);await next();assert.equal(loaded,1);
 await open();await getCard('phonie').onclick();assert.equal(get('first-run-next').disabled,true);const consent=descendants(get('first-run-body')).find(n=>n.type==='checkbox');consent.checked=true;consent.onchange();assert.equal(get('first-run-next').disabled,false);await next();assert.equal(active,appID);assert.equal(stored.content_display.classic_home,false);await next();
 await open();await getCard('ng').onclick();await next();assert.equal(active,'');assert.equal(stored.content_display.classic_home,false);await next();
 installed=false;permissions=['storage','playback-control','media-library-control'];
 await open();await getCard('phonie').onclick();
 assert.equal(get('first-run-next').disabled,true);
 assert(descendants(get('first-run-body')).some(n=>n.textContent?.includes('first_run_perm_album')));
 const newConsent=descendants(get('first-run-body')).find(n=>n.type==='checkbox');newConsent.checked=true;newConsent.onchange();
 assert.equal(get('first-run-next').disabled,false);await next();assert.equal(active,appID);assert.equal(installed,true);await next();
 installed=false;permissions=['storage','playback-control','media-library-control','camera'];
 await open();await getCard('phonie').onclick();assert.equal(get('first-run-next').disabled,true);
 assert.equal(get('first-run-error').textContent,'first_run_changed_permissions');
 assert.equal(descendants(get('first-run-body')).some(n=>n.type==='checkbox'),false);
 await getCard('ng').onclick();await next();await next();
 active='community.other';confirmed=false;await open();await getCard('classic').onclick();await next();assert.equal(active,'community.other');assert.equal(stored.content_display.classic_home,false);assert.equal(get('first-run-error').hidden,false);
 assert(!calls.some(x=>x.url.includes('first-run')||x.url.includes('/audio/')),'Interface-only flow cannot change setup state or hardware');
 console.log('Interface settings: Classic, Phoniebox consent, NG, unrelated autostart protection and hardware preservation OK');
}
test().catch(e=>{console.error(e);process.exitCode=1});
