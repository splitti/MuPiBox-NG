'use strict';
// The shell is network-first. Offline copies are scoped to the admin PWA;
// each worker revision removes its older caches after activation.
const CACHE='mupibox-admin-v74';
const STATIC=[
 '/admin/fonts/IBMPlexMono-Regular.ttf',
 '/admin/',
 '/admin/admin.css',
 '/admin/gpio-inventory.css',
 '/admin/content-bulk-editor.css',
 '/admin/content-bulk-editor.js',
 '/admin/listening-history.js',
 '/admin/themes.css',
 '/admin/appearance.css',
 '/admin/classic-navigation.css',
 '/admin/admin.js',
 '/admin/wireguard.js',
 '/admin/certificate.js',
 '/admin/remote.js',
 '/admin/media-target.js',
 '/admin/inputs.js',
 '/admin/children.js',
 '/admin/phone.js',
 '/admin/rfid-extra.js',
 '/admin/podcast-rules.js',
 '/admin/listening-marks.js',
 '/admin/cover-search.js',
 '/admin/display-extras.js',
'/admin/oled.js',
'/admin/ble-reader.js',
 '/admin/network-status.js',
 '/admin/network-control.js',
 '/admin/app-updates.js',
 '/admin/effects-preview.js',
 '/admin/first-run.js',
 '/admin/first-run.css',
 '/admin/assets/first-run/ng.webp',
 '/admin/assets/first-run/classic.webp',
 '/admin/assets/first-run/phonie.webp',
 '/admin/gpio-inventory.js',
 '/admin/statusbar-settings.js',
 '/admin/media-search.js','/admin/usb-media.js',
 '/admin/store-model.js',
 '/admin/theme-preview.js',
 '/admin/start-updates.js',
 '/admin/nas-trash.js',
 '/admin/ma-library.js',
 '/admin/plugin-apps.js',
 '/admin/donations.js',
 '/admin/notice-settings.js',
 '/admin/alarms.js',
 '/admin/wled-settings.js',
 '/admin/audiobookshelf-settings.js',
 '/admin/tidal-app.js',
 '/admin/display-output.js',
 '/admin/gallery-nextcloud.js',
'/admin/gallery-photoprism.js',
'/admin/gallery-cloud.js',
'/admin/gallery-upload.js',
'/admin/jellyfin-login.js',
'/admin/gallery-video.js','/admin/retro-skin.js',
 '/admin/spotify-subscriptions.js',
 '/admin/classic-navigation.js',
 '/admin/classic-home.js?v=5',
 '/admin/settings-navigation.js',
 '/admin/terminal.js',
 '/admin/terminal.css',
 '/admin/terminal-standalone.css',
 '/admin/terminal-standalone.js',
 '/admin/fonts/NotoSansMono-Regular.ttf',
 '/admin/battery-history.js',
 '/admin/manifest.webmanifest',
 '/assets/brand/favicon-admin-192.png',
 '/assets/brand/favicon-admin-512.png'
];
self.addEventListener('install',event=>{
 event.waitUntil(caches.open(CACHE).then(cache=>cache.addAll(STATIC)).then(()=>self.skipWaiting()));
});
self.addEventListener('activate',event=>{
 event.waitUntil(caches.keys().then(keys=>Promise.all(keys.filter(key=>key.startsWith('mupibox-admin-')&&key!==CACHE).map(key=>caches.delete(key)))).then(()=>self.clients.claim()));
});
self.addEventListener('fetch',event=>{
 const request=event.request;
 const url=new URL(request.url);
 if(request.method!=='GET'||url.origin!==self.location.origin||url.pathname.startsWith('/api/')||url.pathname==='/admin/version'||url.pathname==='/admin/terminal-standalone.html'||url.pathname==='/admin/terminal-wterm.html')return;
 event.respondWith(fetch(request).then(response=>{
  if(response.ok){
   const copy=response.clone();
   event.waitUntil(caches.open(CACHE).then(cache=>cache.put(request,copy)).catch(()=>{}));
  }
  return response;
 }).catch(async()=>{
  // Cache lookup ignores ?v= so newly versioned assets still work offline.
  const cached=await caches.match(request,{ignoreSearch:true});
  if(cached)return cached;
  // Only a document navigation may fall back to the admin shell. Never
  // serve HTML instead of a missing JS/CSS asset (causes a broken UI).
  if(request.mode==='navigate'){
   const shell=await caches.match('/admin/');
   if(shell)return shell;
  }
  return new Response('Offline',{status:503,headers:{'Content-Type':'text/plain'}});
 }));
});