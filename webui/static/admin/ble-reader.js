'use strict';
// The wireless card reader of MuPiBox Classic.
(()=>{
 const path='/api/admin/rfid/ble';
 const enabled=document.getElementById('ble-reader-enabled');
 const key=document.getElementById('ble-reader-key');
 const save=document.getElementById('ble-reader-save');
 const line=document.getElementById('ble-reader-status');
 if(!enabled||!key||!save||!line)return;
 let loaded=false,keySet=false,timer=0;
 const showStatus=data=>{
  keySet=data.key_set;
  key.placeholder=keySet?t('ble_reader_key_kept','Gespeichert – leer lassen, um ihn zu behalten'):'';
  const parts=[];
  if(data.enabled){
   if(data.problem==='bluetooth')parts.push(t('ble_reader_bluetooth_off','Bluetooth ist aus oder antwortet nicht.'));
   else if(data.problem==='bus')parts.push(t('ble_reader_no_bus','Der Bluetooth-Dienst ist nicht erreichbar.'));
   else if(data.listening)parts.push(t('ble_reader_listening','Die Box hört zu.'));
   if(data.last_heard)parts.push(t('ble_reader_last_heard','Zuletzt gehört:')+' '+new Date(data.last_heard).toLocaleString(document.documentElement.lang||'de'));
   if(data.battery)parts.push(t('ble_reader_battery','Akku des Lesers:')+' '+data.battery+' %');
  }
  line.textContent=parts.join(' · ');
 };
 const poll=async()=>{
  clearTimeout(timer);
  // Only while the page is looked at.
  if(!line.offsetParent)return;
  try{showStatus(await request(path,{skipLoginOn401:true}))}catch(e){}
  timer=setTimeout(poll,5000);
 };
 const load=async()=>{
  try{
   const data=await request(path,{skipLoginOn401:true});
   enabled.checked=data.enabled;key.value='';showStatus(data);loaded=true;
  }catch(e){loaded=false}
  save.disabled=!loaded;
  clearTimeout(timer);timer=setTimeout(poll,2000);
 };
 save.disabled=true;
 document.getElementById('ble-reader-new-key').onclick=()=>{
  key.value=[...crypto.getRandomValues(new Uint8Array(16))].map(b=>b.toString(16).padStart(2,'0')).join('');
  message(t('ble_reader_copy_key','Diesen Schlüssel jetzt in die config.h des Lesers kopieren, dann speichern.'));
 };
 save.onclick=async()=>{
  if(!loaded)return;
  try{
   showStatus(await request(path,{method:'PUT',body:JSON.stringify({enabled:enabled.checked,key:key.value.trim()})}));
   key.value='';message(t('display_extras_saved','Gespeichert.'));
   clearTimeout(timer);timer=setTimeout(poll,1500);
  }catch(e){message(t(e.message,e.message),true)}
 };
 document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='hardware'&&event.detail.subview==='rfid')void load();else clearTimeout(timer)});
})();
