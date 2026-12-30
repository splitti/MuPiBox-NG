'use strict';
// Switching and configuring adapters on the network status page. The box does
// the work and takes a change back on its own; this page only asks, confirms
// and shows what is going on.
(()=>{
 const panel=document.getElementById('netstatus-panel');if(!panel)return;
 const $=id=>document.getElementById('netcontrol-'+id);
 const tr=(key,fallback)=>t('netcontrol_'+key,fallback);
 const el=(tag,className,text)=>{const n=document.createElement(tag);if(className)n.className=className;if(text!==undefined)n.textContent=text;return n};
 let control=null,network=null,opened=false,timer=null,config='',configKey='';
 // The change this page started or saw open: only its outcome is reported.
 let watched='',lost=false,elsewhere=[],shownBanner='',newAddress='',scanned=[],scan_=null,saved=[],busy=false;
 const adapter=name=>control?.adapters.find(a=>a.interface===name);
 const status=name=>network?.adapters.find(a=>a.name===name);
 const open=()=>!!control?.change?.open;
 const say=text=>{$('message').textContent=text};

 function errorText(code){
  return tr('error_'+String(code||'').replace(/^network_/,''),code==='wifi_wrong_key'?t('wifi_wrong_key','Wrong Wi-Fi password.'):tr('error_failed','The network change failed.'));
 }
 function button(text,onclick,className){
  const b=el('button',className,text);b.type='button';b.onclick=onclick;return b;
 }
 const adminURL=ip=>location.protocol+'//'+ip+(location.port?':'+location.port:'')+'/admin/';
 // Where else the box answers, noted before the change starts.
 function otherAddresses(body){
  const list=(network?.adapters||[]).filter(a=>a.physical&&(a.name!==body.interface||body.action==='main'))
   .flatMap(a=>a.ipv4.filter(x=>x.scope==='global').map(x=>adminURL(x.address.split('/')[0])));
  return list.filter(url=>new URL(url).hostname!==location.hostname);
 }
 function links(box){
  const urls=newAddress?[newAddress,...elsewhere.filter(u=>u!==newAddress)]:elsewhere;
  if(!urls.length)return;
  const line=el('p','',tr('other_addresses','The box can also be reached at:')+' ');
  for(const url of urls){const a=el('a','',url);a.href=url;line.append(a,' ')}
  box.append(line);
 }
 // Everything that changes the network goes through here.
 async function change(body,retry){
  if(busy||open())return false;busy=true;say('');watched='';renderBanner();
  elsewhere=otherAddresses(body);
  try{
   const answer=await request('/api/admin/network/change',{method:'POST',body:JSON.stringify(body)});
   watched=answer.id;lost=false;
   control.change={id:answer.id,open:true,phase:'applying',interface:body.interface,confirm:answer.confirm};
   renderBanner();window.MuPiNetStatus?.redraw();schedule();return true;
  }catch(e){
   if(!retry&&(e.code==='network_ack_own'||e.code==='network_ack_main')){
    busy=false;
    if(!window.confirm(errorText(e.code)+'\n\n'+tr('confirm_note','If you do not confirm the change within 3 minutes, the box restores the previous settings by itself.')))return false;
    return change({...body,acknowledged:true},true);
   }
   say(errorText(e.code||e.message));return false;
  }finally{busy=false}
 }
 async function finish(path){
  const current=control?.change;if(!current)return;
  try{apply(await request('/api/admin/network/change/'+path,{method:'POST',body:JSON.stringify({id:current.id})}))}
  catch(e){say(errorText(e.code||e.message))}
 }

 const clock=seconds=>Math.floor(seconds/60)+':'+String(seconds%60).padStart(2,'0');
 function renderBanner(){
  const box=$('banner'),c=control?.change;
  if(!c||c.id!==watched&&!c.open){box.replaceChildren();box.hidden=true;shownBanner='';return}
  const remaining=tr('remaining','Time left: {time}').replace('{time}',clock(c.remaining||0));
  // Rebuilt only when something else is to be said: a button must not move
  // under the finger.
  const key=JSON.stringify([c.id,c.open,c.phase,c.step,c.failure,lost,document.documentElement.lang,t('netcontrol_keep','')]);
  if(key===shownBanner){const time=box.querySelector('.netcontrol-time');if(time)time.textContent=remaining;return}
  shownBanner=key;box.replaceChildren();box.hidden=false;box.dataset.kind='';
  const line=text=>box.append(el('p','',text));
  if(lost){
   box.dataset.kind='wait';
   line(tr('lost','The connection to the box is interrupted.'));
   line(newAddress?tr('lost_address','Open {address} and confirm the change there. Otherwise the box restores the previous settings.').replace('{address}',newAddress):tr('lost_hint','If it does not come back, the box restores the previous settings by itself.'));
   links(box);return;
  }
  const name=c.interface||'';
  if(c.open&&c.phase==='waiting'){
   box.dataset.kind='wait';
   line(tr('waiting','Done. Does everything work? Without confirmation the previous settings return.'));
   const time=el('p','netcontrol-time',remaining);time.setAttribute('aria-live','off');box.append(time);
   const bar=el('div','toolbar');bar.append(button(tr('keep','Keep this setting'),()=>finish('confirm'),'primary'),button(tr('revert','Restore previous'),()=>finish('revert')));box.append(bar);
   links(box);
  }else if(c.open&&c.phase==='restoring'){
   box.dataset.kind='run';line(tr('restoring','Restoring the previous settings …'));
  }else if(c.open){
   box.dataset.kind='run';line(tr('step_'+(c.step||'start'),tr('step_start','Changing the network …'))+(name?' ('+name+')':''));
  }else if(c.phase==='kept'){
   box.dataset.kind='ok';
   const connected=adapter(name)?.connected&&c.kind!=='disable';
   line(connected?tr('done_connected','Connected successfully.'):tr('done','The network change was successful.'));
  }else{
   box.dataset.kind='bad';
   if(c.failure)line(errorText(c.failure));
   line(c.phase==='restore_failed'?tr('restore_failed','The previous settings could not be checked. Look at the adapters below.'):tr('restored','The previous settings were restored.'));
  }
 }

 function apply(next){
  const was=control?.change;
  control=next;lost=false;
  if(!next.supported)say(errorText('unsupported'));
  const c=next.change;
  if(c?.open)watched=c.id;
  if(was?.open&&was.id===c?.id&&!c.open&&config)loadSaved();
  renderBanner();renderConfig();window.MuPiNetStatus?.redraw();
  // The question to keep the change must not stay out of sight.
  if(c?.open&&c.phase==='waiting'&&!(was?.phase==='waiting'))$('banner').scrollIntoView({block:'nearest',behavior:'smooth'});
 }
 async function refresh(){
  if(!opened)return;
  // A request over a changed route can hang for minutes: the question to keep
  // the change must not wait that long.
  const controller=new AbortController(),limit=setTimeout(()=>controller.abort(),4000);
  try{const next=await request('/api/admin/network/control',{signal:controller.signal});if(opened)apply(next)}
  catch(e){
   // While a change runs, a silent box is expected.
   if(opened&&open()){lost=true;renderBanner()}
  }finally{clearTimeout(limit)}
 }
 function schedule(){
  clearTimeout(timer);if(!opened)return;
  timer=setTimeout(async()=>{if(!document.hidden)await refresh();schedule()},open()?2000:10000);
 }

 // --- cards of the status page
 function decorate(card,a){
  const c=adapter(a.name);if(!control?.supported||!c)return;
  const head=card.querySelector('.netstatus-head');
  const label=el('label','netcontrol-switch'),input=el('input');
  input.type='checkbox';input.checked=c.enabled;input.disabled=open();input.setAttribute('role','switch');
  input.setAttribute('aria-label',tr('switch','Switch adapter on or off')+': '+a.name);
  input.onchange=async()=>{
   const on=input.checked;input.checked=c.enabled;
   await change({action:on?'enable':'disable',interface:a.name});
  };
  label.append(input,el('span'));head.append(label);
  const badges=el('div','netcontrol-badges');
  if(open()&&control.change.phase!=='waiting'&&control.change.interface===a.name)badges.append(el('span','netstatus-badge',tr('connecting','Working …')));
  if(c.main)badges.append(el('span','netstatus-badge netstatus-active',tr('main','Main connection')));
  if(c.additional)badges.append(el('span','netstatus-badge',tr('additional','Additional')));
  if(c.own)badges.append(el('span','netstatus-badge',tr('own','This page uses it')));
  const failed=control.change;
  if(failed&&!failed.open&&failed.id===watched&&failed.failure&&failed.interface===a.name)badges.append(el('span','netstatus-badge netcontrol-error',tr('error_badge','Connection error')));
  if(badges.childElementCount)head.after(badges);
  if(c.enabled){
   const foot=el('div','netcontrol-foot');
   const b=button(tr('configure','Configure'),()=>{cancelScan();config=config===a.name?'':a.name;scanned=[];saved=[];configKey='';say('');renderConfig();if(config){loadSaved();$('config').scrollIntoView({block:'nearest',behavior:'smooth'})}});
   b.setAttribute('aria-expanded',String(config===a.name));foot.append(b);card.append(foot);
  }
 }

 // --- settings of one adapter
 function field(labelText,type,value){
  const label=el('label'),input=el('input');input.type=type||'text';input.value=value||'';input.autocomplete=type==='password'?'new-password':'off';
  label.append(el('span','',labelText),input);return{label,input};
 }
 // address holds the values the connection has now: a start for a fixed one.
 function ipv4Form(current,withDNS,onsave){
  const form=el('div','netcontrol-ipv4');
  const modeLabel=el('label'),mode=el('select');
  mode.append(new Option(t('dhcp','DHCP'),'dhcp'),new Option(t('static_ipv4','Static IPv4'),'static'));mode.value=current.mode;
  modeLabel.append(el('span','',t('ipv4_mode','Address assignment')),mode);
  const fields=el('div','profile-grid');
  const address=field(t('ipv4_address','Address with prefix'),'text',current.address),gateway=field(t('ipv4_gateway','Gateway'),'text',current.gateway),dns=field(t('ipv4_dns','DNS servers'),'text',current.dns);
  address.input.inputMode=gateway.input.inputMode='decimal';
  fields.append(address.label,gateway.label);if(withDNS)fields.append(dns.label);
  const toggle=()=>{fields.hidden=mode.value!=='static'};mode.onchange=toggle;toggle();
  form.append(modeLabel,fields,button(tr('save_address','Apply address'),()=>{
   const ipv4={mode:mode.value};
   if(mode.value==='static'){
    ipv4.address=address.input.value.trim();ipv4.gateway=gateway.input.value.trim();
    ipv4.dns=withDNS?dns.input.value.split(/[ ,;]+/).filter(Boolean):[];
   }
   newAddress=ipv4.address?adminURL(ipv4.address.split('/')[0]):'';
   onsave(ipv4);
  },'primary'));
  return form;
 }
 function currentIPv4(name){
  const s=status(name),a=s?.ipv4?.find(x=>x.scope==='global');
  return{mode:a?.method==='static'?'static':'dhcp',address:a?.address||'',gateway:s?.gateway||'',dns:(network?.dns_servers||[]).filter(x=>!x.includes(':')).slice(0,2).join(', ')};
 }
 async function loadSaved(){
  const c=adapter(config);if(!c||c.kind!=='wifi')return;
  const name=config;
  try{const data=await request('/api/connectivity/wifi/saved?interface='+encodeURIComponent(name));if(config===name){saved=data.networks||[];configKey='';renderConfig()}}
  catch(e){say(e.message)}
 }
 function cancelScan(){scan_?.abort()}
 async function scan(){
  if(scan_)return;
  const controller=new AbortController();scan_=controller;
  const limit=setTimeout(()=>controller.abort(),35000);
  configKey='';renderConfig();say(t('wifi_scanning','Searching for Wi-Fi …'));
  const name=config;
  try{
   const data=await request('/api/connectivity/wifi?interface='+encodeURIComponent(name),{signal:controller.signal});
   if(config===name){scanned=data.networks||[];say(scanned.length?'':t('wifi_no_networks','No Wi-Fi networks found.'))}
  }catch(e){say(controller.signal.aborted?t('wifi_scan_interrupted','Wi-Fi search interrupted. Please search again.'):e.message)}
  finally{clearTimeout(limit);scan_=null;configKey='';renderConfig()}
 }
 // Only stores the network, also one that is out of reach right now.
 async function store(name,ssid,password,done){
  try{
   await request('/api/connectivity/wifi/connect',{method:'POST',body:JSON.stringify({ssid,password,interface:name,save_only:true})});
   say(t('wifi_profile_created','Wi-Fi profile saved. Other networks stay active.'));done();loadSaved();
  }catch(e){say(errorText(e.code||e.message))}
 }
 function wifiForm(box,c){
  const add=el('div','netcontrol-group');add.append(el('h3','',tr('wifi_choose','Choose a Wi-Fi network')));
  const search=button(scan_?t('wifi_scanning','Searching for Wi-Fi …'):t('scan_wifi','Search Wi-Fi'),scan);search.disabled=!!scan_||open();add.append(search);
  const pickLabel=el('label'),pick=el('select');pick.append(new Option('—',''));
  for(const n of scanned)pick.append(new Option((n.connected?'✓ ':'')+n.ssid+(n.security?' · '+n.security:'')+' · '+n.signal_percent+' %',n.ssid));
  pickLabel.append(el('span','',t('wifi_network','Wi-Fi network')),pick);
  const manual=field(t('wifi_manual_ssid','Add manually (optional)'),'text'),password=field(t('wifi_password','Wi-Fi password'),'password');
  manual.input.maxLength=32;password.input.maxLength=63;
  const show=el('label','toggle'),check=el('input');check.type='checkbox';check.onchange=()=>{password.input.type=check.checked?'text':'password'};show.append(check,el('span','',t('wifi_show_password','Show password')));
  const only=el('label','toggle'),later=el('input');later.type='checkbox';only.append(later,el('span','',t('wifi_save_only','Only save, do not connect now')));
  add.append(pickLabel,manual.label,password.label,show,only,button(tr('connect','Connect'),async()=>{
   const ssid=manual.input.value||pick.value;
   if(!ssid){say(t('choose_wifi','Choose a Wi-Fi network.'));return}
   const security=manual.input.value?'WPA2':(scanned.find(n=>n.ssid===ssid)?.security||'');
   const open_=!security||security==='--'||security.toLowerCase()==='open';
   if(!open_&&password.input.value.length<8&&!saved.some(n=>n.ssid===ssid)){say(t('wifi_password_short','The Wi-Fi password needs at least 8 characters.'));return}
   const use_saved=!password.input.value&&saved.some(n=>n.ssid===ssid);
   // The connected network is in use: its password changes under the guard.
   if(later.checked&&!saved.some(n=>n.current&&n.ssid===ssid)){await store(c.interface,ssid,password.input.value,()=>{password.input.value=manual.input.value=''});return}
   newAddress='';cancelScan();
   await change({action:'wifi',interface:c.interface,ssid,password:password.input.value,use_saved});
  },'primary'));
  box.append(add);

  const list=el('div','netcontrol-group');list.append(el('h3','',t('saved_wifi_title','Saved Wi-Fi networks')));
  if(!saved.length)list.append(el('p','hint',t('saved_wifi_empty','No Wi-Fi networks saved yet.')));
  for(const n of saved){
   const row=el('div','device-row netcontrol-saved'),head=el('div','netcontrol-saved-head');
   head.append(el('strong','',n.ssid+(n.current?' · '+t('wifi_current','connected'):'')));
   const bar=el('div','toolbar');
   if(!n.current)bar.append(button(tr('connect','Connect'),()=>{newAddress='';change({action:'wifi',interface:c.interface,ssid:n.ssid,use_saved:true})}));
   bar.append(button(t('wifi_forget','Forget'),()=>{
    if(window.confirm(n.current?t('wifi_forget_current_confirm','This network is connected. Really delete it?'):t('wifi_forget_confirm','Really delete this saved network?')))change({action:'wifi_forget',interface:c.interface,ssid:n.ssid});
   },'danger'));
   head.append(bar);row.append(head);
   if(Number.isInteger(n.priority)){
    const priority=field(t('wifi_priority','Wi-Fi priority (0 = last, 100 = first)'),'number',String(n.priority));priority.input.min=0;priority.input.max=100;
    const line=el('div','netcontrol-priority');line.append(priority.label,button(t('wifi_priority_save','Save priority'),async()=>{
     if(!priority.input.checkValidity()||priority.input.value===''){priority.input.reportValidity();return}
     try{await request('/api/connectivity/wifi/saved/priority',{method:'PUT',body:JSON.stringify({ssid:n.ssid,interface:c.interface,priority:Number(priority.input.value)})});say(t('wifi_priority_saved','Priority saved.'));loadSaved()}
     catch(e){say(errorText(e.code||e.message))}
    }));row.append(line,el('p','hint',t('wifi_priority_hint','The box takes the network with the higher number.')));
   }
   // The address belongs to the network. For the connected one it is tried
   // under the guard; another one only gets it stored for later.
   if(!c.additional){
    const p=n.ipv4||{},stored={mode:'static',address:p.address,gateway:p.gateway,dns:(p.dns||[]).join(', ')};
    const form=ipv4Form(p.mode==='static'?stored:{...(n.current?currentIPv4(c.interface):{}),mode:'dhcp'},true,async ipv4=>{
     if(n.current){change({action:'wifi_address',interface:c.interface,ssid:n.ssid,ipv4});return}
     newAddress='';
     try{await request('/api/connectivity/wifi/saved/profile',{method:'PUT',body:JSON.stringify({ssid:n.ssid,interface:c.interface,ipv4:{address:'',gateway:'',dns:[],...ipv4}})});say(t('wifi_profile_saved','IP setting saved.'));loadSaved()}
     catch(e){say(errorText(e.code||e.message))}
    });
    if(n.current)row.append(form);
    else{const fold=el('details');fold.append(el('summary','',tr('address_title','IP address')),form);row.append(fold)}
   }
   list.append(row);
  }
  box.append(list);

  const advanced=el('details','netcontrol-group');advanced.dataset.adminExpertOnly='true';
  advanced.append(el('summary','',tr('advanced','Advanced')));
  const option=(text,hint,checked)=>{const l=el('label','toggle'),i=el('input');i.type='checkbox';i.checked=checked;l.append(i,el('span','',text));advanced.append(l,el('p','hint',hint));return i};
  const power=option(t('wifi_power_save','Enable Wi-Fi power saving'),t('wifi_power_save_hint',''),control.power_save);
  const deep=String(c.driver||'').startsWith('rtw88')?option(t('rtw88_disable_deep_lps','Disable rtw88 deep power save'),t('rtw88_disable_deep_lps_hint',''),control.disable_rtw88_deep_lps):null;
  // Only the onboard chip is known to stop answering until a restart.
  const restart=c.driver==='brcmfmac'?option(t('wifi_watchdog_restart','Restart the box when its Wi-Fi chip no longer answers'),t('wifi_watchdog_restart_hint',''),control.wifi_restart):null;
  advanced.append(button(t('save','Save'),async()=>{
   try{
    const r=await request('/api/admin/network/preferences',{method:'PUT',body:JSON.stringify({power_save:power.checked,disable_rtw88_deep_lps:deep?deep.checked:control.disable_rtw88_deep_lps,...(restart?{wifi_restart:restart.checked}:{})})});
    say(r.reboot_required?t('wifi_stability_reboot','Saved. The change counts after a restart.'):tr('saved','Saved.'));refresh()
   }catch(e){say(errorText(e.code||e.message))}
  },'primary'));
  box.append(advanced);
 }
 // Rebuilt only when the choice on offer changes: typing must not get lost.
 function renderConfig(){
  const box=$('config'),c=adapter(config);
  if(!control?.supported||!c||!c.enabled){box.hidden=true;box.replaceChildren();configKey='';return}
  const key=JSON.stringify([config,c.kind,c.main,c.additional,c.connected,open(),!!scan_,document.documentElement.lang,t('netcontrol_configure','')]);
  box.hidden=false;
  if(key===configKey)return;configKey=key;
  box.replaceChildren();
  const s=status(config);
  const head=el('div','netcontrol-config-head');
  head.append(el('h3','',t('netstatus_type_'+(s?.type||c.kind),c.kind)+' · '+config),button(tr('close','Close'),()=>{cancelScan();config='';renderConfig();window.MuPiNetStatus?.redraw()}));
  box.append(head);
  if(c.additional)box.append(el('p','hint',tr('additional_hint','This adapter runs next to the main connection and takes over only when that one fails.')));
  if(!c.main&&c.connected)box.append(button(tr('make_main','Use as main connection'),()=>{newAddress='';change({action:'main',interface:config})},'primary'));
  if(c.kind==='wifi')wifiForm(box,c);
  else{
   const group=el('div','netcontrol-group');group.append(el('h3','',tr('address_title','IP address')));
   group.append(ipv4Form(currentIPv4(config),!c.additional,ipv4=>change({action:'address',interface:config,ipv4})));
   box.append(group);
  }
  if(open())for(const node of box.querySelectorAll('button.primary,button.danger'))node.disabled=true;
 }

 function enter(){if(opened)return;opened=true;say('');refresh();schedule()}
 function leave(){opened=false;clearTimeout(timer);cancelScan();config='';configKey='';$('config').replaceChildren();$('config').hidden=true}
 window.MuPiNetControl={
  decorate,enter,leave,
  network:next=>{network=next;renderConfig()},
  key:()=>control?[control.supported,control.adapters,open(),control.change?.id,control.change?.phase,control.change?.failure,config,watched]:null
 };
})();
