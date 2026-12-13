(function(){
'use strict';
const $=id=>document.getElementById(id);
const request=async(path,options={})=>{
 const r=await fetch(path,{credentials:'same-origin',cache:'no-store',...options});
 const data=await r.json().catch(()=>({}));
 if(!r.ok)throw Error(data.error||('HTTP '+r.status));
 return data;
};
const notify=(id,message,bad=false)=>{const el=$(id);if(el){el.textContent=message;el.classList.toggle('error',bad)}};
function addFavorite(title='',url=''){
 const host=$('community-links-rows');if(!host)return;
 const row=document.createElement('div');row.className='plugin-app-actions';
 const name=document.createElement('input');name.type='text';name.maxLength=70;name.placeholder=t('community_favorite_title');name.value=title;name.setAttribute( 'aria-label',t('community_favorite_title'));name.className='link-title';
 const address=document.createElement('input');address.type='url';address.placeholder='https://example.org/';address.value=url;address.setAttribute('aria-label',t('community_allowed_url'));address.style.minWidth='min(460px, 85vw)';address.className='link-url';
 const remove=document.createElement('button');remove.type='button';remove.textContent=t('remove');remove.onclick=()=>row.remove();
 row.append(name,address,remove);host.append(row);
}
async function loadLinks(){
 try{const data=await request('/api/admin/plugin-apps/links');$('community-links-rows').replaceChildren();
 $('community-links-allowed').value=(data.allowedUrls||[]).join('\n');
 for(const entry of data.favorites||[])addFavorite(entry.title,entry.url);
 notify('community-links-status',t('community_favorites_loaded').replace('{count}',String((data.favorites||[]).length)));
 }catch(e){notify('community-links-status',e.message,true)}
}
async function saveLinks(){
 const rows=[...document.querySelectorAll('#community-links-rows > div')];
 const favorites=rows.map(row=>({title:row.querySelector('.link-title').value.trim(),url:row.querySelector('.link-url').value.trim()}));
 const allowedUrls=[...new Set([...$('community-links-allowed').value.split(/\r?\n/).map(x=>x.trim()).filter(Boolean),...favorites.map(f=>f.url)])];
 try{await request('/api/admin/plugin-apps/links',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({allowedUrls,favorites})});
 notify('community-links-status',t('community_favorites_saved'));}catch(e){notify('community-links-status',e.message,true)}
}
async function loadHA(){
 try{
 const cfg=await request('/api/admin/plugin-apps/homeassistant');
 $('community-ha-enabled').checked=!!cfg.enabled;
 $('community-ha-url').value=cfg.url||'';
 $('community-ha-token').value='';
 $('community-ha-token').placeholder=cfg.tokenConfigured?t('provider_token_hint'):t('community_ha_token');
 $('community-ha-entities').value=(cfg.entities||[]).map(e=>e.entity_id+' | '+(e.name||'')+' | '+(e.actions||[]).join(',')).join('\n');
 notify('community-ha-status',cfg.tokenConfigured?t('community_token_configured'):t('community_token_missing'));
 }catch(e){notify('community-ha-status',e.message,true)}
}
async function saveHA(){
 const entities=[];const lines=$('community-ha-entities').value.split(/\r?\n/);
 for(const raw of lines){if(!raw.trim())continue;const bits=raw.split('|').map(x=>x.trim());
 if(bits.length!==3){notify('community-ha-status',t('community_invalid_line').replace('{line}',()=>raw),true);return}
 entities.push({entity_id:bits[0],name:bits[1],actions:bits[2]?bits[2].split(',').map(s=>s.trim()):[]});
 }
 try{await request('/api/admin/plugin-apps/homeassistant',{
 method:'PUT',headers:{'Content-Type':'application/json'},
 body:JSON.stringify({enabled:$('community-ha-enabled').checked,url:$('community-ha-url').value.trim(),
 token:$('community-ha-token').value.trim(),entities})
 });$('community-ha-token').value='';notify('community-ha-status',t('community_child_access_saved'));await loadHA();
 }catch(e){notify('community-ha-status',e.message,true)}
}
document.addEventListener('DOMContentLoaded',()=>{
 if(!$('community-links-config'))return;
 $('community-links-add').addEventListener('click',()=>addFavorite());
 $('community-links-save').addEventListener('click',saveLinks);
 $('community-ha-save').addEventListener('click',saveHA);
 $('community-links-config').addEventListener('toggle',()=>{if($('community-links-config').open)loadLinks()});
 $('community-ha-config').addEventListener('toggle',()=>{if($('community-ha-config').open)loadHA()});
});
})();