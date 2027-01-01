'use strict';
// DE/EN text catalog shared by the public library and player. The configured
// Admin language is respected; the public page offers its own local choice.
const LIBRARY_EN = {
  "Bibliothek": "Library",
  "Entdecken & Abspielen": "Explore & Play",
  "Medien der Box durchsuchen, öffnen und verwalten.": "Browse, open and manage the media on your MuPiBox.",
  "Deine Musik, Hörspiele und Geschichten – direkt auf der MuPiBox starten.": "Your music and stories – play them directly on MuPiBox.",
  "Musik, Hörspiele und Medien auf der Box suchen …": "Search for music, stories and media on the box …",
  "Alle eingerichteten Medien und NAS-Titel durchsuchen": "Search all configured media and NAS titles",
  "Medienquelle filtern": "Filter media sources",
  "Bibliotheksbereiche": "Library sections",
  "Bibliothekspfad": "Library path",
  "Kategorien": "Categories",
  "Künstler": "Artists",
  "Alben": "Albums",
  "Hörspiele": "Audio stories",
  "Ordner": "Folders",
  "Verwalten": "Manage",
  "Lokale Medien verwalten": "Manage local media",
  "Ordner löschen": "Delete folder",
  "Datei löschen": "Delete file",
  "Herunterladen": "Download",
  "Der Download ist {size} groß. Jetzt herunterladen?": "The download is {size}. Download it now?",
  "Verzeichnisinhalt wird geladen …": "Loading folder contents …",
  "Keine lokalen Dateien oder Ordner gefunden.": "No local files or folders found.",
  "Zurück": "Back",
  "Fertig": "Done",
  "Mit NAS synchronisiert": "Synced with NAS",
  "NAS-Kopie": "NAS copy",
  "Die NAS-Synchronisierung muss vor dem Löschen beendet werden.": "Stop NAS sync before deleting.",
  "Löschen ist endgültig. Ordner werden samt Unterordnern und Dateien gelöscht. Es gibt keinen Papierkorb. Sichere wichtige Dateien zuerst.": "Deletion is permanent. Folders are deleted with all subfolders and files. There is no trash. Back up important files first.",
  "Beim Löschen kann die Wiedergabe stoppen. RFID-Karten, Sammlungen und andere Verweise auf gelöschte Dateien können danach ins Leere zeigen. Lass Kopier- und Upload-Vorgänge vorher fertig werden.": "Deletion can stop playback. RFID cards, collections and other references to deleted files may stop working. Let copies and uploads finish first.",
  "NAS-Ziele sind geschützt. Wenn ein Löschvorgang unterbrochen wird, können bereits einzelne Dateien entfernt sein.": "NAS destinations are protected. If deletion is interrupted, some files may already have been removed.",

  "Datei oder Ordner dauerhaft löschen?": "Permanently delete this file or folder?",
  "Dieser Vorgang kann nicht rückgängig gemacht werden.": "This action cannot be undone.",
  "Medien-Hauptordner": "Media root",
  "Lokale Medien löschen?": "Delete local media?",
  "Abbrechen": "Cancel",
  "Dauerhaft löschen": "Delete permanently",
  "Alle Quellen": "All sources",
  "Lokal": "Local",
  "Sammlungen": "Collections",
  "Quellen": "Sources",
  "Lade Medien …": "Loading media …",
  "Mindestens zwei Zeichen eingeben.": "Enter at least two characters.",
  "Suche": "Search",
  "Medien": "Media",
  " Treffer in deiner Bibliothek": " results in your library",
  " · erste ": " · first ",
  " angezeigt": " shown",
  "Keine Treffer in deiner Bibliothek.": "No results in your library.",
  "Weitere Treffer aus dem Spotify-Katalog": "More results from the Spotify catalog",
  "Zusätzlich kannst du den Spotify-Katalog durchsuchen. Das startet nur auf Klick eine externe Anfrage.": "You can also search the Spotify catalog. An external request is made only when you click.",
  "Spotify wird durchsucht …": "Searching Spotify …",
  "Spotify-Katalog durchsuchen": "Search Spotify catalog",
  "Keine weiteren Spotify-Treffer.": "No more Spotify matches.",
  "Keine passenden Medien gefunden": "No matching media found",
  "Gesucht werden eingerichtete Medien, lokale Dateien und indizierte NAS-Alben. Probiere einen kürzeren Begriff oder wähle „Alle Quellen“.": "The search covers configured media, local files and indexed NAS albums. Try a shorter term or select “All sources”.",
  "Spotify-Katalog nicht erreichbar.": "Spotify catalog unavailable.",
  "Spotify-Katalog ist für dieses Profil nicht freigegeben.": "The Spotify catalogue is not approved for this profile.",
  " Kategorien": " categories",
  "NAS-Alben kannst du oben über die Suche finden.": "Search for NAS albums above.",
  "Keine Kategorien für diese Quelle eingerichtet.": "No categories configured for this source.",
  " Inhalte": " items",
  " – Medien": " – media",
  "Neu veröffentlicht": "Recently published",
  "Player der MuPiBox": "MuPiBox player",
  "Wiedergabesteuerung": "Playback controls",
  "Vorheriger Titel": "Previous track",
  "Wiedergabe starten": "Start playback",
  "Nächster Titel": "Next track",
  "Stummschalten": "Mute",
  "Ton einschalten": "Unmute",
  "Lautstärke auf der Box": "Box volume",
  "Abspielposition": "Playback position",
  "Unbekannter Titel": "Unknown track",
  "Noch nichts ausgewählt": "Nothing selected yet",
  "Verbindung zur MuPiBox unterbrochen": "Connection to MuPiBox lost",
  "Wiedergabe auf der MuPiBox": "Playing on MuPiBox",
  "Starte Musik oder ein Hörspiel aus der Bibliothek.": "Start music or a story from the library.",
  "Wird abgespielt": "Playing",
  "Pausiert": "Paused",
  "Bereit": "Ready",
  "Wiedergabe fortsetzen": "Resume playback",
  "PLAYER · AUF DER BOX": "PLAYER · ON THE BOX",
  "Titelliste": "Track list",
  " Titel": " tracks",
  "Titel auswählen": "Choose a track",
  "Titel abspielen": "Play track",
  "Titelsprung": "Track selection",
  "Administration": "Administration",
  "Deine Musik": "Your music",
  "Favoriten": "Favorites",
  "Zu Favoriten hinzufügen": "Add to favorites",
  "Aus Favoriten entfernen": "Remove from favorites",
  "Noch keine Favoriten": "No favorites yet"
};
const MupiLibraryI18n = (() => {
 const publicView=!!document.getElementById('public-library-browser');
 let preferred='en';
 try { preferred=localStorage.getItem('mupibox-library-language')||'en'; } catch (_) {}
 const primary=String(navigator.language||'en').toLowerCase().split('-')[0];
 if(preferred==='en') { try { if(!localStorage.getItem('mupibox-library-language'))preferred=primary; } catch (_) {} }
 if(publicView)document.documentElement.lang=preferred==='de'?'de':'en';
 const lang=()=>String(document.documentElement.lang||'en').toLowerCase().split('-')[0];
 const t=(de)=>lang()==='de'?de:(LIBRARY_EN[de]||de);
 function translateDocument(){
  document.querySelectorAll('[data-library-i18n]').forEach(el=>{el.textContent=t(el.dataset.libraryI18n)});
  document.querySelectorAll('[data-library-i18n-aria]').forEach(el=>el.setAttribute('aria-label',t(el.dataset.libraryI18nAria)));
  document.querySelectorAll('[data-library-i18n-title]').forEach(el=>el.title=t(el.dataset.libraryI18nTitle));
 }
 if(publicView){
  const select=document.getElementById('mupi-library-language');
  if(select){select.value=lang();select.addEventListener('change',()=>{
    try{localStorage.setItem('mupibox-library-language',select.value)}catch(_){}
    document.documentElement.lang=select.value;translateDocument();
    // Refresh library and player to re-render the translated dynamic text.
    location.reload();
  })}
  translateDocument();
 }
 return {t,lang,translateDocument};
})();
window.MupiLibraryI18n=MupiLibraryI18n;

