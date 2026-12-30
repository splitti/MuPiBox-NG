// Synology Photos and shared iCloud albums, each saved on its own.
let gallerySynologyStored={albums:[]};
function gallerySynologyChosen(){
 const boxes=document.querySelectorAll('#gallery-synology-albums input[data-synology-album]');
 // The list was not opened: keep what is stored.
 if(!boxes.length)return gallerySynologyStored.albums||[];
 return Array.from(boxes).filter(box=>box.checked).map(box=>box.dataset.synologyAlbum)
}
function showGallerySynology(data){
 const config=data.config;gallerySynologyStored=config;
 $('gallery-synology-enabled').checked=!!config.enabled;
 $('gallery-synology-url').value=config.url||'';
 $('gallery-synology-account').value=config.account||'';
 $('gallery-synology-password').value='';
 $('gallery-synology-status').textContent=data.password_configured
  ?t('gallery_synology_connected','Angemeldet. Das Passwort ist gespeichert.')+(config.cert_sha256?' '+t('gallery_cert_trusted','Eigenes Zertifikat bestätigt.'):'')
  :t('gallery_nextcloud_not_connected','Noch nicht angemeldet.')
}
async function loadGallerySynologyAlbums(){
 const list=$('gallery-synology-albums');
 const data=await request('/api/admin/gallery/synology/albums');
 list.replaceChildren(...data.albums.map(album=>{
  const label=document.createElement('label'),box=document.createElement('input'),name=document.createElement('span');
  label.className='toggle';box.type='checkbox';box.dataset.synologyAlbum=album.id;
  box.checked=(gallerySynologyStored.albums||[]).includes(album.id);
  name.textContent=album.name+' ('+album.count+(album.shared?', '+t('gallery_synology_shared','geteilt'):'')+')';
  label.append(box,' ',name);return label
 }));
 if(!data.albums.length)list.textContent=t('gallery_nextcloud_no_albums','Keine Alben gefunden.')
}
async function loadGallerySynology(){
 try{
  $('gallery-synology-albums').replaceChildren();
  const data=await request('/api/admin/gallery/synology');
  showGallerySynology(data);
  if(data.password_configured)await loadGallerySynologyAlbums()
 }catch(e){$('gallery-synology-status').textContent=e.message}
}
async function saveGallerySynology(){
 const body={enabled:$('gallery-synology-enabled').checked,url:$('gallery-synology-url').value.trim(),account:$('gallery-synology-account').value.trim(),password:$('gallery-synology-password').value,albums:gallerySynologyChosen()};
 const send=()=>request('/api/admin/gallery/synology',{method:'PUT',body:JSON.stringify(body)});
 try{
  let data;
  try{data=await send()}
  catch(e){
   body.cert_sha256=galleryTrustCertificate(e);
   if(!body.cert_sha256)throw e;
   data=await send()
  }
  showGallerySynology(data);
  await loadGallerySynologyAlbums()
 }catch(e){$('gallery-synology-status').textContent=e.message}
}
async function removeGallerySynology(){
 try{
  showGallerySynology(await request('/api/admin/gallery/synology',{method:'DELETE'}));
  $('gallery-synology-albums').replaceChildren()
 }catch(e){$('gallery-synology-status').textContent=e.message}
}

function showGalleryICloud(data){
 $('gallery-icloud-enabled').checked=!!data.enabled;
 $('gallery-icloud-status').textContent='';
 const list=$('gallery-icloud-albums');
 list.replaceChildren(...data.albums.map(album=>{
  const row=document.createElement('div'),name=document.createElement('span'),remove=document.createElement('button');
  row.className='toolbar';name.textContent=album.title||'iCloud';
  remove.type='button';remove.dataset.icloudAlbum=album.id;remove.textContent=t('gallery_icloud_remove','Entfernen');
  remove.setAttribute('aria-label',remove.textContent+': '+name.textContent);
  remove.onclick=()=>changeGalleryICloud('/albums/'+encodeURIComponent(album.id),{method:'DELETE'});
  row.append(name,' ',remove);return row
 }));
 if(!data.albums.length)list.textContent=t('gallery_icloud_none','Noch kein Album hinzugefügt.')
}
async function changeGalleryICloud(path,options){
 try{showGalleryICloud(await request('/api/admin/gallery/icloud'+path,options));return true}
 catch(e){$('gallery-icloud-status').textContent=e.message;return false}
}
async function addGalleryICloud(){
 const button=$('gallery-icloud-add'),link=$('gallery-icloud-link');
 button.disabled=true;$('gallery-icloud-status').textContent=t('gallery_icloud_reading','Album wird gelesen …');
 if(await changeGalleryICloud('/albums',{method:'POST',body:JSON.stringify({link:link.value.trim()})}))link.value='';
 button.disabled=false
}
$('gallery-synology-save').onclick=saveGallerySynology;
$('gallery-synology-remove').onclick=removeGallerySynology;
$('gallery-icloud-add').onclick=addGalleryICloud;
$('gallery-icloud-enabled').onchange=async event=>{
 const wanted=event.target.checked;
 if(!await changeGalleryICloud('',{method:'PUT',body:JSON.stringify({enabled:wanted})}))event.target.checked=!wanted
};
document.addEventListener('mupibox-admin-route',event=>{
 if(event.detail.view==='providers'&&event.detail.subview==='gallery'){void loadGallerySynology();void changeGalleryICloud('')}
});
