'use strict';
// Network overview. It only reads; network-control.js adds the switches.
(()=>{
 const panel=document.getElementById('netstatus-panel');if(!panel)return;
 const $=id=>document.getElementById('netstatus-'+id);
 let data=null,timer=null,opened=false,checking=false;
 let shown={};
 const unfolded=new Set();
 const tr=(key,fallback)=>t('netstatus_'+key,fallback);
 const el=(tag,className,text)=>{const n=document.createElement(tag);if(className)n.className=className;if(text!==undefined)n.textContent=text;return n};
 const when=value=>new Date(value).toLocaleTimeString();
 // Drawn here: symbol fonts are missing on some devices.
 const ICONS={
  wifi:'M2 8.8a15 15 0 0 1 20 0M5 12.6a10 10 0 0 1 14 0M8.5 16.2a5 5 0 0 1 7 0M12 20h.01',
  ethernet:'M4 4h16v12h-4v4H8v-4H4zM8 4v5M12 4v5M16 4v5',
  vpn:'M5 11h14v10H5zM8 11V7a4 4 0 0 1 8 0v4',
  virtual:'M4 4h10v10H4zM10 10h10v10H10z',
  copy:'M9 9h11v11H9zM5 15H4V4h11v1'};
 function icon(name){
  const svg=document.createElementNS('http://www.w3.org/2000/svg','svg'),path=document.createElementNS(svg.namespaceURI,'path');
  svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('class','netstatus-icon');svg.setAttribute('aria-hidden','true');
  path.setAttribute('d',ICONS[name]||ICONS.virtual);svg.append(path);return svg;
 }
 async function copy(value){
  if(window.isSecureContext&&navigator.clipboard?.writeText){try{await navigator.clipboard.writeText(value);return true}catch(_){}}
  const area=el('textarea');area.value=value;area.setAttribute('readonly','');area.style.position='fixed';area.style.opacity='0';
  document.body.append(area);area.select();let ok=false;try{ok=document.execCommand('copy')}catch(_){}area.remove();return ok;
 }
 function row(list,label,value,copyValue){
  if(value===undefined||value===null||value==='')value=tr('unknown','Not available');
  const term=el('dt','',label),text=el('dd');text.append(el('span','',String(value)));
  if(copyValue){
   const button=el('button','netstatus-copy');button.append(icon('copy'));button.type='button';button.title=tr('copy','Copy');button.setAttribute('aria-label',tr('copy','Copy')+': '+label);
   button.onclick=async()=>{$('message').textContent=await copy(copyValue)?tr('copied','Copied.'):tr('copy_failed','Copying is not possible in this browser.')};
   text.append(button);
  }
  list.append(term,text);
 }
 const method=value=>value?tr('method_'+value,value):tr('method_unknown','not determinable');
 function addresses(list,label,items){
  if(!items.length){row(list,label,'');return}
  for(const a of items)row(list,label,a.address+(a.scope==='global'?' · '+method(a.method):' · '+tr('link_local','link-local')),a.address.split('/')[0]);
 }
 function card(a){
  const box=el('article','netstatus-card');box.dataset.state=a.state;
  const head=el('div','netstatus-head');
  const title=el('div');title.append(el('strong','',tr('type_'+a.type,a.type)+(a.bus==='usb'?' (USB)':'')),el('small','',a.name));
  head.append(icon(a.type),title,el('span','netstatus-badge',tr('state_'+a.state,a.state)));
  if(a.active)head.append(el('span','netstatus-badge netstatus-active',tr('active','Active')));
  const list=el('dl');
  if(a.wifi){
   const w=a.wifi;
   row(list,tr('ssid','Wi-Fi network'),w.ssid);
   row(list,tr('signal','Signal'),w.signal_dbm===undefined?'':w.signal_dbm+' dBm · '+tr('signal_'+(w.signal_dbm>=-60?'good':w.signal_dbm>=-72?'fair':'weak'),''));
   row(list,tr('band','Band / channel'),w.band?w.band+' · '+w.channel:'');
  }
  addresses(list,'IPv4',a.ipv4);
  row(list,tr('gateway','Gateway'),a.gateway||'',a.gateway);
  // What a parent rarely needs stays folded away.
  const more=el('details','netstatus-more'),rest=el('dl');
  more.open=unfolded.has(a.name);more.ontoggle=()=>{more.open?unfolded.add(a.name):unfolded.delete(a.name)};
  more.append(el('summary','',tr('details','Technical details')),rest);
  addresses(rest,'IPv6',a.ipv6);
  if(a.gateway6)row(rest,tr('gateway','Gateway')+' IPv6',a.gateway6,a.gateway6);
  row(rest,tr('mac','MAC address'),a.mac||'',a.mac);
  if(a.wifi)row(rest,tr('rate','Data rate'),a.wifi.tx_mbit?'↑ '+a.wifi.tx_mbit+' · ↓ '+(a.wifi.rx_mbit||'—')+' Mbit/s':'');
  if(a.type==='ethernet')row(rest,tr('speed','Link speed'),a.speed_mbit?a.speed_mbit+' Mbit/s':'');
  row(rest,'MTU',a.mtu||'');
  box.append(head,list,more);if(a.physical)window.MuPiNetControl?.decorate(box,a);return box;
 }
 function check(label,ok,text){
  const item=el('div','netstatus-check');item.dataset.ok=ok===null?'unknown':ok?'yes':'no';
  item.append(el('small','',label),el('strong','',text));$('checks').append(item);
 }
 function renderChecks(){
  const physical=data.adapters.filter(a=>a.physical);
  const linked=physical.some(a=>a.state==='connected'),routed=data.default_routes.length>0;
  // The box sends a result only while it is still current.
  const fresh=data.check||null;
  const internet=fresh?fresh.internet:data.internet==='online'?true:data.internet==='offline'?false:null;
  $('checks').replaceChildren();
  check(tr('check_link','Network connection'),linked,linked?tr('yes','Yes'):tr('no','No'));
  check(tr('check_route','Default route'),routed,routed?tr('yes','Yes'):tr('no','No'));
  check('DNS',fresh?fresh.dns:null,fresh?(fresh.dns?tr('works','Works'):tr('fails','Fails')):tr('not_checked','Not checked'));
  check(tr('check_internet','Internet'),internet,internet===null?tr('not_checked','Not checked'):internet?tr('reachable','Reachable'):tr('unreachable','Not reachable'));
  $('checked').textContent=fresh?tr('checked_at','Checked at {time}').replace('{time}',when(fresh.at)):'';
 }
 function renderGeneral(){
  const active=data.adapters.find(a=>a.active),general=el('dl');
  row(general,tr('connection','Active connection'),active?tr('type_'+active.type,active.type)+' · '+active.name:tr('none','None'));
  row(general,tr('hostname','Hostname'),data.hostname,data.hostname);
  row(general,'FQDN',data.fqdn||tr('not_configured','Not configured'),data.fqdn);
  const routes=data.default_routes.filter(r=>r.gateway);
  if(routes.length)for(const r of routes)row(general,tr('gateway','Gateway')+' IPv'+r.family,r.gateway+' · '+r.interface,r.gateway);
  else row(general,tr('gateway','Gateway'),'');
  row(general,tr('dns_servers','DNS servers'),data.dns_servers.join(', '),data.dns_servers.join(', '));
  if(data.dns_search.length)row(general,tr('dns_search','Search domain'),data.dns_search.join(', '));
  row(general,tr('backend','Network backend'),data.backend);
  $('general').replaceChildren(general);
 }
 function renderAdapters(){
  const physical=data.adapters.filter(a=>a.physical),virtual=data.adapters.filter(a=>!a.physical);
  const vpn=virtual.filter(a=>a.type==='vpn'&&a.state!=='disabled');
  $('vpn').textContent=vpn.length?tr('vpn_active','VPN interface active')+': '+vpn.map(a=>a.name).join(', '):'';
  $('adapters').replaceChildren(...physical.map(card));
  $('virtual').replaceChildren(...virtual.map(card));
  $('virtual-box').dataset.empty=String(!virtual.length);
  if(!physical.length)$('adapters').append(el('p','hint',tr('no_adapter','No network adapter found.')));
 }
 // Each part is rebuilt only when its own content changes: a new signal value
 // must not take the focus or a text selection elsewhere.
 function part(name,content,render){
  const key=JSON.stringify([document.documentElement.lang,t('netstatus_tab',''),content]);
  if(shown[name]!==key){shown[name]=key;render()}
 }
 function update(next){
  data=next;
  part('checks',[next.adapters.map(a=>[a.physical,a.state]),next.default_routes.length,next.internet,next.check],renderChecks);
  part('general',[next.adapters.find(a=>a.active),next.hostname,next.fqdn,next.default_routes,next.dns_servers,next.dns_search,next.backend],renderGeneral);
  part('adapters',[next.adapters,window.MuPiNetControl?.key()],renderAdapters);
  window.MuPiNetControl?.network(next);
  $('updated').textContent=tr('updated','Last update')+': '+when(next.collected_at);
 }
 async function refresh(){
  if(!opened||checking)return;
  try{const next=await request('/api/admin/network/status');if(opened&&!checking)update(next)}
  catch(e){if(opened)$('message').textContent=e.message}
 }
 $('run').onclick=async()=>{
  if(checking)return;checking=true;$('run').disabled=true;$('message').textContent=tr('checking','Checking …');
  try{const next=await request('/api/admin/network/check',{method:'POST',body:'{}'});if(opened){update(next);$('message').textContent=''}}
  catch(e){if(opened)$('message').textContent=e.message}
  finally{checking=false;$('run').disabled=false}
 };
 // Saving stays off until the stored list is shown.
 async function loadTargets(){
  $('targets-save').disabled=true;$('targets-status').textContent='';
  try{$('targets').value=(await request('/api/admin/network/check-targets')).targets.join(', ');$('targets-save').disabled=false}
  catch(e){$('targets-status').textContent=e.message}
 }
 $('targets-save').onclick=async()=>{
  try{
   const saved=await request('/api/admin/network/check-targets',{method:'PUT',body:JSON.stringify({targets:$('targets').value.split(',')})});
   $('targets').value=saved.targets.join(', ');$('targets-status').textContent=tr('targets_saved','Saved.');refresh()
  }catch(e){$('targets-status').textContent=e.message==='netstatus_targets_invalid'?tr('targets_invalid','Invalid entry.'):e.message}
 };
 function enter(){
  if(opened)return;opened=true;shown={};$('message').textContent='';refresh();loadTargets();
  timer=setInterval(()=>{if(!document.hidden)refresh()},10000);
  window.MuPiNetControl?.enter();
 }
 function leave(){opened=false;clearInterval(timer);timer=null;window.MuPiNetControl?.leave()}
 window.MuPiNetStatus={redraw:()=>{if(opened&&data)part('adapters',[data.adapters,window.MuPiNetControl?.key()],renderAdapters)}};
 document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='network'&&event.detail.subview==='overview')enter();else leave()});
 document.addEventListener('mupibox-admin-ready',()=>{if(!panel.hidden&&!document.querySelector('#network-view').hidden)enter()});
 document.addEventListener('mupibox-admin-logout',leave);
 window.addEventListener('pagehide',leave);
})();
