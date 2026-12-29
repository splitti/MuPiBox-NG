'use strict';
// The small status display on I2C.
(()=>{
 const path='/api/admin/oled';
 const root=document.getElementById('oled-settings');
 const save=document.getElementById('oled-save');
 if(!root||!save)return;
 const problem=document.getElementById('oled-problem');
 const fields=()=>[...root.querySelectorAll('select[id^="oled-"],input[id^="oled-"]')];
 const key=field=>field.id.slice('oled-'.length);
 const numbers=new Set(['height','address','contrast','night_contrast','sleep_minutes']);
 let loaded=false;
 const show=data=>{
  for(const field of fields()){
   const value=data.settings[key(field)];
   if(field.type==='checkbox')field.checked=value===true;else field.value=String(value??'');
  }
  problem.hidden=!data.problem;
  problem.textContent=data.problem?t('oled_problem','Das Display antwortet nicht. Verkabelung, Adresse und ob I2C eingeschaltet ist prüfen.')+' ('+data.problem+')':'';
 };
 const load=async()=>{
  try{show(await request(path,{skipLoginOn401:true}));loaded=true}catch(e){loaded=false}
  save.disabled=!loaded;
 };
 save.disabled=true;
 save.onclick=async()=>{
  if(!loaded)return;
  const body={};
  for(const field of fields())body[key(field)]=field.type==='checkbox'?field.checked:numbers.has(key(field))?Number(field.value):field.value;
  try{
   show(await request(path,{method:'PUT',body:JSON.stringify(body)}));
   message(t('display_extras_saved','Gespeichert.'));
   // A display that does not answer says so only after it was tried.
   setTimeout(load,2000);
  }catch(e){message(t(e.message,e.message),true)}
 };
 // Own pictures: chosen is uploaded at once.
 const screens=[...root.querySelectorAll('.oled-screen')];
 const pictures='/api/admin/oled/pictures';
 const showScreens=own=>{
  for(const row of screens){
   const slot=row.dataset.slot,img=row.querySelector('img'),remove=row.querySelector('[data-oled-remove]');
   img.hidden=remove.hidden=!own[slot];
   if(own[slot])img.src=pictures+'/'+slot+'?v='+own[slot];else img.removeAttribute('src');
  }
 };
 for(const row of screens){
  const input=row.querySelector('input'),address=pictures+'/'+row.dataset.slot;
  input.onchange=async()=>{
   if(!input.files.length)return;
   const body=new FormData();body.append('image',input.files[0]);
   try{showScreens(await request(address,{method:'POST',body}));message(t('display_extras_saved','Gespeichert.'))}
   catch(e){message(t(e.message,e.message),true)}
   input.value='';
  };
  row.querySelector('[data-oled-remove]').onclick=async()=>{
   try{showScreens(await request(address,{method:'DELETE'}))}catch(e){message(t(e.message,e.message),true)}
  };
 }
 document.addEventListener('mupibox-admin-route',event=>{
  if(event.detail.view==='box')request(pictures,{skipLoginOn401:true}).then(showScreens).catch(()=>{});
 });
 document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='box')void load()});
})();
