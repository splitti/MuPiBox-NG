(function(){
'use strict';
const $=id=>document.getElementById(id);
const request=async(path,options={})=>{
 const r=await fetch(path,{credentials:'same-origin',cache:'no-store',...options});
 const data=await r.json().catch(()=>({}));
 if(!r.ok)throw Error(data.error||('HTTP '+r.status));
 return data;
};
let linksActive=false,haActive=false,haDevices=[];
const notify=(id,message,bad=false)=>{const el=$(id);if(el){el.textContent=message;el.classList.toggle('error',bad)}};
let linksData={symbols:[],blocked:{},unsupported:[]},linksProfiles=[];
function linksField(label,input){
 const wrap=document.createElement('label'),text=document.createElement('span');
 text.textContent=label;wrap.append(text,input);return wrap
}
const linksLines=text=>[...new Set(text.split(/\r?\n/).map(x=>x.trim()).filter(Boolean))];
function addFavorite(link={}){
 const host=$('community-links-rows');if(!host)return;
 const row=document.createElement('div'),grid=document.createElement('div');row.className='row link-row';grid.className='row-grid';
 const name=document.createElement('input');name.type='text';name.maxLength=70;name.value=link.title||'';name.className='link-title';
 const address=document.createElement('input');address.type='url';address.placeholder='https://example.org/';address.value=link.url||'';address.className='link-url';
 const symbol=document.createElement('select');symbol.className='link-symbol';
 for(const id of ['',...(linksData.symbols||[])]){const option=document.createElement('option');option.value=id;option.textContent=t('links_symbol_'+(id||'globe'));symbol.append(option)}
 symbol.value=link.symbol||'';
 grid.append(linksField(t('community_favorite_title'),name),linksField(t('community_allowed_url'),address),linksField(t('links_symbol'),symbol));
 row.append(grid);
 if((linksData.unsupported||[]).includes(link.url)){const warning=document.createElement('p');warning.className='warning';warning.textContent=t('links_unsupported');row.append(warning)}
 // Profiles that no longer exist stay stored: the link must not become
 // visible to everybody because a child's profile was removed.
 const chosen=new Set(link.profiles||[]),known=new Set(linksProfiles.map(p=>p.id));
 const list=[...linksProfiles,...[...chosen].filter(id=>!known.has(id)).map(id=>({id,name:id+' ?'}))];
 if(list.length){
  const box=document.createElement('div'),title=document.createElement('p');box.className='link-profiles';title.className='hint';title.textContent=t('links_profiles');box.append(title);
  for(const profile of list){
   const label=document.createElement('label'),input=document.createElement('input'),text=document.createElement('span');
   label.className='toggle';input.type='checkbox';input.value=profile.id;input.checked=chosen.has(profile.id);text.textContent=profile.name;label.append(input,text);box.append(label)
  }
  row.append(box)
 }
 const more=document.createElement('details'),summary=document.createElement('summary'),hosts=document.createElement('textarea'),hint=document.createElement('p');
 const blocked=linksData.blocked?.[link.url]||[];
 summary.textContent=t('links_more')+(blocked.length?' ('+blocked.length+')':'');
 hosts.className='link-hosts';hosts.rows=3;hosts.placeholder='images.example.org';hosts.value=(link.hosts||[]).join('\n');
 hint.className='hint';hint.textContent=t(blocked.length?'links_blocked':'links_blocked_none');
 const offers=document.createElement('div');offers.className='plugin-app-actions';
 for(const server of blocked){
  const allow=document.createElement('button');allow.type='button';allow.textContent=t('links_allow_host').replace('{host}',()=>server);
  allow.onclick=()=>{hosts.value=linksLines(hosts.value+'\n'+server).join('\n');allow.disabled=true};offers.append(allow)
 }
 more.append(summary,hint,offers,linksField(t('links_hosts'),hosts));
 const remove=document.createElement('button');remove.type='button';remove.className='danger';remove.textContent=t('remove');remove.onclick=()=>row.remove();
 row.append(more,remove);host.append(row)
}
async function loadLinks(){
 try{
  // Without parental profiles there is simply nothing to choose.
  const [data,profiles]=await Promise.all([request('/api/admin/plugin-apps/links'),request('/api/admin/parental/profiles').catch(()=>({}))]);
  linksData=data;linksProfiles=(profiles.profiles||[]).map(p=>({id:p.id,name:p.name}));
  const favorites=data.favorites||[],used=new Set(favorites.map(f=>f.url)),others=(data.allowedUrls||[]).filter(url=>!used.has(url));
  $('community-links-rows').replaceChildren();
  $('community-links-allowed').value=others.join('\n');$('community-links-others').hidden=!others.length;
  $('community-links-missing').hidden=!(data.missing||[]).length;
  for(const entry of favorites)addFavorite(entry);
  $('community-links-save').disabled=false;
  notify('community-links-status',t('community_favorites_loaded').replace('{count}',String(favorites.length)))
 }catch(e){linksActive=false;notify('community-links-status',e.message,true)}
}
async function saveLinks(){
 const favorites=[...document.querySelectorAll('#community-links-rows > .link-row')].map(row=>({
  title:row.querySelector('.link-title').value.trim(),url:row.querySelector('.link-url').value.trim(),symbol:row.querySelector('.link-symbol').value,
  hosts:linksLines(row.querySelector('.link-hosts').value),profiles:[...row.querySelectorAll('.link-profiles input:checked')].map(x=>x.value)}));
 if(favorites.some(f=>!f.title||!f.url)){notify('community-links-status',t('links_incomplete'),true);return}
 const allowedUrls=[...new Set([...linksLines($('community-links-allowed').value),...favorites.map(f=>f.url)])];
 try{
  await request('/api/admin/plugin-apps/links',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({allowedUrls,favorites})});
  await loadLinks();notify('community-links-status',t('community_favorites_saved'))
 }catch(e){
  const host=/invalid additional host "(.*)"$/.exec(e.message);
  notify('community-links-status',host?t('links_err_host').replace('{host}',()=>host[1]):/^(favorite|allowed URL|duplicate)/.test(e.message)?t('links_err_address'):e.message,true)
 }
}
async function loadHA(){
 try{
 const cfg=await request('/api/admin/plugin-apps/homeassistant');
 $('community-ha-enabled').checked=!!cfg.enabled;
 $('community-ha-url').value=cfg.url||'';
 $('community-ha-token').value='';
 $('community-ha-token').placeholder=cfg.tokenConfigured?t('provider_token_hint'):t('community_ha_token');
 haDevices=(cfg.entities||[]).map(e=>({id:e.entity_id,name:e.name||'',actions:new Set(e.actions||[]),chosen:true}));
 $('community-ha-filter').value='';showHADevices();
 $('community-ha-save').disabled=false;
 notify('community-ha-status',cfg.tokenConfigured?t('community_token_configured'):t('community_token_missing'));
 }catch(e){haActive=false;notify('community-ha-status',e.message,true)}
}
// The server answers with a code, the text is ours.
function haError(error){
 const texts={address:['community_ha_err_address','Bitte die private IP-Adresse von Home Assistant angeben, z. B. http://192.168.1.10:8123.'],
  token_needed:['community_ha_err_token_needed','Bitte den Token für diese Adresse eingeben.'],
  token:['community_ha_err_token','Home Assistant lehnt den Token ab.'],
  unreachable:['community_ha_err_unreachable','Home Assistant ist unter dieser Adresse nicht erreichbar.'],
  too_many:['community_ha_err_too_many','Höchstens 32 Geräte können freigegeben werden.'],
  response:['community_ha_err_response','Unter dieser Adresse antwortet kein passendes Home Assistant.']};
 const known=texts[String(error.message).replace('homeassistant:','')];
 return known?t(known[0],known[1]):error.message
}
function haActionToggle(device,action,label){
 const wrap=document.createElement('label'),input=document.createElement('input'),span=document.createElement('span');
 wrap.className='toggle';input.type='checkbox';input.checked=device.actions.has(action);span.textContent=label;
 input.onchange=()=>{if(input.checked)device.actions.add(action);else device.actions.delete(action)};
 wrap.append(input,span);return wrap
}
function showHADevices(){
 const query=$('community-ha-filter').value.trim().toLowerCase();
 // Approved devices stay on top and are never filtered away.
 const shown=haDevices.filter(d=>d.chosen||(d.id+' '+d.name+' '+(d.listName||'')).toLowerCase().includes(query))
  .sort((a,b)=>Number(b.chosen)-Number(a.chosen)).slice(0,100);
 $('community-ha-devices').replaceChildren(...shown.map(device=>{
  const row=document.createElement('div');row.className='plugin-app-actions';row.style.borderBottom='1px solid var(--line)';
  const choose=document.createElement('label'),box=document.createElement('input'),text=document.createElement('span');
  choose.className='toggle';box.type='checkbox';box.checked=device.chosen;
  text.textContent=(device.listName||device.name||device.id)+' · '+device.id+(device.missing?' · '+t('community_ha_missing','in Home Assistant nicht gefunden'):'');
  choose.append(box,text);
  box.onchange=()=>{device.chosen=box.checked;if(device.chosen&&!device.actions.size)device.actions.add('turn_on');showHADevices()};
  row.append(choose);
  if(device.chosen){
   const name=document.createElement('input');name.type='text';name.maxLength=40;name.value=device.name;
   name.placeholder=t('community_ha_name','Name in der Kinder-App');name.setAttribute('aria-label',name.placeholder);
   name.oninput=()=>{device.name=name.value};
   row.append(name,haActionToggle(device,'turn_on',t('community_ha_on','Einschalten')));
   if(!device.id.startsWith('scene.'))row.append(haActionToggle(device,'turn_off',t('community_ha_off','Ausschalten')))
  }
  return row
 }))
}
async function testHA(){
 const button=$('community-ha-test');button.disabled=true;
 notify('community-ha-status',t('community_ha_testing','Verbindung wird geprüft …'));
 try{
  const data=await request('/api/admin/plugin-apps/homeassistant/test',{method:'POST',headers:{'Content-Type':'application/json'},
   body:JSON.stringify({url:$('community-ha-url').value.trim(),token:$('community-ha-token').value.trim()})});
  const found=new Map((data.entities||[]).map(e=>[e.entity_id,e]));
  for(const device of haDevices){device.missing=!found.has(device.id);device.listName=found.get(device.id)?.name||''}
  haDevices=haDevices.filter(d=>d.chosen||!d.missing);
  const known=new Set(haDevices.map(d=>d.id));
  for(const e of found.values())if(!known.has(e.entity_id))haDevices.push({id:e.entity_id,name:e.name,listName:e.name,actions:new Set(),chosen:false});
  showHADevices();
  notify('community-ha-status',t('community_ha_found','Verbunden. {count} Lampen, Schalter und Szenen gefunden.').replace('{count}',String(found.size)))
 }catch(e){notify('community-ha-status',haError(e),true)}
 finally{button.disabled=false}
}
async function saveHA(){
 const entities=haDevices.filter(d=>d.chosen).map(d=>({entity_id:d.id,name:d.name.trim(),actions:[...d.actions]}));
 try{await request('/api/admin/plugin-apps/homeassistant',{
 method:'PUT',headers:{'Content-Type':'application/json'},
 body:JSON.stringify({enabled:$('community-ha-enabled').checked,url:$('community-ha-url').value.trim(),
 token:$('community-ha-token').value.trim(),entities})
 });$('community-ha-token').value='';notify('community-ha-status',t('community_child_access_saved'));await loadHA();
 }catch(e){notify('community-ha-status',haError(e),true)}
}
document.addEventListener('DOMContentLoaded',()=>{
 if(!$('community-links-config'))return;
 $('community-links-add').addEventListener('click',()=>addFavorite());
 $('community-links-save').addEventListener('click',saveLinks);
 $('community-ha-save').addEventListener('click',saveHA);
 $('community-ha-test').addEventListener('click',testHA);
 $('community-ha-filter').addEventListener('input',showHADevices);
 document.addEventListener('mupibox-admin-logout',()=>{linksActive=haActive=false});
 document.addEventListener('mupibox-admin-route',event=>{
  const links=event.detail?.view==='providers'&&event.detail?.subview==='links',ha=event.detail?.view==='smart-home';
  const enterLinks=links&&!linksActive,enterHA=ha&&!haActive;
  linksActive=links;haActive=ha;
  if(!ha)$('community-ha-token').value='';
  if(enterLinks){$('community-links-save').disabled=true;loadLinks()}
  if(enterHA){$('community-ha-save').disabled=true;loadHA()}
 });
});
})();