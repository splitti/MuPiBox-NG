const CACHE='mupibox-app-v25';
const APP_SHELL=[
 './',
 'index.html',
 'app.css?v=16',
 'app.js?v=24',
 'manifest.webmanifest',
 'icons/mupibox-192.png',
 'icons/mupibox-512.png'
];
const shellURLs=new Set(APP_SHELL.map(path=>new URL(path,self.registration.scope).href));
self.addEventListener('install',event=>{
 event.waitUntil(caches.open(CACHE).then(cache=>cache.addAll(APP_SHELL)).then(()=>self.skipWaiting()))
});
self.addEventListener('activate',event=>{
 event.waitUntil(caches.keys().then(keys=>Promise.all(keys.filter(key=>key.startsWith('mupibox-app-')&&key!==CACHE).map(key=>caches.delete(key)))).then(()=>self.clients.claim()))
});
self.addEventListener('fetch',event=>{
 const request=event.request;
 const url=new URL(request.url);
 if(request.method!=='GET'||url.origin!==self.location.origin||!shellURLs.has(url.href))return;
 event.respondWith(fetch(request).then(response=>{
  if(response.ok)caches.open(CACHE).then(cache=>cache.put(request,response.clone()));
  return response
 }).catch(()=>caches.open(CACHE).then(cache=>cache.match(request).then(cached=>cached||(request.mode==='navigate'?cache.match(new URL('./',self.registration.scope).href):Response.error())))))
});