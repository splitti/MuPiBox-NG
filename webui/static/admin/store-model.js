// What a store card shows. Pure, so that it can be tested without a page.
(function(root){
'use strict';
// The groups of the store, in the order they are offered.
const GROUPS=['streaming','games','learning','audiobooks','smart-home','tools','themes','creative','other'];
// Keys of older catalogs and manifests, shown in the group they belong to now.
const OLD={music:'streaming',information:'tools',entertainment:'other'};
const byPermission={wled:'smart-home',homeassistant:'smart-home',audiobookshelf:'audiobooks',tidal:'streaming'};
const groupKey=value=>{const key=OLD[value]||value;return GROUPS.includes(key)?key:''};
function groupsOf(app,local){
  const listed=[...new Set((Array.isArray(app.storeCategories)?app.storeCategories:[]).map(groupKey).filter(Boolean))];
  // An app for a part of the box belongs where that part is.
  const bound=(local?.permissions||app.permissions||[]).map(p=>byPermission[p]).find(Boolean);
  if(bound)return [bound,...listed.filter(g=>g!==bound&&g!=='tools'&&g!=='other')].slice(0,3);
  if(listed.length)return listed.slice(0,3);
  return [groupKey(app.storeCategory||local?.storeCategory||app.category)||'other'];
}
// One state and one main action for a card. newer(a,b) compares versions.
function cardState({entry,local,official,job,newer}){
  const outdated=!!(official&&local&&newer(entry.version,local.version)>0);
  if(job&&(job.state==='waiting'||job.state==='running'))return {state:'updating',action:''};
  // An installed version stays usable while its update needs a newer box.
  if(entry.incompatible&&!local)return {state:'incompatible',action:''};
  if(!local)return {state:'available',action:'install'};
  if(outdated&&!entry.incompatible)return {state:job&&job.state==='failed'?'error':'update',action:'update'};
  if(local.needs_setup)return {state:'setup',action:'setup'};
  if(!local.enabled)return {state:'disabled',action:'enable'};
  const web=(local.runtime||'web')==='web';
  return {state:'enabled',action:web?'open':''};
}
// Where the settings of an app for a part of the box are.
const SETUP_ROUTES={audiobookshelf:['providers','audiobookshelf'],tidal:['providers','tidal'],links:['providers','links'],wled:['smart-home',''],homeassistant:['smart-home','']};
const setupRoute=app=>(app.permissions||[]).map(p=>SETUP_ROUTES[p]).find(Boolean)||null;
const api={GROUPS,groupsOf,cardState,setupRoute};
if(typeof module==='object'&&module.exports)module.exports=api;else root.mupiStore=api;
})(typeof window==='object'?window:globalThis);
