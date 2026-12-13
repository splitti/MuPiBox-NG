'use strict';

(()=>{
 const strings={
  en:{pageTitle:'MuPiBox · Sign in',loading:'Completing sign-in …',privacy:'Your credentials remain with the provider and on your MuPiBox. This page stores nothing.',close:'Close window',manual:'Manual return',fallback:'If the MuPiBox admin window is no longer open, you can use this address there as the callback URL:',cancelled:'Sign-in cancelled',confirmed:' confirmed',returning:'The confirmation is now being returned directly to your MuPiBox.',openerGone:' The original MuPiBox admin window can no longer be reached.'},
  de:{pageTitle:'MuPiBox · Anmeldung',loading:'Anmeldung wird abgeschlossen …',privacy:'Die Zugangsdaten bleiben beim Anbieter und auf deiner MuPiBox. Diese Seite speichert nichts.',close:'Fenster schließen',manual:'Manuelle Rückgabe',fallback:'Falls das MuPiBox-Adminfenster nicht mehr offen ist, kannst du diese Adresse dort als Callback verwenden:',cancelled:'Anmeldung abgebrochen',confirmed:' wurde bestätigt',returning:'Die Bestätigung wird jetzt direkt an deine MuPiBox zurückgegeben.',openerGone:' Das ursprüngliche MuPiBox-Adminfenster kann nicht mehr erreicht werden.'}
 };
 function decodeOriginFromWindowName(){
  const marker='mupibox-oauth:';
  const name=String(window.name||'');
  const pos=name.indexOf(marker);if(pos<0)return '';
  let raw=name.slice(pos+marker.length).replace(/-/g,'+').replace(/_/g,'/');
  while(raw.length%4)raw+='=';
  try{
   const origin=atob(raw),url=new URL(origin);
   if(url.origin!==origin||!['http:','https:'].includes(url.protocol))return '';
   return origin
  }catch{return ''}
 }
 let lang='en';
 try{
  const stored=localStorage.getItem('mupibox.app.language.v1');
  const browser=(navigator.languages?.[0]||navigator.language||'').toLowerCase();
  lang=stored?(stored==='de'?'de':'en'):((browser==='de'||browser.startsWith('de-'))?'de':'en')
 }catch{}
 const tr=strings[lang];
 document.documentElement.lang=lang;document.title=tr.pageTitle;
 const provider=location.pathname.includes('/audible/')?'audible':'spotify';
 const params=new URLSearchParams(location.search);
 const error=params.get('error')||'';
 const payload={
  type:'mupibox-oauth-callback',provider,url:location.href,
  code:params.get('code')||params.get('openid.oa2.authorization_code')||'',
  state:params.get('state')||'',relay_state:params.get('relay_state')||'',
  error,error_description:params.get('error_description')||''
 };
 const title=document.getElementById('title'),message=document.getElementById('message');
 const close=document.getElementById('close'),fallback=document.getElementById('fallback');
 title.textContent=tr.loading;message.textContent=tr.privacy;close.textContent=tr.close;
 document.getElementById('fallback-summary').textContent=tr.manual;
 document.getElementById('fallback-text').textContent=tr.fallback;
 document.getElementById('url').textContent=location.href;
 close.addEventListener('click',()=>window.close());
 if(error){
  title.textContent=tr.cancelled;title.className='err';message.textContent=payload.error_description||error
 }else{
  title.textContent=(provider==='audible'?'Audible':'Spotify')+tr.confirmed;title.className='ok';message.textContent=tr.returning
 }
 const targetOrigin=decodeOriginFromWindowName();
 if(targetOrigin&&window.opener&&!window.opener.closed){
  try{window.opener.postMessage(payload,targetOrigin)}catch{}
  close.hidden=false;setTimeout(()=>window.close(),1200)
 }else{
  message.textContent+=tr.openerGone;fallback.hidden=false;close.hidden=false
 }
})();
