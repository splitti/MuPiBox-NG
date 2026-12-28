// Videos in the photo gallery: one switch, saved at once. Switching it on
// installs the display's video module if it is missing.
let galleryVideoPoll=0;
function showGalleryVideo(data){
 $('gallery-video-enabled').checked=!!data.enabled;
 const installing=data.enabled&&!data.installed&&(data.install_state==='activating'||data.install_state==='active');
 const failed=data.enabled&&!data.installed&&!installing;
 $('gallery-video-status').textContent=!data.enabled?t('gallery_video_off','Videos werden nicht gezeigt.')
  :data.installed?t('gallery_video_ready','Videos werden gezeigt.')
  :installing?t('gallery_video_installing','Das Videomodul wird installiert …')
  :t('gallery_video_failed','Das Videomodul ist noch nicht installiert. Prüfe Internet und Speicherplatz.');
 $('gallery-video-retry').hidden=!failed;
 clearTimeout(galleryVideoPoll);
 if(installing)galleryVideoPoll=setTimeout(loadGalleryVideo,5000)
}
async function loadGalleryVideo(){
 try{showGalleryVideo(await request('/api/admin/gallery/videos'))}
 catch(e){$('gallery-video-status').textContent=e.message}
}
async function saveGalleryVideo(){
 try{
  showGalleryVideo(await request('/api/admin/gallery/videos',{method:'PUT',body:JSON.stringify({enabled:$('gallery-video-enabled').checked})}));
  // The installer needs a moment before it reports that it runs.
  clearTimeout(galleryVideoPoll);galleryVideoPoll=setTimeout(loadGalleryVideo,3000)
 }catch(e){$('gallery-video-status').textContent=e.message}
}
$('gallery-video-enabled').onchange=saveGalleryVideo;
$('gallery-video-retry').onclick=saveGalleryVideo;
document.addEventListener('mupibox-admin-route',event=>{
 if(event.detail.view==='providers'&&event.detail.subview==='gallery')void loadGalleryVideo()
});

// Switching the gallery on creates no tile, so the page offers one as long as
// the display has none. The usual "add media source" dialog does the work.
function showGalleryTileOffer(){
 const placed=(navigation.categories||[]).some(category=>(category.rows||[]).some(row=>row.provider==='gallery'));
 $('gallery-tile-offer').hidden=placed||!settings?.services?.gallery?.enabled
}
$('gallery-tile-add').onclick=()=>openAddMediaWizard('','gallery');
document.addEventListener('mupibox-admin-route',event=>{
 if(event.detail.view==='providers'&&event.detail.subview==='gallery')showGalleryTileOffer()
});
// The dialog and the switch above change what the offer depends on.
document.addEventListener('click',()=>setTimeout(showGalleryTileOffer,400));
