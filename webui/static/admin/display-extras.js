'use strict';
// Small display options of the box.
(()=>{
 const path='/api/admin/display-extras';
 const root=document.getElementById('display-extras-settings');
 const save=document.getElementById('extras-save');
 if(!root||!save)return;
 const fields=()=>[...root.querySelectorAll('[id^="extras-"]:not(button)')];
 const key=field=>field.id.slice('extras-'.length);
 let loaded=false;
 const load=async()=>{
  try{
   const data=await request(path,{skipLoginOn401:true});
   const home=await request('/api/home',{skipLoginOn401:true});
   const tabs=document.getElementById('extras-start_category');
   const language=document.documentElement.lang||'de';
   tabs.replaceChildren(new Option(t('display_extras_start_overview','Übersicht'),''),
    ...(home.categories||[]).map(c=>new Option(c.labels?.[language]||c.labels?.de||c.labels?.en||c.id,c.id)));
   // A stored choice stays selectable while its category is away.
   if(data.start_category&&![...tabs.options].some(o=>o.value===data.start_category))tabs.append(new Option(data.start_category,data.start_category));
   for(const field of fields()){
    const value=data[key(field)];
    if(field.type==='checkbox')field.checked=value===true;else field.value=value??'';
   }
   loaded=true;
  }catch(e){loaded=false}
  save.disabled=!loaded;
 };
 save.disabled=true;
 save.onclick=async()=>{
  // Never overwrite stored settings with a form that was not filled.
  if(!loaded)return;
  const body={};
  for(const field of fields())body[key(field)]=field.type==='checkbox'?field.checked:field.value;
  try{await request(path,{method:'PUT',body:JSON.stringify(body)});message(t('display_extras_saved','Gespeichert.'))}
  catch(e){message(t(e.message,e.message),true)}
 };
 document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='box')void load()});
 // Own pictures: chosen is uploaded.
 const screens=[...document.querySelectorAll('.own-screen')];
 const showScreens=own=>{
  for(const row of screens){
   const slot=row.dataset.slot,img=row.querySelector('img'),remove=row.querySelector('[data-own-remove]');
   img.hidden=remove.hidden=!own[slot];
   if(own[slot])img.src='/api/own-screens/'+slot+'?v='+own[slot];else img.removeAttribute('src');
  }
 };
 for(const row of screens){
  const input=row.querySelector('input'),path='/api/admin/own-screens/'+row.dataset.slot;
  input.onchange=async()=>{
   if(!input.files.length)return;
   const body=new FormData();body.append('image',input.files[0]);
   try{showScreens(await request(path,{method:'POST',body}));message(t('display_extras_saved','Gespeichert.'))}
   catch(e){message(t(e.message,e.message),true)}
   input.value='';
  };
  row.querySelector('[data-own-remove]').onclick=async()=>{
   try{showScreens(await request(path,{method:'DELETE'}))}catch(e){message(t(e.message,e.message),true)}
  };
 }
 document.addEventListener('mupibox-admin-route',event=>{
  if(event.detail.view==='box')request('/api/admin/own-screens',{skipLoginOn401:true}).then(showScreens).catch(()=>{});
 });
 // The supply, as far as the Pi reports it; nothing is shown where it does not.
 const power=document.getElementById('power-status');
 document.addEventListener('mupibox-admin-route',async event=>{
  if(!power||event.detail.subview!=='diagnostics')return;
  power.hidden=true;
  try{
   const report=(await request('/api/system',{skipLoginOn401:true})).power;
   if(!report)return;
   power.textContent=report.now?t('power_now','Gerade Unterspannung – Netzteil oder Kabel liefern zu wenig Strom.')
    :report.since_start?t('power_since_start','Seit dem Start gab es Unterspannung – Netzteil und Kabel prüfen.')
    :t('power_ok','Stromversorgung: zurzeit keine Unterspannung.');
   power.hidden=false;
  }catch(e){}
 });
 document.addEventListener('mupibox-admin-logout',()=>{loaded=false;save.disabled=true});
})();
