'use strict';
(()=>{
 const $=id=>document.getElementById('wireguard-'+id);
 const panel=$('panel');if(!panel)return;
 const path='/api/admin/network/wireguard';
 let status=null, timer=null, busy=false, opened=false;
 const tr=(key,fallback)=>t('wireguard_'+key,fallback);
 const secure=location.protocol==='https:' || ['localhost','127.0.0.1','[::1]'].includes(location.hostname);
 $('secure-hint').hidden=secure;
 const secureURL=new URL(location.href);secureURL.protocol='https:';secureURL.port='8444';secureURL.pathname='/admin/';secureURL.hash='network/wireguard';
 $('https-link').href=secureURL.href;
 const changeButtons=['save','forget','trust','use-nas'];
 function controls(){
  for(const id of changeButtons)$(id).disabled=busy||!secure;
  $('refresh').disabled=busy;
  $('file').disabled=busy||!secure;$('config').disabled=busy||!secure;
  $('activation').disabled=busy||!secure;$('targets').disabled=busy||!secure;
  for(const button of $('homes').querySelectorAll('button'))button.disabled=busy||!secure;
 }
 function notice(value){$('message').textContent=value}
 function line(label,value){
  const node=document.createElement('div');const title=document.createElement('small');const text=document.createElement('strong');
  title.textContent=label;text.textContent=value;node.append(title,text);$('status').append(node);
 }
 function bytes(n){return new Intl.NumberFormat(undefined,{maximumFractionDigits:1}).format((n||0)/1024)+' KiB'}
 function render(s,settings){
  status=s;$('status').replaceChildren();
  line(tr('state','State'),tr('state_'+s.state,s.state||'—'));
  line(tr('stored','Configuration saved'),s.configured?tr('yes','Yes'):tr('no','No'));
  line(tr('tools','WireGuard tools'),s.available?tr('yes','Yes'):tr('no','No'));
  line(tr('handshake','Last handshake'),s.handshake?new Date(s.handshake*1000).toLocaleString():'—');
  line(tr('traffic','Received / sent'),bytes(s.received)+' / '+bytes(s.sent));
  if(s.error)line(tr('error','Error'),s.error);
  const external=$('external-warning');
  const names=(s.external_interfaces||[]).join(', ');
  external.hidden=!names&&!s.external_check_failed&&!s.key_conflict;
  external.textContent=[
   names?tr('external_warning','Existing WireGuard interfaces: use a different client configuration or leave MuPiBox VPN off.')+' ('+names+')':'',
   s.key_conflict?tr('key_conflict','The same client key is already in use. MuPiBox will not start its tunnel.'):'',
   s.external_check_failed?tr('external_check_failed','External WireGuard interface check failed. A new tunnel cannot be started safely.'):''
  ].filter(Boolean).join(' ');
  if(settings){$('activation').value=s.activation||'off';$('mode').value=s.mode||'nas';$('targets').value=(s.targets||[]).join('\n')}
  $('homes').replaceChildren();
  for(const [index,home] of (s.homes||[]).entries()){
   const row=document.createElement('div');const text=document.createElement('span');text.textContent=(home.ssid||'LAN')+' · '+home.gateway+' · '+home.mac;
   const remove=document.createElement('button');remove.type='button';remove.textContent=tr('remove_home','Remove');
   remove.onclick=()=>mutate('/home','DELETE',{index});row.append(text,remove);$('homes').append(row);
  }
  controls();
 }
 async function refresh(settings=false){
  if(busy||!opened)return;
  try{const s=await request(path);if(opened&&!busy)render(s,settings||!status)}catch(e){if(opened)notice(e.message)}
 }
 async function mutate(suffix,method,body){
  if(busy||!secure)return;
  busy=true;controls();notice('');
  try{
   const options={method};if(body!==undefined)options.body=JSON.stringify(body);
   const result=await request(path+suffix,options);
   if(!opened)return;
   render(result,true);
   if(method==='PUT'||(!suffix&&method==='DELETE')){$('config').value='';$('file').value=''}
   notice(tr('saved','Saved. The tunnel status updates automatically.'));
  }catch(e){notice(e.message)}
  finally{busy=false;controls()}
 }
 $('save').onclick=()=>mutate('','PUT',{config:$('config').value,activation:$('activation').value,mode:$('mode').value,targets:$('targets').value.split(/[\s,;]+/).filter(Boolean)});
 $('refresh').onclick=()=>refresh(false);
 $('forget').onclick=()=>{if(confirm(tr('forget_confirm','Delete the saved VPN configuration and trusted networks?')))mutate('','DELETE')};
 $('trust').onclick=()=>mutate('/home','POST');
 $('use-nas').onclick=()=>{$('targets').value=(status?.suggested_targets||[]).join('\n')};
 $('file').onchange=async()=>{
  const file=$('file').files[0];if(!file)return;
  try{
   if(file.type.startsWith('image/')){
    if(!('BarcodeDetector' in window)||file.size>8*1024*1024)throw new Error(tr('qr_unavailable','QR image import is unavailable in this browser. Use the .conf file.'));
    const bitmap=await createImageBitmap(file);
    try{
     if(bitmap.width*bitmap.height>16000000)throw new Error(tr('qr_unavailable','QR image is too large.'));
     const codes=await new BarcodeDetector({formats:['qr_code']}).detect(bitmap);
     if(codes.length!==1||codes[0].rawValue.length>32768)throw new Error(tr('qr_invalid','No single valid QR code found.'));
     if(opened)$('config').value=codes[0].rawValue;
    }finally{bitmap.close()}
   }else{
    if(file.size>32768)throw new Error(tr('file_large','Configuration file is too large.'));
    const value=await file.text();if(opened)$('config').value=value;
   }
   notice('');
  }catch(e){notice(e.message)}
  finally{$('file').value=''}
 };
 function enter(){
  if(opened)return;opened=true;status=null;notice('');refresh(true);
  timer=setInterval(()=>{if(!document.hidden)refresh(false)},5000);
 }
 function leave(){opened=false;clearInterval(timer);timer=null;$('config').value='';$('file').value='';status=null}
 document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='network'&&event.detail.subview==='wireguard')enter();else leave()});
 document.addEventListener('mupibox-admin-ready',()=>{if(!panel.hidden&&!document.querySelector('#network-view').hidden)enter()});
 document.addEventListener('mupibox-admin-logout',leave);
 window.addEventListener('pagehide',leave);
 controls();
})();
