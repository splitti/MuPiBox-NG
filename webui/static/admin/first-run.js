'use strict';
// Uses the existing Admin client and protected APIs; no secrets or setup
// status are written to browser storage. Settings are saved step by step.
(()=>{
 const $w=id=>document.getElementById('first-run-'+id);
 const dialog=$w('dialog');
 if(!dialog)return;
 const appID='community.five-buttons', appPath='/api/admin/plugin-apps/';
 const phoniePermissionKeys={'storage':'perm_storage','playback-control':'perm_playback','media-library-control':'perm_album'};
 function validPhoniePermissions(perms){
  return Array.isArray(perms)&&new Set(perms).size===perms.length&&perms.includes('storage')&&perms.includes('playback-control')&&perms.every(p=>Object.hasOwn(phoniePermissionKeys,p));
 }
 const text=(key)=>t('first_run_'+key);
 const el=(tag,content,cls)=>{const n=document.createElement(tag);if(content)n.textContent=content;if(cls)n.className=cls;return n};
 const put=(url,body)=>request(url,{method:'PUT',body:JSON.stringify(body)});
 const post=(url,body)=>request(url,{method:'POST',body:JSON.stringify(body)});
 let step=2,busy=false,opening=false,choice='',snapshot=null,audio=null,review=null,consented=false,revision=0;
 let card='',hat='',volume=null,report={},restart=false,styleOnly=false,currentStyle='';
 const setError=s=>{$w('error').textContent=s||'';$w('error').hidden=!s};
 const status=s=>{$w('status').textContent=s||''};
 const isClassic=()=>!!snapshot?.content_display?.classic_layout||Object.hasOwn(snapshot?.content_display||{},'classic_home');
 function controls(){
  $w('back').hidden=styleOnly;
  $w('back').disabled=busy||step===2;
  $w('skip').hidden=styleOnly||step===4;
  $w('skip').disabled=busy;
  $w('cancel').disabled=busy;
  $w('next').disabled=busy||(step===2&&(!choice||(choice==='phonie'&&(!review||!consented))));
  $w('next').textContent=styleOnly?(step===4?t('interface_settings_close'):t('interface_settings_apply')):text(step===4?'finish':'next');
  $w('cancel').hidden=styleOnly&&step===4;
  $w('cancel').textContent=styleOnly?t('interface_settings_cancel'):text('cancel');
  $w('body').inert=busy;
 }
 async function working(fn){
  if(busy)return;
  busy=true;setError('');controls();
  try{await fn()}catch(e){if(dialog.open)setError(e.message||text('failed'))}
  finally{busy=false;status('');controls()}
 }
 function line(label,description){
  const row=el('div',null,'first-run-summary-row');
  row.append(el('strong',label),el('span',description));return row
 }
 function render(){
  const b=$w('body');b.replaceChildren();setError('');
  $w('progress').setAttribute('aria-label',text('progress_label'));
  $w('counter').hidden=styleOnly;
  $w('progress').hidden=styleOnly;
  $w('counter').textContent=text('step').replace('{n}',step);
  $w('progress').value=step;
  $w('heading').textContent=styleOnly?t('interface_settings_title'):text(['','','interface','hardware','summary'][step]);
  $w('intro').textContent=styleOnly?(step===2?t('interface_settings_hint'):''):text(['','','interface_hint','hardware_hint','summary_hint'][step]);
  if(step===2)renderStyle(b);
  else if(step===3)renderHardware(b);
  else renderSummary(b);
  controls();
 }
 function renderStyle(b){
  const grid=el('div',null,'first-run-cards');grid.setAttribute('role','group');grid.setAttribute('aria-label',text('interface'));
  for(const [id,title] of [['ng','MuPiBox NG'],['classic','MuPiBox Classic'],['phonie','Phoniebox-Style']]){
   const btn=el('button',null,'first-run-card');btn.type='button';btn.dataset.style=id;btn.setAttribute('aria-pressed',String(choice===id));
   const img=el('img');img.src='/admin/assets/first-run/'+id+'.webp';img.alt=text(id+'_alt');img.width=720;img.height=432;
   const content=el('span',null,'first-run-card-copy');content.append(el('strong',title),el('small',text(id+'_hint')));
   if(id==='classic'&&!isClassic()){btn.disabled=true;content.append(el('small',text('classic_unavailable'),'first-run-note'))}
   btn.append(img,content);
   btn.onclick=async()=>{choice=id;review=null;consented=false;render();if(id==='phonie')await inspectPhonie()};
   grid.append(btn);
  }
  if(styleOnly)b.append(line(t('interface_settings_current'),currentStyle));
  b.append(grid,el('p',text('preview_hint'),'hint'));
  if(choice==='phonie'){
   const box=el('div',null,'first-run-consent');
   if(review){
    box.append(el('strong',text('permissions')));
    const list=el('ul');
    for(const name of review.permissions||[]){
     const reason=review.permissionReasons?.[name]||'';
     const item=el('li',text(phoniePermissionKeys[name]||'permissions')+' ('+name+')');
     if(reason)item.append(el('small',reason));list.append(item)
    }
    for(const name of review.admin?.capabilities||[]){
     const key='admin.'+name;
     const item=el('li',key);
     item.append(el('small',review.permissionReasons?.[key]||text('perm_admin')));
     list.append(item)
    }
    box.append(list);
    const label=el('label',null,'first-run-check');const input=el('input');input.type='checkbox';input.checked=consented;
    input.onchange=()=>{consented=input.checked;controls()};
    label.append(input,el('span',text('consent')));box.append(label)
   }else{
    box.append(el('p',text('inspect_hint')));
    const retry=el('button',text('retry'));retry.type='button';retry.onclick=inspectPhonie;box.append(retry)
   }
   b.append(box)
  }
 }
 async function inspectPhonie(){
  await working(async()=>{
   status(text('loading'));
   const installed=(await request('/api/admin/plugin-apps')).apps||[];
   const existing=installed.find(x=>x.id===appID);
   if(existing){
    const grants=(await request(appPath+appID+'/permissions')).permissions||{};
    if((existing.permissions||[]).some(p=>grants[p]!==true))throw Error(text('revoked'));
    review={...existing,existing:true};
   }else{
    const details=await request('/api/admin/community-plugin-catalog/'+appID+'/details');
    if(details.id!==appID||!details.version||!details.sha256||!Array.isArray(details.permissions))throw Error(text('failed'));
    review=details;
   }
   if(!validPhoniePermissions(review.permissions)) {review=null;throw Error(text('changed_permissions'))}
   render()
  })
 }
 async function saveBox(change){
  const current=await request('/api/admin/settings');
  change(current);
  const result=await put('/api/admin/settings',current);
  snapshot=result.settings||current;
  if((result.restart_required||[]).length)restart=true;
  const warnings=result.runtime_warnings||[];
  if(warnings.length)report.warnings=warnings.map(String).join(' · ');
  return result
 }
 async function applyStyle(){
  if(choice==='classic'&&!isClassic())throw Error(text('classic_unavailable'));
  const current=await request(appPath+'autostart');
  if(current.app_id&&current.app_id!==appID&&choice!=='phonie'){
   if(!window.confirm(text('replace_autostart')))throw Error(text('unchanged'))
  }
  if(choice==='phonie'){
   if(!review||!consented)throw Error(text('consent'));
   const prerequisites=await request(appPath+'prerequisites');
   if(!prerequisites.webengine?.installed){
    if(window.confirm(text('webengine_install'))){
     await post(appPath+'prerequisites/webengine/install',{});
     throw Error(text('webengine_wait'))
    }
    throw Error(text('webengine_required'))
   }
   if(current.app_id&&current.app_id!==appID&&!window.confirm(text('replace_autostart')))throw Error(text('unchanged'));
   status(text('installing'));
   if(!review.existing){
    await post(appPath+'catalog/'+appID+'/install',{version:review.version,sha256:review.sha256,approved_permissions:review.permissions});
    // A retry after an interrupted later step must not reinstall the app.
    review.existing=true
   }
   const installed=(await request('/api/admin/plugin-apps')).apps?.find(x=>x.id===appID);
   if(!installed)throw Error(text('failed'));
   if(!validPhoniePermissions(installed.permissions))throw Error(text('changed_permissions'));
   const grants=(await request(appPath+appID+'/permissions')).permissions||{};
   if((installed.permissions||[]).some(p=>grants[p]!==true))throw Error(text('revoked'));
   if(!installed.enabled)await put(appPath+appID+'/enabled',{enabled:true});
   await saveBox(s=>{s.services.community_apps={...(s.services.community_apps||{}),enabled:true};if(isClassic())s.content_display.classic_home=false});
   await put(appPath+'autostart',{app_id:appID});
   restart=true;report.style='Phoniebox-Style';return
  }
  if(isClassic() && !!snapshot.content_display.classic_home!==(choice==='classic')){
   await saveBox(s=>{s.content_display.classic_home=choice==='classic'});restart=true
  }
  if(current.app_id){await put(appPath+'autostart',{app_id:''});restart=true}
  report.style=choice==='ng'?'MuPiBox NG':'MuPiBox Classic'
 }
 function select(label,values,value,onchange){
  const l=el('label');l.append(el('span',label));
  const s=el('select');for(const [id,name] of values)s.append(new Option(name,id));
  s.value=value;s.onchange=()=>onchange(s.value);l.append(s);return l
 }
 function renderHardware(b){
  const grid=el('div',null,'first-run-fields');
  const hats=[['',text('keep')],['yes',text('hat_yes')],['no',text('hat_no')]];
  grid.append(select(text('hat'),hats,hat,v=>{hat=v;if(card==='mupihat-max98357a'&&hat==='no')card='';render()}));
  grid.append(el('p',audio?.mupihat_detected?text('hat_detected'):text('hat_hint'),'hint'));
  const values=[['',text('keep')]];
  for(const item of audio?.sound_cards||[]){
   if(item.id==='none')continue;
   if(item.id==='mupihat-max98357a'&&hat!=='yes'&&!snapshot?.mupihat?.enabled)continue;
   if(item.id==='mupihat-max98357a'&&hat==='no')continue;
   values.push([item.id,item.name+(item.auto_detected?' · '+text('detected'):'')])
  }
  if(audio&&hat==='yes'&&!values.some(v=>v[0]==='mupihat-max98357a'))values.push(['mupihat-max98357a','MuPiHAT (MAX98357A)']);
  if(!values.some(v=>v[0]===card))card='';
  grid.append(select(text('output'),values,card,v=>{card=v;if(v==='mupihat-max98357a')hat='yes';render()}));
  grid.append(el('p',audio?(values.length>1?text('output_hint'):text('no_outputs')):text('audio_unavailable'),'hint'));
  const test=el('button',text('test'));test.type='button';
  test.disabled=!audio||!card||(card==='mupihat-max98357a'&&!audio.mupihat_detected);
  test.onclick=()=>working(async()=>{await post('/api/admin/audio/test',{sound_card_id:card});$w('hardware-test-result').textContent=text('test_playing')});
  const result=el('span',null,'hint');result.id='first-run-hardware-test-result';grid.append(test,result);
  const v=el('label');v.append(el('span',text('volume')));
  const slider=el('input');slider.type='range';slider.min='0';slider.max='100';
  const fallback=snapshot?.audio?startupVolumePercent(snapshot.audio):30;
  slider.value=volume??fallback;const display=el('output',String(slider.value)+' %');
  slider.oninput=()=>{volume=Number(slider.value);display.textContent=slider.value+' %'};
  v.append(slider,display);grid.append(v,el('p',text('volume_hint'),'hint'));
  b.append(grid)
 }
 async function loadHardware(){
  audio=null;
  try{audio=await request('/api/admin/audio/status')}catch(e){/* optional; skipping remains possible */}
  if(dialog.open&&step===3)render()
 }
 async function applyHardware(){
  if(hat||volume!==null){
   await saveBox(s=>{
    if(hat==='yes'){
     s.mupihat.enabled=true;s.onoff_shim.enabled=false;s.power_button.enabled=false
    }else if(hat==='no'){s.mupihat.enabled=false;s.mupihat.audio_enabled=false}
    if(volume!==null){s.audio.startup_volume_relative=true;s.audio.startup_volume_percent=volume}
   });
   if(hat)report.hat=text(hat==='yes'?'hat_yes':'hat_no');
   if(volume!==null)report.volume=volume+' %'
  }
  if(card){
   status(text('saving'));
   const result=await put('/api/admin/audio/soundcard',{id:card});
   if(result.reboot_required)restart=true;
   report.output=(audio?.sound_cards||[]).find(x=>x.id===card)?.name||card
  }
 }
 function renderSummary(b){
  const box=el('div',null,'first-run-summary');
  if(styleOnly)box.append(line(t('interface_settings_title'),report.style||text('keep')));
  else box.append(line(text('password'),text('password_set')),line(text('interface'),report.style||text('keep')),line(text('hat'),report.hat||text('keep')),line(text('output'),report.output||text('keep')),line(text('volume'),report.volume||text('keep')));
  b.append(box);
  if(restart)b.append(el('p',text('restart'),'first-run-note'));
  if(report.style==='Phoniebox-Style')b.append(el('p',text('phonie_parental'),'hint'));
  if(report.warnings)b.append(el('p',report.warnings,'first-run-note'))
 }
 async function closeWizard(state){
  await put('/api/admin/first-run',{state});
  dialog.close();
  // Refresh Admin forms/baselines from saved values; never leave stale
  // settings ready to overwrite changes made by the wizard.
  await load();
  restoreAdminRoute()
 }
 $w('next').onclick=()=>working(async()=>{
  if(styleOnly){
   if(step===2){await applyStyle();step=4;render()}
   else{dialog.close();await load();restoreAdminRoute()}
   return
  }
  if(step===2){await applyStyle();step=3;render();await loadHardware()}
  else if(step===3){await applyHardware();step=4;render()}
  else await closeWizard('completed')
 });
 $w('skip').onclick=()=>working(async()=>{
  if(step===2){choice='';step=3;render();await loadHardware()}
  else if(step===3){step=4;render()}
 });
 $w('back').onclick=()=>{if(busy||step<=2)return;step--;render()};
 const cancel=()=>{if(busy)return;if(styleOnly){if(step===4)void working(async()=>{dialog.close();await load();restoreAdminRoute()});else void working(async()=>{dialog.close();await load();restoreAdminRoute()});return}if(window.confirm(text('cancel_confirm')))void working(()=>closeWizard('dismissed'))};
 $w('cancel').onclick=cancel;
 dialog.addEventListener('cancel',e=>{e.preventDefault();cancel()});
 async function open(force=false,interfaceOnly=false){
  if(opening||dialog.open)return;opening=true;
  const generation=++revision;
  try{
   if(!authState.protected||!authState.authenticated)return;
   if(!force){const state=await request('/api/admin/first-run');if(!state.pending)return}
   if(interfaceOnly&&typeof settingsSaveQueue!=='undefined')await settingsSaveQueue;
   if(interfaceOnly&&typeof adminHasUnsavedSettings==='function'&&adminHasUnsavedSettings()){message(t('admin_dirty_manual'),true);return}
   snapshot=await request('/api/admin/settings');
   currentStyle='';
   if(interfaceOnly){const active=await request(appPath+'autostart');currentStyle=active.app_id===appID?'Phoniebox-Style':active.app_id|| (snapshot.content_display?.classic_home?'MuPiBox Classic':'MuPiBox NG')}
   if(generation!==revision||!authState.authenticated)return;
   styleOnly=interfaceOnly;step=2;choice='';audio=null;review=null;consented=false;card='';hat='';volume=null;report={};restart=false;
   render();dialog.showModal();$w('heading').focus()
  }catch(e){message(e.message,true)}
  finally{opening=false}
 }
 document.getElementById('interface-style-open').onclick=()=>open(true,true);
 $w('open').onclick=()=>{if(window.confirm(text('manual_confirm')))void open(true)};
 document.addEventListener('mupibox-admin-ready',()=>void open());
 document.addEventListener('mupibox-admin-logout',()=>{revision++;if(dialog.open)dialog.close();review=null});
})();
