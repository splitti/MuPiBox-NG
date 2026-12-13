'use strict';
// The two optional Admin pop-ups are independent of telemetry consent.
(function(){
 const root=document.getElementById('about-notice-settings');
 if(!root)return;
 const donation=document.getElementById('notice-donation-enabled');
 const statistics=document.getElementById('notice-statistics-enabled');
 const save=document.getElementById('notice-settings-save');
 const status=document.getElementById('notice-settings-status');
 let loaded=false;
 const tr=(key,fallback)=>{try{return typeof t==='function'?t(key,fallback):fallback}catch{return fallback}};
 async function request(method,url,body) {
  const opts={method,credentials:'same-origin',headers:{Accept:'application/json'}};
  if(body){opts.headers['Content-Type']='application/json';opts.body=JSON.stringify(body);}
  const res=await fetch(url,opts);
  if(!res.ok)throw new Error('HTTP '+res.status);
  return res.json();
 }
 function update(data) {
  donation.checked=data.donation_popup_enabled!==false;
  statistics.checked=data.statistics_popup_enabled!==false;
  loaded=true;
  donation.disabled=false;statistics.disabled=false;save.disabled=false;
  status.textContent='';
 }
 async function load() {
  try {update(await request('GET','/api/admin/telemetry'));}
  catch (_) {status.textContent=tr('notice_settings_error','Einstellungen konnten nicht geladen werden.');}
 }
 save.addEventListener('click',async()=>{
  if(!loaded)return;
  save.disabled=true;
  status.textContent=tr('notice_settings_saving','Speichere …');
  try {
   const data=await request('PUT','/api/admin/telemetry/notices',{
    donation_popup_enabled:donation.checked,
    statistics_popup_enabled:statistics.checked
   });
   update(data);
   status.textContent=tr('notice_settings_saved','Hinweiseinstellungen gespeichert.');
   document.dispatchEvent(new CustomEvent('mupibox-notice-settings-changed',{detail:data}));
  } catch (_) {save.disabled=false;status.textContent=tr('notice_settings_error','Speichern fehlgeschlagen.');}
 });
 const about=document.getElementById('about-view');
 if(about){
  new MutationObserver(()=>{if(!about.hidden)void load()}).observe(about,{attributes:true,attributeFilter:['hidden']});
  if(!about.hidden)void load();
 }
})();