// Shared library browser: Admin enables deletion; the public /library/ view
// never creates deletion controls. Both use the existing box playback API.
(function(){
 const mounted=new WeakMap();
 const locale=()=>MupiLibraryI18n.lang();
 const LIB_T=MupiLibraryI18n.t;
 const label=labels=>labels?.[locale()]||labels?.[locale().split('-')[0]]||labels?.de||labels?.en||Object.values(labels||{})[0]||'';
 const api=async(path,opts)=>{
  const response=await fetch(path,{cache:'no-store',credentials:'same-origin',...opts});
  const data=await response.json().catch(()=>({}));
  if(!response.ok)throw new Error(data.error||'HTTP '+response.status);
  return data;
 };
 // The browser saves the file itself; large folders are asked about first.
 const download=async path=>{
  const url='/api/admin/library/download?path='+encodeURIComponent(path);
  const info=await api(url+'&info=1');
  const size=(info.bytes/1073741824).toLocaleString(locale(),{maximumFractionDigits:1})+' GB';
  if(info.bytes>=1073741824&&!window.confirm(LIB_T("Der Download ist {size} groß. Jetzt herunterladen?").replace('{size}',size)))return;
  const link=document.createElement('a');link.href=url;link.download=info.name;document.body.append(link);link.click();link.remove();
 };
 function node(tag,cls,content){
  const el=document.createElement(tag);if(cls)el.className=cls;
  if(content!==undefined)el.textContent=content;
  return el;
 }
 function libraryTarget(type,id='',path=''){
  return {provider:'local-library',type,id,path};
 }
 function Library(root,admin){
  this.root=root;this.admin=admin;this.stack=[];this.tab='categories';this.source='all';this.query='';this.sequence=0;this.homeCategories=[];this.homeLoaded=false;this.homeLoadedAt=0;this.catalogQuery='';this.catalogItems=[];this.catalogError='';this.catalogBusy=false;this.favoriteKeys=new Set();this.favoriteItems=[];
  this.host=node('div','mupi-library');root.replaceChildren(this.host);
  const titleBar=node('header','mupi-library-header');
  const headline=node('div','mupi-library-headline');
  headline.append(node('h2','',admin?LIB_T("Bibliothek"):LIB_T("Entdecken & Abspielen")),node('p','',admin?LIB_T("Medien der Box durchsuchen, öffnen und verwalten."):LIB_T("Deine Musik, Hörspiele und Geschichten – direkt auf der MuPiBox starten.")));
  this.search=node('input','mupi-library-search');
  this.search.type='search';this.search.placeholder=LIB_T("Musik, Hörspiele und Medien auf der Box suchen …");this.search.maxLength=120;
  this.search.setAttribute('aria-label',LIB_T("Alle eingerichteten Medien und NAS-Titel durchsuchen"));this.search.autocomplete='off';
  titleBar.append(headline,this.search);
  this.sources=node('nav','mupi-library-sources');this.sources.setAttribute('aria-label',LIB_T("Medienquelle filtern"));
  this.tabs=node('nav','mupi-library-tabs');this.tabs.setAttribute('aria-label',LIB_T("Bibliotheksbereiche"));
  this.crumbs=node('nav','mupi-library-breadcrumb');this.crumbs.setAttribute('aria-label',LIB_T("Bibliothekspfad"));
  this.status=node('p','mupi-library-status');this.status.setAttribute('role','status');this.status.setAttribute('aria-live','polite');
  this.results=node('div','mupi-library-results');
  this.host.append(titleBar,this.sources,this.tabs,this.crumbs,this.status,this.results);
  const choices=[
   ['categories',LIB_T("Kategorien")],['artists',LIB_T("Künstler")],['albums',LIB_T("Alben")],
   ['series',LIB_T("Hörspiele")],['folders',LIB_T("Ordner")],['favorites','♥ '+LIB_T("Favoriten")]
  ];
  for(const [tab,name] of choices){
   const b=node('button','',''+name);b.type='button';b.dataset.tab=tab;
   b.onclick=()=>{this.search.value='';this.query='';this.tab=tab;this.source=(tab==='categories'||tab==='favorites')?'all':'local-library';this.stack=[];this.drawSources();this.refresh()};
   this.tabs.append(b);
  }
  this.timer=null;
  this.search.addEventListener('input',()=>{
   clearTimeout(this.timer);this.query=this.search.value.trim();
   this.catalogQuery='';this.catalogItems=[];this.catalogError='';
   this.timer=setTimeout(()=>this.refresh(),this.query?350:0);
  });
  this.dialog=this.admin?this.createDeleteDialog():null;
  this.manager=this.admin?this.createManagerDialog():null;
  this.latestPublished={};
  this.refresh();
  this.fetchFavorites();
  this.fetchRecent();
  // No Spotify catalogue requests here: the server only reports its caches
  // and periodically refreshes configured RSS/ARD subscriptions.
  this.recentInterval=window.setInterval(()=>{if(!document.hidden)this.fetchRecent()},300000);
 }
 Library.prototype.createDeleteDialog=function(){
  const d=node('dialog','mupi-library-dialog');
  const heading=node('h3','', LIB_T("Lokale Medien löschen?"));
  const body=node('p');const path=node('small','mupi-library-delete-path');
  const actions=node('div','mupi-library-dialog-actions');
  const cancel=node('button','', LIB_T("Abbrechen"));cancel.type='button';cancel.onclick=()=>d.close('cancel');
  const remove=node('button','mupi-library-danger-button',LIB_T("Dauerhaft löschen"));remove.type='button';
  actions.append(cancel,remove);d.append(heading,body,path,actions);
  this.host.append(d);
  d.details={body,path,remove};
  return d;
 };
 Library.prototype.createManagerDialog=function(){
  const d=node('dialog','mupi-library-dialog mupi-library-manager-dialog');
  const heading=node('h3','',LIB_T("Lokale Medien verwalten"));
  const path=node('nav','mupi-library-manager-path');
  const note=node('p','mupi-library-manager-note');note.setAttribute('role','status');
  const list=node('div','mupi-library-manager-list');
  const actions=node('div','mupi-library-dialog-actions');
  const remove=node('button','mupi-library-danger-button',LIB_T("Ordner löschen"));remove.type='button';
  const done=node('button','',LIB_T("Fertig"));done.type='button';done.onclick=()=>d.close();
  actions.append(remove,done);
  const warning=node('p','mupi-library-manager-note',LIB_T("Löschen ist endgültig. Ordner werden samt Unterordnern und Dateien gelöscht. Es gibt keinen Papierkorb. Sichere wichtige Dateien zuerst."));
  d.append(heading,warning,path,note,list,actions);
  this.host.append(d);
  d.manager={path,note,list,remove,current:''};
  return d;
 };
 Library.prototype.managedItemPath=async function(item,target,play){
  if(item?.provider_type==='local-directory'){
   return String(target?.path??target?.id??item?.provider_uri??'');
  }
  if(item?.provider_uri && (item?.provider_type==='local-folder'||play?.type==='local-folder')){
   return String(item.provider_uri);
  }
  if(play?.provider==='local-library'&&play?.type==='local-folder'){
   const info=await api('/api/admin/library/delete-info?id='+encodeURIComponent(play.id));
   return String(info.relative||'');
  }
  throw new Error('Kein lokaler Medienordner zugeordnet.');
 };
 Library.prototype.openManagerFor=async function(item,target,play){
  try{
   const path=await this.managedItemPath(item,target,play);
   if(!this.manager)return;
   this.manager.showModal();
   await this.renderManagedPath(path);
  }catch(err){if(this.manager?.open)this.manager.close();this.error(err)}
 };
 Library.prototype.renderManagedPath=async function(path){
  const d=this.manager;
  if(!d)return;
  const view=d.manager;
  view.current=path;
  view.note.textContent=LIB_T("Verzeichnisinhalt wird geladen …");
  view.list.replaceChildren();
  view.path.replaceChildren();
  view.remove.hidden=!path;
  view.remove.disabled=true;
  try{
   const data=await api('/api/admin/library/local-files?path='+encodeURIComponent(path));
   if(view.current!==path)return;
   view.note.textContent='';
   const root=node('button','',LIB_T("Medien-Hauptordner"));root.type='button';root.onclick=()=>this.renderManagedPath('');
   view.path.append(root);
   let prefix='';
   for(const segment of String(data.path||'').split('/').filter(Boolean)){
    prefix=prefix?prefix+'/'+segment:segment;
    const next=prefix;
    view.path.append(node('span','mupi-library-chevron','›'));
    const crumb=node('button','',segment);crumb.type='button';
    crumb.onclick=()=>this.renderManagedPath(next);
    view.path.append(crumb);
   }
   const up=path.includes('/')?path.slice(0,path.lastIndexOf('/')):'';
   if(path){
    const back=node('button','mupi-library-manager-back','‹ '+LIB_T("Zurück"));back.type='button';
    back.onclick=()=>this.renderManagedPath(up);
    view.list.append(back);
   }
   if(!data.items?.length)view.list.append(node('p','mupi-library-empty',LIB_T("Keine lokalen Dateien oder Ordner gefunden.")));
   for(const entry of data.items||[]){
    const row=node('div','mupi-library-manager-row');
    const open=node(entry.kind==='folder'?'button':'div','mupi-library-manager-entry');
    if(entry.kind==='folder'){open.type='button';open.onclick=()=>this.renderManagedPath(entry.path)}
    open.append(node('span','mupi-library-manager-icon',entry.kind==='folder'?'▰':'▤'));
    const details=node('span','mupi-library-manager-meta');
    details.append(node('strong','',entry.name));
    const bits=[];
    if(entry.kind==='folder')bits.push(LIB_T("Ordner"));
    else bits.push((Number(entry.size||0)/1048576).toLocaleString(locale(),{maximumFractionDigits:1})+' MB');
    if(entry.protected)bits.push(LIB_T("Mit NAS synchronisiert"));
    else if(entry.copied_from_nas)bits.push(LIB_T("NAS-Kopie"));
    details.append(node('small','',bits.join(' · ')));
    open.append(details);row.append(open);
    const del=node('button','mupi-library-manager-delete',LIB_T(entry.kind==='folder'?"Ordner löschen":"Datei löschen"));
    del.type='button';del.disabled=!!entry.protected;
    del.title=entry.protection_reason||del.textContent;
    del.onclick=()=>this.confirmManagedDelete(entry);
    const get=node('button','mupi-library-manager-download',LIB_T("Herunterladen"));get.type='button';
    get.onclick=()=>download(entry.path).catch(err=>this.error(err));
    row.append(get,del);view.list.append(row);
   }
   if(path){
    // A parent can contain a protected NAS subtree. The server checks
    // recursively as well, including changes between listing and deletion.
    const current=await api('/api/admin/library/local-files?path='+encodeURIComponent(up));
    if(view.current!==path)return;
    const selected=(current.items||[]).find(entry=>entry.path===path);
    view.remove.hidden=false;
    view.remove.disabled=!selected||!!selected.protected;
    view.remove.title=selected?.protection_reason||'';
    view.remove.onclick=()=>this.confirmManagedDelete({name:path.split('/').pop(),path,kind:'folder'});
    if(selected?.protected)view.note.textContent=selected.protection_reason||LIB_T("Die NAS-Synchronisierung muss vor dem Löschen beendet werden.");
   }
  }catch(err){view.note.textContent=err.message||String(err)}
 };
 Library.prototype.confirmManagedDelete=function(entry){
  if(!this.dialog)return;
  const d=this.dialog;
  d.querySelector('h3').textContent=LIB_T("Datei oder Ordner dauerhaft löschen?");
  d.details.body.textContent='„'+entry.name+'“ – '+LIB_T("Löschen ist endgültig. Ordner werden samt Unterordnern und Dateien gelöscht. Es gibt keinen Papierkorb. Sichere wichtige Dateien zuerst.")+' '+LIB_T("Beim Löschen kann die Wiedergabe stoppen. RFID-Karten, Sammlungen und andere Verweise auf gelöschte Dateien können danach ins Leere zeigen. Lass Kopier- und Upload-Vorgänge vorher fertig werden.")+' '+LIB_T("NAS-Ziele sind geschützt. Wenn ein Löschvorgang unterbrochen wird, können bereits einzelne Dateien entfernt sein.");
  d.details.path.textContent=entry.path;
  d.details.remove.disabled=false;
  d.details.remove.onclick=async()=>{
   d.details.remove.disabled=true;
   try{
    const result=await api('/api/admin/library/local-files?path='+encodeURIComponent(entry.path),{
     method:'DELETE',headers:{'Content-Type':'application/json'},body:JSON.stringify({confirm:'DELETE'})
    });
    d.close('deleted');this.homeLoaded=false;
    const parent=entry.path.includes('/')?entry.path.slice(0,entry.path.lastIndexOf('/')):'';
    if(this.manager?.open)await this.renderManagedPath(parent);
    this.refresh();
    if(result.warning){if(this.manager?.open)this.manager.manager.note.textContent=result.warning;else this.error(result.warning)}
   }catch(err){d.close('error');if(this.manager?.open)this.manager.manager.note.textContent=err.message||String(err);else this.error(err)}
  };
  d.showModal();
 };
 Library.prototype.error=function(error){
  this.status.textContent=error?.message||String(error);
  this.status.classList.add('error');
 };
 Library.prototype.setStatus=function(value=''){
  this.status.textContent=value;this.status.classList.remove('error');
 };
 Library.prototype.providerOf=function(item){
  const provider=item.provider||item.browse_target?.provider||item.playback_target?.provider||
   (item.command?.folder_id?'local-library':'');
  // Legacy NAS rows may identify this same media source as "nas".
  return provider==='nas'?'nas-library':provider;
 };
 Library.prototype.drawSources=function(){
  this.sources.replaceChildren();
  const mediaProviders=new Set(['local-library','spotify','audible','radio','podcast','podcasts',
   'ard-sounds','ardsounds','music-assistant','jellyfin','collection','web-radio','webradio','nas-library','usb-library']);
  const sources=new Set(this.homeCategories.flatMap(cat=>cat.items.map(item=>this.providerOf(item)))
   .filter(source=>mediaProviders.has(source)));
  sources.add('local-library');sources.add('nas-library');
  const labels={'all':LIB_T("Alle Quellen"),'local-library':LIB_T("Lokal"),'spotify':'Spotify','audible':'Audible',
   'radio':'Radio','podcast':'Podcasts','ard-sounds':'ARD Sounds','music-assistant':'Music Assistant',
   'jellyfin':'Jellyfin','collection':LIB_T("Sammlungen"),'web-radio':'Webradio','nas-library':'NAS','usb-library':'USB'};
  const order=['all','spotify','audible','local-library','nas-library'];
  const available=['all',...Array.from(sources).sort((a,b)=>{
   const ai=order.indexOf(a),bi=order.indexOf(b);
   return (ai<0?100:ai)-(bi<0?100:bi)||a.localeCompare(b)
  })];
  this.sources.append(node('span','mupi-library-filter-label',LIB_T("Quellen")));
  for(const source of available){
   const button=node('button',source===this.source?'selected':'',labels[source]||source);
   button.type='button';button.dataset.source=source;button.setAttribute('aria-pressed',String(source===this.source));
   button.onclick=()=>{this.source=source;this.tab='categories';this.stack=[];this.refresh()};
   this.sources.append(button);
  }
 };
 Library.prototype.favoriteSnapshot=function(item,title){
  if(!item||item.resume_target)return null;
  let play=item.playback_target||(item.command?.folder_id?{
   provider:'local-library',type:'local-folder',id:item.command.folder_id,name:title,cover:item.cover||''
  }:null);
  let browse=item.browse_target||null;
  const name=title||item.display_name||item.title||item.name||'';
  let provider=this.providerOf(item);
  if(!play&&!browse&&item.provider_type&&item.provider_id){
   const kind=String(item.provider_type).replace(/^spotify-/,'');
   if(provider==='spotify'&&['artist','show','album','playlist','track','episode'].includes(kind)){
    const uri=item.provider_uri||'spotify:'+kind+':'+item.provider_id;
    if(kind==='artist'||kind==='show')browse={provider:'spotify',type:kind,id:item.provider_id,uri};
    else play={provider:'spotify',type:'spotify-'+kind,id:item.provider_id,uri};
   }
  }
  if(!play&&!browse||!name)return null;
  return {id:item.id||item.provider_id||'',kind:item.kind||item.type||item.provider_type||'',
    title:name,subtitle:item.subtitle||'',cover:item.artwork||item.cover||'',
    provider:provider||play?.provider||browse?.provider||'',playback_target:play,
    browse_target:browse,command:item.command||{}};
 };
 Library.prototype.favoriteKey=function(item){
  const snapshot=this.favoriteSnapshot(item);
  if(!snapshot)return '';
  const t=snapshot.playback_target||snapshot.browse_target;
  if(t&&t.provider&&t.type){
   const id=String(t.uri||t.id||t.path||'').trim();
   if(id)return t.provider+'|'+t.type+'|'+id+(t.type==='local-track'?'#'+(t.track_id||String(Number(t.item_index||0))):'');
  }
  return snapshot.command?.folder_id?'local-library|local-folder|'+snapshot.command.folder_id:'';
 };
 Library.prototype.fetchFavorites=async function(){
  try{
   const data=await api('/api/favorites');
   this.favoriteKeys=new Set(data.keys||[]);
   this.favoriteItems=data.items||[];
   this.root.querySelectorAll('.mupi-library-favorite').forEach(button=>{
    const saved=this.favoriteKeys.has(button.dataset.favoriteKey);
    button.textContent=saved?'♥':'♡';
    button.classList.toggle('is-favorite',saved);
    button.setAttribute('aria-pressed',String(saved));
    button.title=LIB_T(saved?'Aus Favoriten entfernen':'Zu Favoriten hinzufügen');
    button.setAttribute('aria-label',button.title);
   });
  }catch(_e){/* Existing playback/browsing works even without favorites. */}
 };
 Library.prototype.toggleFavorite=async function(item,title){
  const snapshot=this.favoriteSnapshot(item,title);
  if(!snapshot)return;
  try{
   await api('/api/favorites/toggle',{method:'POST',headers:{'Content-Type':'application/json'},
    body:JSON.stringify({item:snapshot})});
   this.homeLoaded=false;
   await this.fetchFavorites();
   if(this.tab==='favorites'&&!this.query)this.refresh();
  }catch(err){this.error(err)}
 };
 Library.prototype.refresh=async function(){
  const seq=++this.sequence;
  this.results.replaceChildren();this.setStatus(LIB_T("Lade Medien …"));
  this.tabs.hidden=!!this.query||(!['all','local-library'].includes(this.source)&&this.tab==='categories');
  for(const b of this.tabs.querySelectorAll('button'))b.classList.toggle('selected',b.dataset.tab===this.tab);
  this.drawBreadcrumb();
  try{
   if(!this.homeLoaded||Date.now()-this.homeLoadedAt>30000){
    const home=await api('/api/home');
    if(seq!==this.sequence)return;
    this.homeCategories=(home.categories||[]).map(cat=>({
     id:cat.id,name:label(cat.labels)||cat.id,rows:cat.rows||[],
     items:(cat.rows||[]).flatMap(row=>row.items||[])
    })).filter(cat=>cat.items.length);
    // Home styles without a USB row show a symbol instead; the page lists the sticks itself.
    if(!this.homeCategories.some(cat=>cat.items.some(item=>this.providerOf(item)==='usb-library'))){
     const usb=await api('/api/usb-media').catch(()=>({}));
     if(seq!==this.sequence)return;
     if(usb.items?.length)this.homeCategories.unshift({id:'__usb',name:'USB',rows:[{items:usb.items}],items:usb.items});
    }
    this.homeLoaded=true;this.homeLoadedAt=Date.now();
   }
   this.drawSources();
   if(this.query.length){
    if([...this.query].length<2){this.setStatus(LIB_T("Mindestens zwei Zeichen eingeben."));return}
    const params=new URLSearchParams({q:this.query,source:this.source});
    const data=await api('/api/library/search?'+params.toString());
    if(seq!==this.sequence)return;
    this.searchData=data;
    this.drawSearchResults(data);
    return;
   }
   const last=this.stack[this.stack.length-1];
   if(last?.category){
    this.drawItems(last.category.items,last.category.name);return;
   }
   if(last?.target){
    const p=new URLSearchParams(last.target);
    const data=await api('/api/content/browse?'+p.toString());
    if(seq!==this.sequence)return;
    if(last.target.type==='album-tracks'){this.drawAlbumTracks(data.items||[],data.title||last.title);return;}
    this.drawItems(data.items||[],data.title||last.title);this.fetchRecent();return;
   }
   if(this.tab==='favorites'){
    const favorites=await api('/api/favorites');
    if(seq!==this.sequence)return;
    this.favoriteKeys=new Set(favorites.keys||[]);
    this.favoriteItems=favorites.items||[];
    this.drawItems(this.favoriteItems,LIB_T("Favoriten"));
    if(!this.favoriteItems.length)this.setStatus(LIB_T("Noch keine Favoriten"));
    return;
   }
   if(this.tab==='categories'){
    const mediaProviders=new Set(['local-library','nas-library','usb-library','spotify','audible','radio','podcast','podcasts',
     'ard-sounds','ardsounds','music-assistant','jellyfin','collection','web-radio','webradio']);
    const categories=this.homeCategories.map(cat=>({
     ...cat,items:cat.items.filter(item=>mediaProviders.has(this.providerOf(item))&&(this.source==='all'||this.providerOf(item)===this.source)),
     rows:cat.rows.map(row=>({...row,items:(row.items||[]).filter(item=>mediaProviders.has(this.providerOf(item))&&(this.source==='all'||this.providerOf(item)===this.source))}))
       .filter(row=>row.items.length)
    })).filter(cat=>cat.items.length);
    if(this.source==='nas-library'&&!categories.length){
     const sources=await api('/api/library/nas/sources');
     if(seq!==this.sequence)return;
     this.drawItems(sources.items||[],'NAS-Bibliotheken');return;
    }
    this.drawCategories(categories);return;
   }
   const targets={
    artists:libraryTarget('metadata-artists','artists'),
    albums:libraryTarget('metadata-albums','albums'),
    series:libraryTarget('metadata-series','series'),
    folders:libraryTarget('folder')
   };
   const data=await api('/api/content/browse?'+new URLSearchParams(targets[this.tab]).toString());
   if(seq!==this.sequence)return;
   this.drawItems(data.items||[]);
  }catch(err){if(seq===this.sequence)this.error(err)}
 };
 Library.prototype.drawBreadcrumb=function(){
  this.crumbs.replaceChildren();
  if(this.query){this.crumbs.append(node('span','',LIB_T("Suche")));return}
  const first=node('button','',LIB_T("Bibliothek"));first.type='button';
  first.onclick=()=>{this.stack=[];this.refresh()};this.crumbs.append(first);
  this.stack.forEach((part,i)=>{
   this.crumbs.append(node('span','mupi-library-chevron','›'));
   const b=node('button','',part.title||part.category?.name||LIB_T("Medien"));b.type='button';
   b.onclick=()=>{this.stack=this.stack.slice(0,i+1);this.refresh()};
   this.crumbs.append(b);
  });
 };
 Library.prototype.drawSearchResults=function(data){
  this.results.replaceChildren();
  const items=data.items||[];
  const total=Number(data.total)||items.length;
  this.setStatus(total?total+LIB_T(" Treffer in deiner Bibliothek")+(data.limited?LIB_T(" · erste ")+items.length+LIB_T(" angezeigt"):''):LIB_T("Keine Treffer in deiner Bibliothek."));
  if((this.source==='all'||this.source==='spotify')&&[...this.query].length>=3){
   const extra=node('section','mupi-library-catalog');
   if(this.catalogQuery===this.query&&this.catalogItems.length){
    const heading=node('h3','mupi-library-search-heading',LIB_T("Weitere Treffer aus dem Spotify-Katalog"));
    const grid=node('div','mupi-library-grid');
    for(const item of this.catalogItems)grid.append(this.makeCard(item));
    extra.append(heading,grid);
   }else{
    const prompt=node('p','',LIB_T("Zusätzlich kannst du den Spotify-Katalog durchsuchen. Das startet nur auf Klick eine externe Anfrage."));
    const button=node('button','mupi-library-catalog-button',this.catalogBusy?LIB_T("Spotify wird durchsucht …"):LIB_T("Spotify-Katalog durchsuchen"));
    button.type='button';button.disabled=this.catalogBusy;
    button.onclick=()=>this.searchSpotifyCatalog();
    extra.append(prompt,button);
    if(this.catalogError)extra.append(node('p','mupi-library-catalog-error',this.catalogError));
    if(this.catalogQuery===this.query&&!this.catalogItems.length)extra.append(node('p','mupi-library-catalog-hint',LIB_T("Keine weiteren Spotify-Treffer.")));
   }
   this.results.append(extra);
  }
  if(!items.length){
   const empty=node('section','mupi-library-empty');
   empty.append(node('h3','', LIB_T("Keine passenden Medien gefunden")),
    node('p','', LIB_T("Gesucht werden eingerichtete Medien, lokale Dateien und indizierte NAS-Alben. Probiere einen kürzeren Begriff oder wähle „Alle Quellen“.")));
   this.results.append(empty);return;
  }
  const names={'local-library':LIB_T("Lokal"),'nas-library':'NAS','usb-library':'USB','spotify':'Spotify',
    'audible':'Audible','radio':'Radio','podcast':'Podcasts','ard-sounds':'ARD Sounds',
    'music-assistant':'Music Assistant','jellyfin':'Jellyfin','collection':LIB_T("Sammlungen")};
  const groups=new Map();
  for(const item of items){
   const provider=this.providerOf(item);
   if(!groups.has(provider))groups.set(provider,[]);
   groups.get(provider).push(item);
  }
  for(const [provider,group] of groups){
   const section=node('section','mupi-library-search-group');
   const header=node('div','mupi-library-shelf-heading');
   header.append(node('h3','mupi-library-search-heading',names[provider]||provider),
    node('span','mupi-library-count',group.length+(data.limited?'+':'')+' Treffer'));
   section.append(header);
   const grid=node('div','mupi-library-grid');
   for(const item of group)grid.append(this.makeCard(item));
   section.append(grid);this.results.append(section);
  }
 };
 Library.prototype.searchSpotifyCatalog=async function(){
  const query=this.query;
  if([...query].length<3||this.catalogBusy)return;
  this.catalogBusy=true;this.catalogError='';
  if(this.searchData)this.drawSearchResults(this.searchData);
  try{
   const data=await api('/api/library/spotify/search?q='+encodeURIComponent(query));
   if(this.query!==query)return;
   this.catalogItems=(data.items||[]).map(item=>{
    const type=item.provider_type;
    const base={provider:'spotify',display_name:item.provider_name,subtitle:item.subtitle,
      artwork:item.cover,id:item.provider_id,type:'spotify-'+type};
    if(type==='artist'||type==='show')base.browse_target={provider:'spotify',type,id:item.provider_id,uri:item.provider_uri};
    else base.playback_target={provider:'spotify',type:'spotify-'+type,id:item.provider_id,
      uri:item.provider_uri,name:item.provider_name,cover:item.cover};
    return base;
   });
   this.catalogQuery=query;
  }catch(err){if(this.query===query)this.catalogError=err.message==='catalog:not_approved'?LIB_T("Spotify-Katalog ist für dieses Profil nicht freigegeben."):(err.message||LIB_T("Spotify-Katalog nicht erreichbar."))}
  finally{
   this.catalogBusy=false;
   if(this.query===query&&this.searchData)this.drawSearchResults(this.searchData);
  }
 };
 Library.prototype.drawCategories=function(categories){
  this.results.replaceChildren();
  this.setStatus(categories.length?categories.length+LIB_T(" Kategorien"):this.source==='nas-library'?LIB_T("NAS-Alben kannst du oben über die Suche finden."):LIB_T("Keine Kategorien für diese Quelle eingerichtet."));
  for(const cat of categories){
   const section=node('section','mupi-library-shelf');
   const heading=node('div','mupi-library-shelf-heading');
   const category=node('button','mupi-library-shelf-title',cat.name);
   category.type='button';
   category.onclick=()=>{this.stack.push({title:cat.name,category:cat});this.refresh()};
   heading.append(category,node('span','mupi-library-count',cat.items.length+LIB_T(" Inhalte")));
   section.append(heading);
   // Some configurations use a dedicated row for every single podcast or
   // audiobook. Rendering each as its own horizontal shelf leaves one lonely
   // cover per line. Merge consecutive singleton rows visually, without
   // changing the category structure or the playback/browse targets.
   const singleRows=[];
   const flushSingles=()=>{
    if(!singleRows.length)return;
    if(singleRows.length===1){
     const row=singleRows[0];
     if(cat.rows.length>1){
      const rowTitle=label(row.labels);
      if(rowTitle)section.append(node('h4','mupi-library-row-title',rowTitle));
     }
     const strip=node('div','mupi-library-cover-row');
     strip.setAttribute('aria-label',cat.name);
     strip.append(this.makeCard(row.items[0]));
     section.append(strip);
    }else{
     const grid=node('div','mupi-library-condensed-rows');
     grid.setAttribute('aria-label',cat.name+LIB_T(" – Medien"));
     for(const row of singleRows){
      const card=this.makeCard(row.items[0]);
      // An explicit row name that differs from its only media title still
      // provides useful context (notably when the page language changes).
      const rowTitle=label(row.labels);
      const itemTitle=row.items[0].display_name||row.items[0].title||row.items[0].name||'';
      if(rowTitle&&rowTitle.toLocaleLowerCase()!==itemTitle.toLocaleLowerCase()){
       card.querySelector('.mupi-library-card-text')?.append(node('span','mupi-library-row-context',rowTitle));
      }
      grid.append(card);
     }
     section.append(grid);
    }
    singleRows.length=0;
   };
   for(const row of cat.rows){
    if(row.items.length===1){singleRows.push(row);continue}
    flushSingles();
    if(cat.rows.length>1){
     const rowTitle=label(row.labels);
     if(rowTitle)section.append(node('h4','mupi-library-row-title',rowTitle));
    }
    const strip=node('div','mupi-library-cover-row');
    strip.setAttribute('aria-label',cat.name);
    for(const item of row.items)strip.append(this.makeCard(item));
    section.append(strip);
   }
   flushSingles();
   this.results.append(section);
  }
 };
 // A date alone never proves something is unheard; NEW means published
 // within the last ten days, not merely newly added to the library.
 Library.prototype.isRecentDate=function(value){
  if(typeof value!=='string'||!/^\d{4}-\d{2}-\d{2}(?:T|$)/.test(value))return false;
  const date=Date.parse(value);
  const age=Date.now()-date;
  return Number.isFinite(date)&&age>=-36*3600000&&age<=10*86400000;
 };
 Library.prototype.updateNewBadge=function(card){
  const own=card.dataset.releaseDate||'';
  const latest=this.latestPublished[card.dataset.releaseKey]||'';
  const show=this.isRecentDate(own)||this.isRecentDate(latest);
  const cover=card.querySelector('.mupi-library-cover');
  if(!cover)return;
  let badge=cover.querySelector('.mupi-library-new-badge');
  if(show&&!badge){
   badge=node('span','mupi-library-new-badge','NEW');
   badge.setAttribute('aria-label',LIB_T("Neu veröffentlicht"));
   cover.append(badge);
  }else if(!show&&badge){badge.remove()}
  const button=card.querySelector('.mupi-library-open');
  if(show)button?.setAttribute('title',LIB_T("Neu veröffentlicht"));
  else button?.removeAttribute('title');
 };
 Library.prototype.refreshNewBadges=function(){
  this.root.querySelectorAll('.mupi-library-card').forEach(card=>this.updateNewBadge(card));
 };
 Library.prototype.fetchRecent=async function(){
  if(this.recentBusy)return;
  this.recentBusy=true;
  try{
   const data=await api('/api/library/recent');
   this.latestPublished=data.latest||{};
   this.refreshNewBadges();
   if(data.checking){
    clearTimeout(this.recentRetry);
    this.recentRetry=setTimeout(()=>this.fetchRecent(),15000);
   }
  }catch(_err){/* The library remains usable when remote metadata is offline. */}
  finally{this.recentBusy=false}
 };
 Library.prototype.makeCard=function(item){
  const target=item.browse_target,play=item.playback_target||
    (item.command?.folder_id?{provider:'local-library',type:'local-folder',id:item.command.folder_id,
     name:item.title||item.name||'',cover:item.cover||''}:null);
  const title=item.display_name||item.title||item.name||'Ohne Titel';
  const card=node('article','mupi-library-card');
  card.dataset.releaseDate=item.release_date||item.published_at||'';
  if(target?.provider&&target?.type&&target?.id){
   card.dataset.releaseKey=target.provider+':'+target.type+':'+target.id;
  }
  const open=node('button','mupi-library-open');open.type='button';
  const cover=node('span','mupi-library-cover');
  const url=item.artwork||item.cover||'';
  if(typeof url==='string'&&(/^\//.test(url)&&!url.startsWith('//')||/^https?:\/\//i.test(url))){
   const img=document.createElement('img');img.src=url;img.alt='';img.loading='lazy';
   img.onerror=()=>{img.remove();cover.prepend(document.createTextNode('♫'))};cover.append(img);
  }else cover.textContent=target?'▤':'♫';
  const action=node('span','mupi-library-action',target?'›':play?'▶':'');
  if(target||play)cover.append(action);
  const text=node('span','mupi-library-card-text');
  text.append(node('strong','',title));
  text.append(node('small','',item.subtitle||((target?'Öffnen':play?'Auf der Box abspielen':''))));
  const provider=this.providerOf(item);
  const providerNames={'local-library':LIB_T("Lokal"),'nas-library':'NAS','usb-library':'USB','ard-sounds':'ARD Sounds','music-assistant':'Music Assistant'};
  if(provider)text.append(node('span','mupi-library-provider',providerNames[provider]||provider));
  open.append(cover,text);
  open.disabled=!(target||play);
  open.onclick=()=>{
   if(target){this.stack.push({title,target});this.refresh()}
   else if(play)this.play(play,title);
  };
  card.append(open);
  const snapshot=this.favoriteSnapshot(item,title);
  const key=snapshot?this.favoriteKey(snapshot):'';
  if(key){
   const heart=node('button','mupi-library-favorite',this.favoriteKeys.has(key)?'♥':'♡');
   heart.type='button';heart.dataset.favoriteKey=key;
   const saved=this.favoriteKeys.has(key);
   heart.classList.toggle('is-favorite',saved);
   heart.setAttribute('aria-pressed',String(saved));
   heart.title=LIB_T(saved?'Aus Favoriten entfernen':'Zu Favoriten hinzufügen');
   heart.setAttribute('aria-label',heart.title);
   heart.onclick=()=>this.toggleFavorite(item,title);
   card.append(heart);
  }
  this.updateNewBadge(card);
  // Management is available only in Admin and only for physical local
  // directories or resolvable local albums. The public player stays read-only.
  if(this.admin&&provider==='local-library'&&
     (target?.type==='folder'||play?.type==='local-folder')){
   const menu=node('details','mupi-library-more');
   const toggle=node('summary','', '⋯');toggle.title=LIB_T("Verwalten");
   toggle.setAttribute('aria-label',title+' – '+LIB_T("Verwalten"));
   const choices=node('div','mupi-library-more-options');
   const manage=node('button','',LIB_T("Verwalten"));manage.type='button';
   manage.onclick=()=>{menu.open=false;this.openManagerFor(item,target,play)};
   const remove=node('button','mupi-library-more-danger',LIB_T("Ordner löschen"));remove.type='button';
   remove.onclick=async()=>{
    menu.open=false;
    try{
     const path=await this.managedItemPath(item,target,play);
     if(!path){this.error(new Error('Der Medien-Hauptordner kann nicht gelöscht werden.'));return}
     const parent=path.includes('/')?path.slice(0,path.lastIndexOf('/')):'';
     const info=await api('/api/admin/library/local-files?path='+encodeURIComponent(parent));
     const selected=(info.items||[]).find(entry=>entry.path===path);
     if(selected?.protected){this.error(new Error(selected.protection_reason||LIB_T("Die NAS-Synchronisierung muss vor dem Löschen beendet werden.")));return}
     this.confirmManagedDelete({path,name:title,kind:'folder'});
    }catch(err){this.error(err)}
   };
   const get=node('button','',LIB_T("Herunterladen"));get.type='button';
   get.onclick=async()=>{
    menu.open=false;
    try{await download(await this.managedItemPath(item,target,play))}catch(err){this.error(err)}
   };
   choices.append(manage,get,remove);menu.append(toggle,choices);card.append(menu);
  }
  return card;
 };
 Library.prototype.drawAlbumTracks=function(items,title=''){
  this.results.replaceChildren();
  if(title)this.results.append(node('h3','mupi-library-subtitle',title));
  this.setStatus(items.length?items.length+' Einträge':'Keine Medien gefunden.');
  const list=node('div','mupi-library-album-tracks');
  let resume=null;
  for(const item of items){
   const b=node('button','mupi-library-album-track');
   b.type='button';
   b.textContent=(item.resume_here?'▶  ':'')+(item.subtitle?item.subtitle+' · ':'')+(item.display_name||item.name||'');
   b.onclick=()=>this.play(item.playback_target,item.display_name||item.name||'');
   if(item.resume_here){b.classList.add('resume-here');resume=b;}
   list.append(b);
  }
  this.results.append(list);
  if(resume)requestAnimationFrame(()=>{if(resume.isConnected)resume.scrollIntoView({block:'center',behavior:'instant'});});
 };
 Library.prototype.drawItems=function(items,title=''){
  this.results.replaceChildren();
  if(title)this.results.append(node('h3','mupi-library-subtitle',title));
  this.setStatus(items.length?items.length+' Einträge':'Keine Medien gefunden.');
  const grid=node('div','mupi-library-grid');
  for(const item of items)grid.append(this.makeCard(item));
  this.results.append(grid);
 };
 Library.prototype.play=async function(target,title){
  this.setStatus('Starte „'+title+'“ auf der MuPiBox …');
  try{
   await api('/api/content/play',{method:'POST',headers:{'Content-Type':'application/json'},
      body:JSON.stringify(target)});
   this.setStatus('„'+title+'“ wird auf der MuPiBox abgespielt.');
   document.dispatchEvent(new Event('mupibox:playback-changed'));
  }catch(err){this.error(err)}
 };
 Library.prototype.prepareDelete=async function(id){
  this.setStatus('Prüfe, ob der Ordner sicher gelöscht werden kann …');
  let info;
  try{
   info=await api('/api/admin/library/delete-info?id='+encodeURIComponent(id));
  }catch(err){this.error(err);return}
  if(!this.dialog)return;
  const d=this.dialog;
  d.details.body.textContent='„'+info.name+'“ mit '+info.tracks+' Titeln wird unwiderruflich von der MuPiBox gelöscht. Auch bestehende RFID-Zuordnungen zu diesem Medium können anschließend nicht mehr abgespielt werden.';
  d.details.path.textContent='Lokaler Ordner: '+info.relative;
  d.details.remove.disabled=false;
  d.details.remove.onclick=async()=>{
   d.details.remove.disabled=true;
   try{
    const result=await api('/api/admin/library/folders/'+encodeURIComponent(id),{method:'DELETE',
     headers:{'Content-Type':'application/json'},body:JSON.stringify({confirm:'DELETE'})});
    d.close('deleted');this.homeLoaded=false;this.setStatus('„'+info.name+'“ wurde gelöscht.');
    this.refresh();
    if(result.warning)this.error(result.warning);
   }catch(err){d.close('error');this.error(err)}
  };
  d.showModal();
  this.setStatus('');
 };
 window.MuPiLibrary={
  mount(root,{admin=false}={}){if(!root)return;
   if(!mounted.has(root))mounted.set(root,new Library(root,admin));
   else mounted.get(root).refresh();
  }
 };
 document.addEventListener('DOMContentLoaded',()=>{
  const publicRoot=document.getElementById('public-library-browser');
  if(publicRoot)window.MuPiLibrary.mount(publicRoot,{admin:false});
 });
})();