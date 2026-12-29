'use strict';
// The box as a Bluetooth loudspeaker for a phone: switch, pairing window and
// the paired phones.
(()=>{
 const $=id=>document.getElementById('phone-'+id);
 const panel=$('panel');if(!panel)return;
 const path='/api/admin/phone';
 let data=null,busy=false,opened=false,timer=null,generation=0;
 const tr=(key,fallback,values)=>{let s=t('phone_'+key,fallback);for(const [k,v] of Object.entries(values||{}))s=s.replace('{'+k+'}',v);return s};
 const notice=value=>{$('message').textContent=value};
 function problemText(error){
  const text=error.message||String(error);
  const known={'switch Bluetooth on first':tr('error_bluetooth','Schalte zuerst Bluetooth ein.'),
   'Bluetooth is not available':tr('error_unavailable','Bluetooth ist nicht verfügbar.'),'no Bluetooth adapter':tr('error_unavailable','Bluetooth ist nicht verfügbar.'),
   'too many phones: remove one first':tr('error_full','Es sind schon zu viele Handys gekoppelt. Entferne zuerst eines.'),
   'the phone stream is switched off':tr('error_off','Der Handy-Stream ist ausgeschaltet.'),
   'the box is in standby':tr('error_standby','Die Box ist im Standby.'),'the alarm rings':tr('error_alarm','Der Wecker klingelt gerade.')};
  return known[text]||t(text,text);
 }
 function render(){
  const s=data?.status,pairing=s?.pairing_seconds||0;
  $('enabled').disabled=$('minutes').disabled=busy||!data;
  $('pair').disabled=busy||!data?.enabled||!data?.bluetooth_enabled;
  $('pair').textContent=pairing?tr('pair_stop','Kopplung beenden ({s} s)',{s:pairing}):tr('pair_start','Handy koppeln');
  if(!data){$('list').replaceChildren();$('state').textContent='';return}
  $('enabled').checked=!!data.enabled;$('minutes').value=String(data.pair_minutes);
  $('state').textContent=!data.bluetooth_enabled?tr('state_no_bluetooth','Bluetooth ist ausgeschaltet.'):!data.enabled?tr('state_off','Ausgeschaltet.'):
   pairing?tr('state_pairing','Wähle die Box jetzt in den Bluetooth-Einstellungen des Handys aus.'):
   s.connected?tr('state_connected','Verbunden: {name}',{name:s.name||''}):tr('state_waiting','Bereit. Kein Handy verbunden.');
  $('list').replaceChildren(...(data.phones||[]).map(p=>{
   const text=document.createElement('span');text.textContent=(p.name||p.address)+' · '+p.address;
   const remove=document.createElement('button');remove.type='button';remove.textContent=tr('remove','Entfernen');remove.disabled=busy;
   remove.onclick=()=>{if(window.confirm(tr('remove_confirm','„{name}“ entfernen? Lösche die Box danach auch am Handy aus der Bluetooth-Liste.',{name:p.name||p.address})))send('DELETE','/phones/'+encodeURIComponent(p.address))};
   const row=document.createElement('div');row.className='toolbar';row.append(text,remove);return row;
  }));
 }
 async function refresh(){
  if(!opened||busy)return;const mine=generation;
  try{const next=await request(path,{skipLoginOn401:true});if(opened&&!busy&&mine===generation){data=next;render()}}
  catch(error){if(opened&&!data)notice(problemText(error))}
 }
 async function send(method,suffix,body){
  if(busy)return;busy=true;generation++;render();notice('');
  try{const next=await request(path+suffix,{method,body:body?JSON.stringify(body):undefined});if(opened)data=next}
  catch(error){if(opened)notice(problemText(error))}
  finally{busy=false;if(opened)render()}
 }
 $('enabled').onchange=()=>send('PUT','',{enabled:$('enabled').checked,pair_minutes:Number($('minutes').value)});
 $('minutes').onchange=()=>send('PUT','',{pair_minutes:Number($('minutes').value)});
 $('pair').onclick=()=>send(data?.status?.pairing_seconds?'DELETE':'POST','/pairing');
 function enter(){if(opened)return;opened=true;data=null;notice('');render();refresh();timer=setInterval(()=>{if(!document.hidden)refresh()},3000)}
 function leave(){opened=false;generation++;clearInterval(timer);timer=null;data=null}
 document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='hardware'&&event.detail.subview==='bluetooth')enter();else leave()});
 document.addEventListener('mupibox-admin-ready',()=>{if(!panel.hidden&&!document.querySelector('#hardware-view').hidden)enter()});
 document.addEventListener('mupibox-admin-logout',leave);
 window.addEventListener('pagehide',leave);
})();
