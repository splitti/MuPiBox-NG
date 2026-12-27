'use strict';
// Optional public HTTPS certificate. The box never sends stored credentials
// back; the page only learns which ones exist.
(()=>{
 const $=id=>document.getElementById('certificate-'+id);
 const panel=$('panel');if(!panel)return;
 const path='/api/admin/system/certificate';
 const CREDENTIALS={desec:['token'],inwx:['username','password','totp_secret'],cloudflare:['token'],hetzner:['token'],netcup:['token']};
 const ALL=['username','password','totp_secret','token'];
 const FIELDS=['fqdn','provider','delegate-zone','terms',...ALL];
 let status=null,timer=null,busy=false,opened=false,edited=false;
 const tr=(key,fallback)=>t('certificate_'+key,fallback);
 const secure=location.protocol==='https:'||['localhost','127.0.0.1','[::1]'].includes(location.hostname);
 $('secure-hint').hidden=secure;
 const secureURL=new URL(location.href);secureURL.protocol='https:';secureURL.port='8444';secureURL.pathname='/admin/';secureURL.hash='network/certificate';
 $('https-link').href=secureURL.href;
 const notice=value=>{$('message').textContent=value};
 const problemText=e=>t(e.message,e.message);
 function controls(){
  const s=status||{},locked=busy||!secure||!s.available||!!s.running;
  for(const id of FIELDS)$(id).disabled=locked;
  $('save').disabled=locked;
  $('test').disabled=locked||edited||!s.configured;
  // Switching off must stay possible without a passed test.
  $('enable').disabled=locked||edited||!(s.enabled||s.tested);
  $('enable').textContent=s.enabled?tr('disable','Switch off'):tr('enable','Request and use certificate');
  $('remove').disabled=locked||!s.configured;
  $('refresh').disabled=busy;
 }
 function line(label,value){
  const node=document.createElement('div'),title=document.createElement('small'),text=document.createElement('strong');
  title.textContent=label;text.textContent=value;node.append(title,text);$('status').append(node);
 }
 const when=seconds=>new Date(seconds*1000).toLocaleString();
 function attempt(a){
  if(a.ok)return tr('ok','Successful')+' · '+when(a.at);
  return tr('code_'+a.code,a.code||'—')+(a.detail?' ('+a.detail+')':'')+' · '+when(a.at);
 }
 function state(s){
  if(!s.available)return 'unavailable';
  if(s.running)return 'running';
  if(s.enabled)return s.live?'active':'pending';
  if(s.tested)return 'tested';
  return s.configured?'saved':'off';
 }
 function provider(){
  const id=$('provider').value,stored=status?.provider===id?status.stored_credentials||[]:[];
  for(const label of panel.querySelectorAll('[data-credential]'))label.hidden=!CREDENTIALS[id]?.includes(label.dataset.credential);
  for(const name of ALL)$(name).placeholder=stored.includes(name)?tr('stored','Saved – leave empty to keep'):'';
  $('provider-hint').textContent=tr('provider_'+id,'');
  $('delegate').hidden=id!=='desec';
 }
 function render(s,settings){
  status=s;$('status').replaceChildren();
  line(tr('state','State'),tr('state_'+state(s),state(s)));
  if(s.live){line(tr('valid_until','Valid until'),when(s.live.not_after));line(tr('issuer','Issued by'),s.live.issuer||'—')}
  if(s.test)line(tr('last_test','Last test'),attempt(s.test));
  if(s.issue)line(tr('last_issue','Last request'),attempt(s.issue));
  $('open').hidden=!s.live;
  if(s.live){const url='https://'+s.live.fqdn+':8444/admin/';$('open-link').href=url;$('open-link').textContent=url}
  $('record').hidden=!s.delegate_source;
  $('record-source').textContent=s.delegate_source||'';$('record-target').textContent=s.delegate_target||'';
  if(settings){
   $('fqdn').value=s.fqdn||'';$('provider').value=s.provider||'desec';$('delegate-zone').value=s.delegate_zone||'';$('terms').checked=!!s.terms_accepted;
   clearSecrets();edited=false;
  }
  provider();controls();
 }
 function clearSecrets(){for(const name of ALL)$(name).value=''}
 async function refresh(settings=false){
  if(busy||!opened)return;
  // Never overwrite what is being typed.
  try{const s=await request(path);if(opened&&!busy)render(s,(settings||!status)&&!edited)}catch(e){if(opened)notice(problemText(e))}
 }
 async function mutate(suffix,method,body,done){
  if(busy||!secure)return;
  busy=true;controls();notice('');
  try{
   const result=await request(path+suffix,{method,body:JSON.stringify(body||{})});
   if(!opened)return;
   render(result,method==='PUT'||method==='DELETE');notice(done);
  }catch(e){if(opened)notice(problemText(e))}
  finally{busy=false;controls()}
 }
 $('save').onclick=()=>{
  const id=$('provider').value,credentials={};
  for(const name of CREDENTIALS[id])if($(name).value)credentials[name]=$(name).value;
  return mutate('','PUT',{fqdn:$('fqdn').value,provider:id,delegate_zone:id==='desec'?$('delegate-zone').value:'',terms_accepted:$('terms').checked,credentials},tr('saved','Saved. Run the test next.'));
 };
 $('test').onclick=()=>mutate('/test','POST',null,tr('test_started','The test is running. This can take several minutes; you may leave this page.'));
 $('enable').onclick=()=>{
  if(status?.enabled){if(confirm(tr('disable_confirm','Stop using the certificate? The box remains reachable as before.')))return mutate('/enabled','POST',{enabled:false},tr('disabled','Switched off.'));return}
  return mutate('/enabled','POST',{enabled:true},tr('issue_started','The certificate is being requested. This can take several minutes; you may leave this page.'));
 };
 $('remove').onclick=()=>{if(confirm(tr('remove_confirm','Delete the certificate, the settings and the stored credentials?')))return mutate('','DELETE',null,tr('removed','Deleted.'))};
 $('refresh').onclick=()=>refresh(false);
 for(const id of FIELDS)$(id).addEventListener('input',()=>{edited=true;if(id==='provider'){clearSecrets();provider()}controls()});
 function enter(){
  if(opened)return;opened=true;status=null;edited=false;notice('');refresh(true);
  timer=setInterval(()=>{if(!document.hidden)refresh(false)},5000);
 }
 function leave(){opened=false;clearInterval(timer);timer=null;clearSecrets();edited=false;status=null}
 document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='network'&&event.detail.subview==='certificate')enter();else leave()});
 document.addEventListener('mupibox-admin-ready',()=>{if(!panel.hidden&&!document.querySelector('#network-view').hidden)enter()});
 document.addEventListener('mupibox-admin-logout',leave);
 window.addEventListener('pagehide',leave);
 controls();
})();
