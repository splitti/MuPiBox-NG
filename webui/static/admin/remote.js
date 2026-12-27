'use strict';
// Bluetooth remote control: choose a paired input device and give its keys
// the actions of the hardware buttons.
(()=>{
 const $=id=>document.getElementById('remote-'+id);
 const panel=$('panel');if(!panel)return;
 const path='/api/admin/remote';
 const NAMES={28:'OK',103:'↑',108:'↓',105:'←',106:'→',113:'Mute',114:'Vol −',115:'Vol +',158:'Back',163:'⏭',164:'⏯',165:'⏮',172:'Home',200:'Play',201:'Pause'};
 let data=null,timer=null,busy=false,opened=false,edited=false,learning=null,listed='';
 const tr=(key,fallback)=>t('remote_'+key,fallback);
 const notice=value=>{$('message').textContent=value};
 const problemText=e=>t(e.message,e.message);
 function controls(){
  const connected=!!data?.status?.connected&&$('device').value===(data.settings.address||'');
  $('device').disabled=busy||!data;
  $('save').disabled=busy||!data;
  $('learn').disabled=busy||edited&&!connected||!connected;
 }
 function row(code,action){
  const label=document.createElement('label'),name=document.createElement('span'),select=document.createElement('select');
  name.textContent=NAMES[code]||tr('key','Key')+' '+code;
  select.dataset.code=code;
  for(const value of data.actions){const o=document.createElement('option');o.value=value;o.textContent=tr('action_'+value,value);select.append(o)}
  select.value=action;select.onchange=()=>{edited=true};
  label.append(name,select);$('keys').append(label);
  return select;
 }
 function status(){
  const s=data.status,selected=data.settings.address;
  $('status').textContent=!selected?tr('state_off','No remote control selected'):s.connected?tr('state_connected','Connected'):s.blocked?tr('state_blocked','Found, but it cannot be read'):tr('state_waiting','Not connected – press a key to wake it');
 }
 function devices(){
  const chosen=edited?$('device').value:data.settings.address||'';
  const list=[...data.devices];
  if(data.settings.address&&!list.some(d=>d.address===data.settings.address))list.push({address:data.settings.address,name:data.settings.name});
  // Rebuilding would close an open dropdown.
  const key=JSON.stringify(list);
  if(key===listed){$('device').value=chosen;return}
  listed=key;
  const none=document.createElement('option');none.value='';none.textContent=tr('none','None');
  $('device').replaceChildren(none,...list.map(d=>{const o=document.createElement('option');o.value=d.address;o.textContent=(d.name||d.address)+' · '+d.address;o.dataset.name=d.name||'';return o}));
  $('device').value=chosen;
 }
 function render(next,full){
  data=next;status();devices();
  if(full){
   edited=false;$('device').value=data.settings.address||'';
   $('keys').replaceChildren();
   for(const code of Object.keys(data.keys).map(Number).sort((a,b)=>a-b))row(code,data.keys[code]);
  }
  controls();
 }
 async function refresh(full){
  if(busy||!opened)return;
  try{const next=await request(path);if(opened&&!busy)render(next,full||!data)}catch(e){if(opened)notice(problemText(e))}
 }
 $('device').onchange=()=>{edited=true;controls()};
 $('save').onclick=async()=>{
  if(busy)return;busy=true;controls();notice('');
  const option=$('device').selectedOptions[0],keys={};
  for(const select of $('keys').querySelectorAll('select'))keys[select.dataset.code]=select.value;
  try{
   const next=await request(path,{method:'PUT',body:JSON.stringify({address:$('device').value,name:option?.dataset.name||'',keys})});
   if(opened){render(next,true);notice(tr('saved','Saved.'))}
  }catch(e){if(opened)notice(problemText(e))}
  finally{busy=false;controls()}
 };
 $('learn').onclick=async()=>{
  if(busy)return;busy=true;controls();notice(tr('learning','Press a key on the remote control now …'));
  learning=new AbortController();
  try{
   const {code}=await request(path+'/learn',{method:'POST',body:'{}',signal:learning.signal});
   if(!opened)return;
   let select=$('keys').querySelector('select[data-code="'+code+'"]');
   if(!select)select=row(code,'none');
   edited=true;select.focus();notice(tr('learned','Key recognised. Choose its action and save.'));
  }catch(e){if(opened)notice(problemText(e))}
  finally{busy=false;controls()}
 };
 function enter(){
  if(opened)return;opened=true;data=null;listed='';edited=false;notice('');refresh(true);
  timer=setInterval(()=>{if(!document.hidden)refresh(false)},5000);
 }
 function leave(){learning?.abort();opened=false;clearInterval(timer);timer=null;data=null}
 document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='hardware'&&event.detail.subview==='bluetooth')enter();else leave()});
 document.addEventListener('mupibox-admin-ready',()=>{if(!panel.hidden&&!document.querySelector('#hardware-view').hidden)enter()});
 document.addEventListener('mupibox-admin-logout',leave);
 window.addEventListener('pagehide',leave);
})();
