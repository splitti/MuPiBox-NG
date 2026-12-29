// PhotoPrism albums: sign in, choose albums, saved on their own.
let galleryPhotoprismStored={albums:[]};
function galleryPhotoprismChosen(){
 const boxes=document.querySelectorAll('#gallery-photoprism-albums input[data-photoprism-album]');
 // The list was not opened: keep what is stored.
 if(!boxes.length)return galleryPhotoprismStored.albums||[];
 return Array.from(boxes).filter(box=>box.checked).map(box=>box.dataset.photoprismAlbum)
}
function showGalleryPhotoprism(data){
 const config=data.config;galleryPhotoprismStored=config;
 $('gallery-photoprism-enabled').checked=!!config.enabled;
 $('gallery-photoprism-url').value=config.url||'';
 $('gallery-photoprism-password').value='';
 $('gallery-photoprism-status').textContent=data.password_configured
  ?t('gallery_nextcloud_connected','Angemeldet. Das App-Passwort ist gespeichert.')+(config.cert_sha256?' '+t('gallery_cert_trusted','Eigenes Zertifikat bestätigt.'):'')
  :t('gallery_nextcloud_not_connected','Noch nicht angemeldet.')
}
async function loadGalleryPhotoprismAlbums(){
 const list=$('gallery-photoprism-albums');
 const data=await request('/api/admin/gallery/photoprism/albums');
 list.replaceChildren(...data.albums.map(album=>{
  const label=document.createElement('label'),box=document.createElement('input'),name=document.createElement('span');
  label.className='toggle';box.type='checkbox';box.dataset.photoprismAlbum=album.UID;
  box.checked=(galleryPhotoprismStored.albums||[]).includes(album.UID);
  name.textContent=album.Title+' ('+album.PhotoCount+')';
  label.append(box,' ',name);return label
 }));
 if(!data.albums.length)list.textContent=t('gallery_nextcloud_no_albums','Keine Alben gefunden.')
}
async function loadGalleryPhotoprism(){
 try{
  $('gallery-photoprism-albums').replaceChildren();
  const data=await request('/api/admin/gallery/photoprism');
  showGalleryPhotoprism(data);
  if(data.password_configured)await loadGalleryPhotoprismAlbums()
 }catch(e){$('gallery-photoprism-status').textContent=e.message}
}
async function saveGalleryPhotoprism(){
 const status=$('gallery-photoprism-status');
 const body={enabled:$('gallery-photoprism-enabled').checked,url:$('gallery-photoprism-url').value.trim(),password:$('gallery-photoprism-password').value,albums:galleryPhotoprismChosen()};
 const send=()=>request('/api/admin/gallery/photoprism',{method:'PUT',body:JSON.stringify(body)});
 try{
  let data;
  try{data=await send()}
  catch(e){
   body.cert_sha256=galleryTrustCertificate(e);
   if(!body.cert_sha256)throw e;
   data=await send()
  }
  showGalleryPhotoprism(data);
  await loadGalleryPhotoprismAlbums()
 }catch(e){status.textContent=e.message}
}
async function removeGalleryPhotoprism(){
 try{
  showGalleryPhotoprism(await request('/api/admin/gallery/photoprism',{method:'DELETE'}));
  $('gallery-photoprism-albums').replaceChildren()
 }catch(e){$('gallery-photoprism-status').textContent=e.message}
}
$('gallery-photoprism-save').onclick=saveGalleryPhotoprism;
$('gallery-photoprism-remove').onclick=removeGalleryPhotoprism;
document.addEventListener('mupibox-admin-route',event=>{
 if(event.detail.view==='providers'&&event.detail.subview==='gallery')void loadGalleryPhotoprism()
});
