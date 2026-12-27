// WLED lights: devices, what they do on box events, and which of them apps may
// control. Nothing is loaded until the section is opened.
const wledEventLabels={start:['wled_event_start','Box startet'],shutdown:['wled_event_shutdown','Box schaltet aus'],play:['wled_event_play','Wiedergabe beginnt'],stop:['wled_event_stop','Wiedergabe endet'],standby:['wled_event_standby','Standby'],quiet:['wled_event_quiet','Ruhezeit beginnt'],timer:['wled_event_timer','Sleep-Timer abgelaufen']};
let wledDevices=[],wledEvents=Object.keys(wledEventLabels),wledSaved=new Set();
function wledStatus(text){$('wled-status').textContent=text}
function wledElement(tag,text,type){const e=document.createElement(tag);if(text!==undefined)e.textContent=text;if(type)e.type=type;return e}
function wledButton(label,onclick){
 const b=wledElement('button',label,'button');
 b.onclick=async()=>{b.disabled=true;try{await onclick()}catch(e){wledStatus(e.message)}finally{b.disabled=false}};
 return b
}
function wledInput(label,value,onchange,type='text'){
 const wrap=wledElement('label'),input=wledElement('input',undefined,type);
 if(type==='checkbox'){input.checked=!!value;input.onchange=()=>onchange(input.checked);wrap.className='toggle';wrap.append(input,wledElement('span',label))}
 else{input.value=value??'';input.oninput=()=>onchange(input.value);wrap.append(wledElement('span',label),input)}
 return wrap
}
function wledEventRow(device,event){
 const row=wledElement('label'),select=wledElement('select'),number=wledElement('input',undefined,'number');
 const [key,fallback]=wledEventLabels[event]||[event,event];
 for(const [value,name] of [['',t('wled_action_none','Nichts')],['preset',t('wled_action_preset','Preset')],['on',t('wled_action_on','Einschalten')],['off',t('wled_action_off','Ausschalten')]]){
  const o=wledElement('option',name);o.value=value;select.append(o)
 }
 const action=device.events?.[event];
 select.value=action?.type||'';number.value=action?.preset||'';number.min=1;number.max=250;number.hidden=select.value!=='preset';
 number.title=t('wled_preset_number','Preset-Nummer');
 const store=()=>{
  number.hidden=select.value!=='preset';
  device.events=device.events||{};
  if(!select.value)delete device.events[event];
  else device.events[event]=select.value==='preset'?{type:'preset',preset:Number(number.value)||1}:{type:select.value}
  if(select.value==='preset'&&!number.value)number.value=1
 };
 select.onchange=store;number.oninput=store;
 row.append(wledElement('span',t(key,fallback)),select,number);
 return row
}
function showWledDevices(){
 const root=$('wled-devices');
 root.replaceChildren();
 if(!wledDevices.length)root.append(wledElement('p',t('wled_none','Noch kein Gerät eingerichtet.')));
 for(const device of wledDevices){
  const box=wledElement('fieldset');
  box.append(wledElement('legend',device.name||device.address),
   wledInput(t('wled_name','Name'),device.name,v=>device.name=v),
   wledInput(t('wled_address','IP-Adresse im Heimnetz'),device.address,v=>device.address=v),
   wledInput(t('wled_child','Apps dürfen dieses Gerät steuern'),device.child,v=>device.child=v,'checkbox'));
  for(const event of wledEvents)box.append(wledEventRow(device,event));
  const tools=wledElement('div');tools.className='toolbar';
  const test=on=>async()=>{await request('/api/admin/wled/command',{method:'POST',body:JSON.stringify({id:device.id,on})});wledStatus(t('wled_sent','Gesendet.'))};
  // The server only knows saved devices.
  const on=wledButton(t('wled_test_on','Test: an'),test(true)),off=wledButton(t('wled_test_off','Test: aus'),test(false));
  on.disabled=off.disabled=!wledSaved.has(device.id);
  tools.append(on,off,
   wledButton(t('wled_remove','Gerät entfernen'),async()=>{wledDevices=wledDevices.filter(d=>d!==device);showWledDevices()}));
  box.append(tools);root.append(box)
 }
}
function addWledDevice(address,name){
 if(wledDevices.some(d=>d.address===address))return;
 // Apps see the ID, so it says nothing about the device.
 const id=Array.from(crypto.getRandomValues(new Uint8Array(8)),v=>v.toString(16).padStart(2,'0')).join('');
 wledDevices.push({id,name:name||'WLED',address,child:false,events:{}});
 showWledDevices();
 wledStatus(t('wled_added','Hinzugefügt. Zum Übernehmen speichern.'))
}
async function loadWled(){
 const data=await request('/api/admin/wled');
 wledDevices=data.devices||[];wledEvents=data.events||wledEvents;
 wledSaved=new Set(wledDevices.map(d=>d.id));showWledDevices();
 $('wled-save').disabled=false
}
let wledPageActive=false;
document.addEventListener?.('mupibox-admin-route',event=>{
 const active=event.detail?.view==='smart-home';
 const enter=active&&!wledPageActive;
 wledPageActive=active;
 if(!enter)return;
 $('wled-save').disabled=true;
 loadWled().catch(e=>{wledPageActive=false;wledStatus(e.message)})
});
document.addEventListener?.('mupibox-admin-logout',()=>{wledPageActive=false});
$('wled-add').onclick=async()=>{
 try{
  const data=await request('/api/admin/wled/probe',{method:'POST',body:JSON.stringify({address:$('wled-address').value.trim()})});
  addWledDevice(data.address,data.status?.name);$('wled-address').value=''
 }catch(e){wledStatus(e.message)}
};
$('wled-search').onclick=async()=>{
 const root=$('wled-found');
 root.replaceChildren();wledStatus(t('wled_searching','Suche läuft …'));
 try{
  const found=(await request('/api/admin/wled/discover',{method:'POST',body:'{}'})).devices||[];
  wledStatus(found.length?'':t('wled_not_found','Nichts gefunden. Die IP-Adresse lässt sich auch direkt eingeben.'));
  for(const d of found)root.append(wledButton((d.name||'WLED')+' · '+d.address,async()=>addWledDevice(d.address,d.name)))
 }catch(e){wledStatus(e.message)}
};
$('wled-save').onclick=async()=>{
 try{
  const data=await request('/api/admin/wled',{method:'PUT',body:JSON.stringify({devices:wledDevices})});
  wledDevices=data.devices||[];wledSaved=new Set(wledDevices.map(d=>d.id));showWledDevices();wledStatus(t('wled_saved','Gespeichert.'))
 }catch(e){wledStatus(e.message)}
};
