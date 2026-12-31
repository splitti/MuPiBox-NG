'use strict';
// Three buttons on the start page: MuPiBox NG, community apps, DietPi with all
// packages. One click looks for updates and installs them. The details stay
// on the update page.
(()=>{
 const root=document.getElementById('start-updates');if(!root)return;
 const fill=(text,values)=>text.replace(/\{(\w+)\}/g,(all,name)=>name in values?String(values[name]):all);
 const wait=ms=>new Promise(done=>setTimeout(done,ms));
 const rows={},names=['ng','apps','os'];
 for(const name of names)rows[name]={button:document.getElementById('start-update-'+name),state:document.getElementById('start-update-'+name+'-state'),
  bar:document.getElementById('start-update-'+name+'-bar'),more:document.getElementById('start-update-'+name+'-more')};
 let active='',reboot=false,shown=false,visit=0,percent=null;
 const titles={ng:()=>'MuPiBox NG',apps:()=>t('start_updates_apps_title','Community-Apps'),os:()=>t('start_updates_os_title','DietPi und alle Pakete')};
 // The window that asks to wait. It follows the row of the running update.
 function popup(){
  if(typeof setMupiLoading!=='function')return;
  const on=shown&&!!active&&rows[active].state.dataset.kind==='busy';
  if(!on){setMupiLoading('start-update',false);return}
  setMupiLoading('start-update',true,t('start_updates_wait','Bitte warten …'),
   titles[active]()+'\n'+rows[active].state.textContent+'\n\n'+t('start_updates_wait_hint','Schalte die Box nicht aus. Du kannst das Handy weglegen, sie macht allein weiter.'),percent,true,true);
 }
 function say(name,text,kind=''){const r=rows[name];r.state.textContent=text;r.state.dataset.kind=kind;popup()}
 // percent null: it works, but nobody knows how long.
 function bar(name,value){
  const b=rows[name].bar;b.hidden=value===undefined;
  if(Number.isFinite(value))b.value=value;else b.removeAttribute('value');
  percent=Number.isFinite(value)?value:null;popup();
 }
 function lock(){
  for(const name of names)rows[name].button.disabled=!!active;
  rows.os.button.textContent=reboot&&!active?t('start_updates_reboot','Jetzt neu starten'):t('start_updates_os','DietPi aktualisieren');
 }
 const failed=error=>fill(t('start_updates_failed','Hat nicht geklappt: {error}'),{error:error.message||error});
 // The box restarts its services during an update of MuPiBox NG.
 async function patient(url,name,limit=600000){
  for(const since=Date.now();;){
   try{return await request(url)}catch(error){
    // Signed out or refused: waiting does not help.
    if([401,403,428].includes(error?.status)||Date.now()-since>limit)throw error;
    if(name)say(name,t('update_reconnecting','MuPiBox startet Dienste neu – Verbindung wird wiederhergestellt …'),'busy');
    await wait(2000);
   }
  }
 }
 async function followNG(before){
  const url='/api/admin/system/update/status';
  for(let idle=0;;){
   const data=await patient(url,'ng'),status=data.status||{},current=data.current_version||'';
   if(status.state==='running'){
    idle=0;
    const stage=typeof alphaUpdateStageLabel==='function'?alphaUpdateStageLabel(status.stage):'';
    say('ng',stage||t('mupi_loading_updating','MuPiBox wird aktualisiert …'),'busy');bar('ng',Number.isInteger(status.progress)?status.progress:null);
   }else if(status.state==='failed'&&idle>4)throw Error(typeof updateFailureText==='function'?updateFailureText(status):status.error||status.message||'');
   else if(current&&current!==before)return current;
   // Just started: the file still shows the state before this update.
   else if(++idle>30)throw Error(t('start_updates_no_start','Das Update ist nicht gestartet.'));
   await wait(2000);
  }
 }
 async function ng(){
  say('ng',t('start_updates_checking','Suche nach Updates …'),'busy');bar('ng',null);
  const now=await request('/api/admin/system/update/status'),before=now.current_version||'';
  if(now.status?.state!=='running'){
   const found=await request('/api/admin/system/update/check',{method:'POST'});
   if(!found.update_available||!found.release?.version){say('ng',fill(t('start_updates_ng_current','Alles aktuell · {version}'),{version:before}),'ok');return}
   await request('/api/admin/system/update/install',{method:'POST',body:JSON.stringify({version:found.release.version})});
  }
  const version=await followNG(before);
  say('ng',fill(t('start_updates_ng_done','Fertig · {version}. Seite wird neu geladen …'),{version}),'ok');
  bar('ng');await wait(4000);if(shown)location.reload();
 }
 function appsResult(job){
  const items=job?.apps||[],count=state=>items.filter(i=>i.state===state).length;
  const consent=items.filter(i=>i.reason==='permissions').length,left=count('failed')+count('skipped')-consent,parts=[];
  parts.push(fill(t('start_updates_apps_done','{count} aktualisiert'),{count:count('done')}));
  if(consent)parts.push(fill(t('start_updates_apps_consent','{count} noch ohne deine Zustimmung'),{count:consent}));
  if(left)parts.push(fill(t('start_updates_apps_left','{count} nicht aktualisiert'),{count:left}));
  rows.apps.more.hidden=!(consent||left);
  say('apps',parts.join(' · '),consent||left?'warn':'ok');
 }
 async function followApps(job){
  while(job?.state==='running'){
   const ended=job.apps.filter(i=>!['waiting','running'].includes(i.state)).length,now=job.apps.find(i=>i.state==='running');
   say('apps',(now?now.name+' · ':'')+ended+' / '+job.apps.length,'busy');bar('apps',Math.round(100*ended/Math.max(1,job.apps.length)));
   await wait(1500);job=(await patient('/api/admin/plugin-apps/updates/job','apps')).job;
  }
  appsResult(job);
 }
 async function apps(){
  say('apps',t('start_updates_checking','Suche nach Updates …'),'busy');bar('apps',null);rows.apps.more.hidden=true;
  const data=await request('/api/admin/plugin-apps/updates?fresh=1');
  let job=data.job;
  if(job?.state!=='running'){
   const list=(data.apps||[]).filter(a=>a.state==='update');
   if(!list.length){say('apps',data.apps?.length?t('start_updates_current','Alles aktuell'):t('app_updates_none_installed','Keine Community-Apps installiert.'),'ok');return}
   // New permissions are never granted here; such an app keeps its version.
   job=(await request('/api/admin/plugin-apps/updates',{method:'POST',body:JSON.stringify({apps:list.map(a=>({id:a.id,version:a.available,sha256:a.sha256,approved_new_permissions:[]}))})})).job;
  }
  await followApps(job);
 }
 const steps={'dietpi-check':()=>t('start_updates_os_dietpi_check','DietPi wird geprüft …'),'dietpi-install':()=>t('start_updates_os_dietpi_install','DietPi wird aktualisiert …'),
  'packages-check':()=>t('start_updates_os_packages_check','Pakete werden geprüft …'),'packages-install':()=>t('start_updates_os_packages_install','Pakete werden installiert …')};
 function osResult(job){
  rows.os.more.hidden=true;
  if(job.state==='failed'){rows.os.more.hidden=false;say('os',failed(job.error),'error');return}
  const parts=[];
  if(job.dietpi)parts.push('DietPi '+job.dietpi);
  if(job.packages)parts.push(fill(t('start_updates_os_packages','{count} Pakete aktualisiert'),{count:job.packages}));
  if(!parts.length)parts.push(t('start_updates_current','Alles aktuell'));
  if(job.dietpi_unchecked)parts.push(t('start_updates_os_unchecked','DietPi konnte nicht geprüft werden'));
  if(job.held_back)parts.push(t('start_updates_os_held','Einzelne Pakete wurden zur Sicherheit ausgelassen'));
  reboot=!!job.reboot;
  if(reboot)parts.push(t('start_updates_os_reboot_hint','Bitte einmal neu starten'));
  rows.os.more.hidden=!(job.dietpi_unchecked||job.held_back);
  say('os',parts.join(' · '),reboot||!rows.os.more.hidden?'warn':'ok');
 }
 async function followOS(job){
  while(job?.state==='running'){
   say('os',(steps[job.step]||steps['dietpi-check'])(),'busy');bar('os',Number.isInteger(job.progress)?job.progress:null);
   await wait(2000);job=(await patient('/api/admin/system/os-update','os')).job;
  }
  // The core forgets the job when it restarts.
  if(!job)throw Error(t('start_updates_interrupted','Unterbrochen. Bitte noch einmal starten.'));
  osResult(job);
 }
 async function os(){
  if(reboot){await quickPowerAction('reboot');return}
  say('os',steps['dietpi-check'](),'busy');bar('os',null);rows.os.more.hidden=true;
  await followOS((await request('/api/admin/system/os-update',{method:'POST'})).job);
 }
 async function run(name,work){
  if(active)return;active=name;lock();
  try{await work()}catch(error){rows[name].more.hidden=false;say(name,failed(error),'error')}
  finally{bar(name);active='';popup();lock()}
 }
 // The box refuses both without a password, for everybody in the home network.
 function protectedBox(name){
  if(typeof authState==='undefined'||authState.protected!==false)return true;
  say(name,t('start_updates_password','Bitte zuerst ein Passwort für die Verwaltung vergeben.'),'warn');return false;
 }
 async function load(){
  if(active)return;
  const mine=++visit,ask=url=>request(url).catch(()=>null);
  const [ngData,job,osData]=await Promise.all([ask('/api/admin/system/update/status'),ask('/api/admin/plugin-apps/updates/job'),ask('/api/admin/system/os-update')]);
  if(mine!==visit||active)return;
  const candidate=typeof quickUpdateAvailable!=='undefined'&&quickUpdateAvailable?.version;
  if(ngData)say('ng',(ngData.current_version||'')+(candidate?' → '+candidate:''),candidate?'warn':'');
  // Something runs already, perhaps started by another browser.
  if(ngData?.status?.state==='running')return run('ng',async()=>{await followNG(ngData.current_version||'');location.reload()});
  if(job?.job?.state==='running')return run('apps',()=>followApps(job.job));
  if(osData?.job?.state==='running')return run('os',()=>followOS(osData.job));
  if(osData)reboot=false; // the box forgets the job when it restarts
  if(osData?.job)osResult(osData.job);
  else if(osData)say('os',osData.dietpi?'DietPi '+osData.dietpi+(osData.dietpi_available?' → '+osData.dietpi_available:''):'',osData.dietpi_available?'warn':'');
  lock();
 }
 rows.ng.button.onclick=()=>run('ng',ng);
 rows.apps.button.onclick=()=>protectedBox('apps')&&run('apps',apps);
 rows.os.button.onclick=()=>protectedBox('os')&&run('os',os);
 for(const name of names)rows[name].more.onclick=()=>navigateAdmin('maintenance','updates');
 document.addEventListener('mupibox-admin-route',event=>{shown=event.detail.view==='quick';popup();if(shown)void load()});
 document.addEventListener('mupibox-admin-logout',()=>{shown=false;popup()});
 document.addEventListener('mupibox-admin-ready',()=>{if(!document.getElementById('admin-quick-panel').hidden){shown=true;void load()}});
 document.addEventListener('mupibox-admin-locale',()=>{lock();if(shown)void load()});
})();
