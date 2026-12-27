// Nextcloud photo albums: sign in, choose albums, saved on their own.
function galleryNextcloudValues(albums){
 const value=id=>$('gallery-nextcloud-'+id);
 return {enabled:value('enabled').checked,url:value('url').value.trim(),account:value('account').value.trim(),password:value('password').value,albums}
}
function galleryNextcloudChosen(){
 const boxes=document.querySelectorAll('#gallery-nextcloud-albums input[data-nextcloud-album]');
 // The list was not opened: keep what is stored.
 if(!boxes.length)return galleryNextcloudStored.albums||[];
 return Array.from(boxes).filter(box=>box.checked).map(box=>box.dataset.nextcloudAlbum)
}
let galleryNextcloudStored={albums:[]};
function showGalleryNextcloud(data){
 const config=data.config;galleryNextcloudStored=config;
 $('gallery-nextcloud-enabled').checked=!!config.enabled;
 $('gallery-nextcloud-url').value=config.url||'';
 $('gallery-nextcloud-account').value=config.account||'';
 $('gallery-nextcloud-password').value='';
 $('gallery-nextcloud-status').textContent=data.password_configured
  ?t('gallery_nextcloud_connected','Angemeldet. Das App-Passwort ist gespeichert.')
  :t('gallery_nextcloud_not_connected','Noch nicht angemeldet.')
}
async function loadGalleryNextcloudAlbums(){
 const list=$('gallery-nextcloud-albums');
 const data=await request('/api/admin/gallery/nextcloud/albums');
 list.replaceChildren(...data.albums.map(album=>{
  const label=document.createElement('label'),box=document.createElement('input'),name=document.createElement('span');
  label.className='toggle';box.type='checkbox';box.dataset.nextcloudAlbum=album.id;
  box.checked=(galleryNextcloudStored.albums||[]).includes(album.id);
  name.textContent=album.name+' ('+album.count+')'+(album.shared?' · '+t('gallery_nextcloud_shared','geteilt'):'');
  label.append(box,' ',name);return label
 }));
 if(!data.albums.length)list.textContent=t('gallery_nextcloud_no_albums','Keine Alben gefunden.')
}
async function loadGalleryNextcloud(){
 try{
  $('gallery-nextcloud-albums').replaceChildren();
  const data=await request('/api/admin/gallery/nextcloud');
  showGalleryNextcloud(data);
  // Show the chosen albums again right away.
  if(data.password_configured)await loadGalleryNextcloudAlbums()
 }catch(e){$('gallery-nextcloud-status').textContent=e.message}
}
async function saveGalleryNextcloud(){
 const status=$('gallery-nextcloud-status');
 try{
  showGalleryNextcloud(await request('/api/admin/gallery/nextcloud',{method:'PUT',body:JSON.stringify(galleryNextcloudValues(galleryNextcloudChosen()))}));
  await loadGalleryNextcloudAlbums()
 }catch(e){status.textContent=e.message}
}
async function removeGalleryNextcloud(){
 try{
  showGalleryNextcloud(await request('/api/admin/gallery/nextcloud',{method:'DELETE'}));
  $('gallery-nextcloud-albums').replaceChildren()
 }catch(e){$('gallery-nextcloud-status').textContent=e.message}
}
$('gallery-nextcloud-save').onclick=saveGalleryNextcloud;
$('gallery-nextcloud-remove').onclick=removeGalleryNextcloud;
