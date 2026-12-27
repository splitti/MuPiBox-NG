'use strict';
// Updates of the community apps. The box does the work and knows the progress;
// this page only starts it and shows what the box reports.
(()=>{
 const panel=document.getElementById('app-updates-panel');if(!panel)return;
 const $=id=>document.getElementById('app-updates-'+id);
 const el=(tag,className,text)=>{const n=document.createElement(tag);if(className)n.className=className;if(text!==undefined)n.textContent=text;return n};
 const url='/api/admin/plugin-apps/updates';
 let apps=null,job=null,opened=false,busy=false,timer=null,visit=0;
 const agreed=new Set();
 const running=()=>job?.state==='running';
 const fill=(text,values)=>text.replace(/\{(\w+)\}/g,(all,name)=>name in values?String(values[name]):all);
 const REASONS={
  in_use:()=>t('app_updates_in_use','Open on the box right now. Close the app and update again.'),
  permissions:()=>t('app_updates_needs','Needs new permissions. Agree above, then update again.'),
  not_newer:()=>t('app_updates_not_newer','Already up to date or removed.'),
  not_installed:()=>t('app_updates_not_newer','Already up to date or removed.'),
  incompatible:()=>t('app_updates_incompatible','Does not fit this MuPiBox release.'),
  interrupted:()=>t('app_updates_interrupted','Interrupted by a restart. Update again to continue.'),
  download:()=>t('app_updates_download_failed','Download failed.'),
  install:()=>t('app_updates_install_failed','Installation failed. The old version stays.'),
  settings:()=>t('app_updates_settings_failed','The box could not read or save its settings.')};
 // What parents have to agree to: known from the catalog, or reported by the
 // box after it looked into the package of this version.
 function needs(app){
  const found=job?.apps?.find(item=>item.id===app.id&&item.to===app.available&&item.reason==='permissions');
  return [...new Set([...(app.new_permissions||[]),...(found?.needs||[])])];
 }
 // Bound to the exact list, so that a longer one asks again.
 const consent=app=>[app.id,app.available,...needs(app)].join('\n');
 function privilege(name){
  for(const prefix of ['admin.directory:','directory:'])if(name.startsWith(prefix))
   return fill(t('app_updates_folder','Media folder {name}'),{name:name.slice(prefix.length)});
  return window.mupiPermissionName?window.mupiPermissionName(name):name;
 }
 function renderList(){
  const list=$('list');list.replaceChildren();
  for(const app of (apps||[]).filter(a=>a.state==='update'||a.state==='incompatible')){
   const row=el('li','app-update-row'),head=el('div','app-update-head');
   head.append(el('strong','',app.name),el('span','app-update-version',app.installed+' → '+app.available));row.append(head);
   if(app.state==='incompatible')row.append(el('small','hint',fill(t('app_updates_min_ng','Needs MuPiBox NG {version} or newer.'),{version:app.minNg||'?'})));
   else{
    if(app.in_use)row.append(el('small','hint',t('app_updates_open','Open on the box right now, will be skipped.')));
    const wanted=needs(app);
    if(wanted.length){
     const label=el('label','app-update-consent'),box=el('input');box.type='checkbox';
     const key=consent(app);box.checked=agreed.has(key);box.disabled=busy||running();
     box.onchange=()=>{if(box.checked)agreed.add(key);else agreed.delete(key)};
     label.append(box,el('span','',t('app_updates_allow','Allow new permissions:')+' '+wanted.map(privilege).join(', ')));
     row.append(label);
    }
   }
   list.append(row);
  }
 }
 function renderState(){
  const updates=(apps||[]).filter(a=>a.state==='update').length;
  $('start').textContent=t('app_updates_start','Update all community apps')+(updates?' ('+updates+')':'');
  $('start').disabled=busy||running()||!updates;$('check').disabled=busy||running();
  if(apps)$('state').textContent=!apps.length?t('app_updates_none_installed','No community apps installed.'):
   fill(updates?t('app_updates_available','{updates} of {total} apps have an update.'):t('app_updates_current','All {total} apps are up to date.'),{updates,total:apps.length});
 }
 function renderJob(){
  const items=job?.apps||[],ended=items.filter(i=>!['waiting','running'].includes(i.state));
  const count=state=>items.filter(i=>i.state===state).length;
  $('progress').hidden=!running();$('progress').max=Math.max(1,items.length);$('progress').value=ended.length;
  const now=items.find(i=>i.state==='running');
  const lines=[],result=$('result');result.replaceChildren();
  if(running()){
   $('job').textContent=fill(t('app_updates_progress','{done} of {total} done'),{done:ended.length,total:items.length})+
    (now?' · '+now.name+': '+(now.step==='install'?t('app_updates_installing','installing …'):t('app_updates_downloading','downloading …')):'');
  }else if(job){
   $('job').textContent=new Date(job.finished_at).toLocaleString(document.documentElement.lang||undefined)+' · '+(job.state==='interrupted'?t('app_updates_stopped','Interrupted')+' · ':'')+
    fill(t('app_updates_summary','{done} updated, {skipped} skipped, {failed} failed'),{done:count('done'),skipped:count('skipped'),failed:count('failed')});
  }else $('job').textContent='';
  for(const item of items){
   if(item.state==='skipped'||item.state==='failed'){
    const text=(REASONS[item.reason]||REASONS.install)();
    lines.push([item.state,item.name+': '+text+(item.detail?' ('+item.detail+')':'')]);
   }
   if(item.camera_reset)lines.push([item.state,item.name+': '+t('app_updates_camera','Approve the camera again in the parental controls.')]);
   if(item.symbol_reset)lines.push([item.state,item.name+': '+t('app_updates_symbol','Approve the status bar symbol again, in the settings of the status bar.')]);
   if(item.qt_reset)lines.push([item.state,item.name+': '+t('app_updates_qt','Approve the Qt runtime for the new version, in the app under Community Apps.')]);
  }
  for(const [state,text] of lines){const line=el('li','',text);line.dataset.state=state;result.append(line)}
 }
 const render=()=>{renderJob();renderState();renderList()};
 function follow(){
  clearTimeout(timer);timer=null;
  if(opened&&running())timer=setTimeout(poll,document.hidden?5000:1500);
 }
 async function poll(){
  const mine=visit;
  if(document.hidden){follow();return}
  try{
   const next=(await request(url+'/job')).job;if(mine!==visit)return;
   const before=JSON.stringify(job);job=next;
   if(!running()){render();await load(false);return}
   if(JSON.stringify(job)!==before){renderJob();renderState()}
  }catch(e){if(mine!==visit)return;$('job').textContent=e.message}
  follow();
 }
 async function load(fresh){
  const mine=visit;
  $('state').textContent=t('app_updates_checking','Looking for updates …');
  try{
   const data=await request(url+(fresh?'?fresh=1':''));if(mine!==visit)return;
   apps=data.apps||[];job=data.job;render();
  }catch(e){if(mine!==visit)return;apps=null;render();$('state').textContent=t('app_updates_no_catalog','The app catalog is not available.')+' ('+e.message+')'}
  follow();
 }
 async function start(){
  if(busy||running())return;
  const chosen=(apps||[]).filter(a=>a.state==='update');if(!chosen.length)return;
  const mine=visit;busy=true;render();let error='';
  try{
   const body={apps:chosen.map(a=>({id:a.id,version:a.available,sha256:a.sha256,approved_new_permissions:agreed.has(consent(a))?needs(a):[]}))};
   const data=await request(url,{method:'POST',body:JSON.stringify(body)});if(mine===visit)job=data.job;
  }catch(e){
   error=e.message;
   // Another browser may have started it, or the catalog has changed.
   if(mine===visit)await load(true);
  }finally{busy=false}
  if(mine!==visit)return;
  render();if(error)$('job').textContent=error;follow();
 }
 $('start').onclick=start;
 $('check').onclick=()=>load(true);
 async function enter(){
  if(opened)return;opened=true;const mine=++visit;apps=null;job=null;render();
  // The progress shows at once, also when the catalog is slow or offline.
  try{const data=await request(url+'/job');if(mine!==visit)return;job=data.job;renderJob()}catch{}
  if(mine===visit)await load(false);
 }
 function leave(){opened=false;visit++;clearTimeout(timer);timer=null}
 document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='maintenance'&&event.detail.subview==='updates')enter();else leave()});
 document.addEventListener('mupibox-admin-ready',()=>{if(!document.getElementById('maintenance-view').hidden&&!panel.closest('fieldset').hidden)enter()});
 document.addEventListener('mupibox-admin-logout',()=>{leave();agreed.clear()});
 window.addEventListener('pagehide',leave);
})();
