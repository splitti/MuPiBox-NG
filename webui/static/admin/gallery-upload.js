// Photos from the phone into the photo folder of the box. The browser turns
// and shrinks every picture and sends a JPEG: formats only the phone knows
// (HEIC on an iPhone) and the place where a photo was taken stay there.
const GALLERY_UPLOAD_EDGE=1920,GALLERY_UPLOAD_SHOWN=60;
let galleryUploadBusy=false,galleryUploadShown=GALLERY_UPLOAD_SHOWN;
function galleryUploadPath(album,name){
 return '/api/admin/gallery/photos/'+encodeURIComponent(album)+(name===undefined?'':'/'+encodeURIComponent(name))
}
// A name the box accepts, without the ending of the original.
function galleryUploadCleanName(value){
 return String(value||'').replace(/\.[a-z0-9]{2,5}$/i,'').replace(/[\u0000-\u001f\u007f/\\]/g,' ').replace(/^[.\s]+/,'').trim().slice(0,80).trim()||'Foto'
}
async function galleryUploadDecode(file){
 try{return await createImageBitmap(file,{imageOrientation:'from-image'})}
 catch(_){
  // Safari shows HEIC in a page even where createImageBitmap refuses it. A
  // data address, because the page allows no blob: pictures.
  const address=await new Promise((resolve,reject)=>{const reader=new FileReader();reader.onload=()=>resolve(reader.result);reader.onerror=()=>reject(reader.error);reader.readAsDataURL(file)});
  const image=new Image();image.src=address;await image.decode();return image
 }
}
async function galleryUploadJPEG(file,edge=GALLERY_UPLOAD_EDGE,background='#000'){
 const picture=await galleryUploadDecode(file);
 const width=picture.naturalWidth||picture.width,height=picture.naturalHeight||picture.height;
 const scale=Math.min(1,edge/Math.max(width,height));
 const canvas=document.createElement('canvas');canvas.width=Math.max(1,Math.round(width*scale));canvas.height=Math.max(1,Math.round(height*scale));
 const context=canvas.getContext('2d');context.imageSmoothingQuality='high';
 context.fillStyle=background;context.fillRect(0,0,canvas.width,canvas.height);
 context.drawImage(picture,0,0,canvas.width,canvas.height);
 picture.close?.();
 const jpeg=await new Promise(resolve=>canvas.toBlob(resolve,'image/jpeg',.86));
 canvas.width=canvas.height=0;
 if(!jpeg)throw new Error('canvas');
 return jpeg
}
function galleryUploadAlbum(){
 const select=$('gallery-upload-album');
 return select.value===''?$('gallery-upload-new').value.trim():select.value
}
// Says so and returns false while a new album has no name.
function galleryUploadNamed(){
 if(galleryUploadAlbum())return true;
 $('gallery-upload-status').textContent=t('gallery_upload_name_first','Bitte zuerst einen Namen für das neue Album eingeben.');
 $('gallery-upload-new').focus();return false
}
function galleryUploadToggle(){
 $('gallery-upload-new-row').hidden=$('gallery-upload-album').value!==''
}
async function loadGalleryUpload(preferred=$('gallery-upload-album').value){
 const select=$('gallery-upload-album');
 try{
  const data=await request('/api/admin/gallery/photos');
  const added=document.createElement('option');added.value='';added.textContent=t('gallery_upload_new','Neues Album …');
  select.replaceChildren(...data.albums.map(album=>{const option=document.createElement('option');option.value=album.name;option.textContent=album.name+' ('+album.count+')';return option}),added);
  select.value=data.albums.some(album=>album.name===preferred)?preferred:data.albums[0]?.name||'';
  $('gallery-upload-off').hidden=data.enabled;
  $('gallery-upload-choose').disabled=galleryUploadBusy
 }catch(e){$('gallery-upload-status').textContent=e.message;$('gallery-upload-choose').disabled=true}
 galleryUploadToggle();
 await showGalleryUploadPhotos()
}
async function showGalleryUploadPhotos(){
 const grid=$('gallery-upload-photos'),more=$('gallery-upload-more'),album=$('gallery-upload-album').value;
 more.hidden=true;
 if(!album||!$('gallery-upload-manage').open){grid.replaceChildren();return}
 try{
  const {photos}=await request(galleryUploadPath(album));
  if(album!==$('gallery-upload-album').value)return;
  grid.replaceChildren(...photos.slice(0,galleryUploadShown).map(name=>{
   const tile=document.createElement('figure'),image=document.createElement('img'),remove=document.createElement('button');
   image.loading='lazy';image.decoding='async';image.alt=name;image.title=name;image.src=galleryUploadPath(album,name);
   remove.type='button';remove.className='danger';remove.textContent='×';remove.title=t('gallery_upload_delete','Foto löschen');
   remove.setAttribute('aria-label',remove.title+': '+name);
   remove.onclick=()=>void removeGalleryUploadPhoto(album,name);
   tile.append(image,remove);return tile
  }));
  more.hidden=photos.length<=galleryUploadShown
 }catch(e){grid.replaceChildren();$('gallery-upload-status').textContent=e.message}
}
async function removeGalleryUploadPhoto(album,name){
 if(!window.confirm(t('gallery_upload_delete_ask','„{name}“ von der Box löschen? Das lässt sich nicht rückgängig machen.').replace('{name}',()=>name)))return;
 try{await request(galleryUploadPath(album,name),{method:'DELETE'})}
 catch(e){message(e.message,true)}
 await loadGalleryUpload(album)
}
async function sendGalleryPhotos(files){
 const list=Array.from(files||[]),album=galleryUploadAlbum(),status=$('gallery-upload-status');
 if(!list.length||galleryUploadBusy||!galleryUploadNamed())return;
 const progress=$('gallery-upload-progress'),problems=[];let sent=0;
 galleryUploadBusy=true;$('gallery-upload-choose').disabled=true;progress.hidden=false;progress.max=list.length;progress.value=0;
 for(const file of list){
  status.textContent=t('gallery_upload_running','Foto {n} von {total} …').replace('{n}',progress.value+1).replace('{total}',list.length);
  try{
   let picture;
   try{picture=await galleryUploadJPEG(file)}
   catch(_){throw new Error(t('gallery_upload_unreadable','dieser Browser kann die Datei nicht lesen'))}
   await request(galleryUploadPath(album,galleryUploadCleanName(file.name)+'.jpg'),{method:'PUT',body:picture,headers:{'Content-Type':'image/jpeg'}});
   sent++
  }catch(e){
   problems.push(file.name+': '+e.message);
   // Signed out or no room: the rest would fail the same way.
   if(e.status===401||e.status===507)break
  }
  progress.value++
 }
 galleryUploadBusy=false;progress.hidden=true;$('gallery-upload-files').value='';
 await loadGalleryUpload(sent?album:undefined);
 if(sent)$('gallery-upload-new').value='';
 status.textContent=[t('gallery_upload_done','{sent} von {total} Fotos sind auf der Box.').replace('{sent}',sent).replace('{total}',list.length),...problems.slice(0,5)].join('\n')
}
$('gallery-upload-choose').onclick=()=>{if(galleryUploadNamed())$('gallery-upload-files').click()};
$('gallery-upload-files').onchange=event=>void sendGalleryPhotos(event.target.files);
$('gallery-upload-album').onchange=()=>{galleryUploadShown=GALLERY_UPLOAD_SHOWN;galleryUploadToggle();void showGalleryUploadPhotos()};
$('gallery-upload-manage').ontoggle=()=>void showGalleryUploadPhotos();
$('gallery-upload-more').onclick=()=>{galleryUploadShown+=GALLERY_UPLOAD_SHOWN;void showGalleryUploadPhotos()};
