'use strict';
(function(){
 const root=document.getElementById('telemetry-optin');
 if(!root)return;
 const choice=document.getElementById('telemetry-enabled');
 const save=document.getElementById('telemetry-save');
 const send=document.getElementById('telemetry-send');
 const status=document.getElementById('telemetry-status');
 let loaded=false;
 const tr=(key,fallback)=>{try{return typeof t==='function'?t(key,fallback):fallback}catch{return fallback}};
 function message(text){status.textContent=text;}
 async function request(method,url,body) {
  const opts={method,credentials:'same-origin',headers:{'Accept':'application/json'}};
  if(body){opts.headers['Content-Type']='application/json';opts.body=JSON.stringify(body);}
  const r=await fetch(url,opts);if(!r.ok)throw new Error('HTTP '+r.status);
  return r.json();
 }
 function update(data){
  loaded=true;choice.disabled=false;choice.checked=data.enabled;
  send.disabled=!data.enabled;save.disabled=false;
  if(data.enabled)document.dispatchEvent(new Event('mupibox-statistics-enabled'));
  const parts=[data.enabled?tr('telemetry_active','Aktiviert'):tr('telemetry_inactive','Deaktiviert')];
  if(data.last_report)parts.push(tr('telemetry_last_report','Letzte erfolgreiche Meldung')+': '+new Date(data.last_report).toLocaleString());
  if(data.pending_deletion)parts.push(tr('telemetry_deletion_pending','Löschung wird beim nächsten erfolgreichen Kontakt übertragen'));
  if(data.last_error)parts.push(tr('telemetry_error','Status')+': '+data.last_error);
  message(parts.join(' · '));
 }
 async function load(){
  if(loaded)return;
  try{update(await request('GET','/api/admin/telemetry'))}
  catch(e){message(tr('telemetry_login_needed','Nur nach Administrator-Anmeldung verfügbar.'))}
 }
 save.addEventListener('click',async()=>{
  if(!loaded)return;
  const enabled=choice.checked;
  save.disabled=true;message(tr('telemetry_saving','Speichere Einstellung …'));
  try{update(await request('PUT','/api/admin/telemetry',{enabled}))}
  catch(e){save.disabled=false;message(tr('telemetry_save_failed','Speichern fehlgeschlagen.'));loaded=false;}
 });
 send.addEventListener('click',async()=>{
  send.disabled=true;
  try{await request('POST','/api/admin/telemetry/send');message(tr('telemetry_queued','Meldung wurde zur Übermittlung vorgemerkt.'))}
  catch(e){message(tr('telemetry_save_failed','Anfrage fehlgeschlagen.'))}
  finally{send.disabled=!choice.checked}
 });
 const about=document.getElementById('about-view');
 if(about){
  new MutationObserver(()=>{if(!about.hidden){loaded=false;load()}}).observe(about,{attributes:true,attributeFilter:['hidden']});
  if(!about.hidden)load();
 }
})();
