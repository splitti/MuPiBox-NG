'use strict';
// "Whole library" of Music Assistant: one tile for all albums, artists,
// playlists or audiobooks. Used by the media wizard and by the media row.
const MA_LIBRARY_KINDS=[
 {kind:'albums',all:['ma_library_albums','Alle Alben'],favorites:['ma_library_albums_fav','Lieblingsalben']},
 {kind:'artists',all:['ma_library_artists','Alle Künstler'],favorites:['ma_library_artists_fav','Lieblingskünstler']},
 {kind:'playlists',all:['ma_library_playlists','Alle Playlists'],favorites:['ma_library_playlists_fav','Lieblings-Playlists']},
 {kind:'audiobooks',all:['ma_library_audiobooks','Alle Hörbücher'],favorites:['ma_library_audiobooks_fav','Lieblingshörbücher']}
];
function maLibraryChoices(favorites,counts,t){
 const scope=favorites?'favorites':'all';
 return MA_LIBRARY_KINDS.map(entry=>{
  const id=entry.kind+':'+scope,name=t(...entry[scope]),count=counts?.[id];
  return {count,meta:count===undefined?'':t('ma_library_count','{count} Einträge').replace('{count}',count),
   picked:{media_type:'library',provider_id:id,provider_uri:'library://'+entry.kind+'/'+scope,source:'library',name,subtitle:'',cover:''}}
 // Without counts (server not reachable) all are offered. With counts a part
 // the server does not know, or that is empty, only confuses.
 }).filter(choice=>!counts||choice.count>0)
}
// line(name,meta,picked) builds one entry; changed() runs when the choice is rebuilt.
function maLibraryPicker({t,request,line,changed}){
 const block=document.createElement('div');block.className='ma-library-picker';
 const title=document.createElement('strong');title.textContent=t('ma_library_title','Ganze Bibliothek');
 const hint=document.createElement('p');hint.className='hint';hint.textContent=t('ma_library_hint','Zeigt alles aus deiner Music-Assistant-Bibliothek in einer Kachel. Neue Inhalte kommen von selbst dazu. Bei mehr als 200 Einträgen ordnet die Box sie nach Anfangsbuchstaben.');
 const label=document.createElement('label');label.className='toggle';
 const only=document.createElement('input');only.type='checkbox';
 const text=document.createElement('span');text.textContent=t('ma_library_only_fav','Nur Favoriten aus Music Assistant');label.append(only,text);
 const list=document.createElement('div');list.className='media-wizard-results';
 let counts=null;
 const show=()=>{
  if(changed)changed();
  const choices=maLibraryChoices(only.checked,counts,t);
  list.replaceChildren(...choices.map(choice=>line(choice.picked.name,choice.meta,choice.picked)));
  if(!choices.length){const empty=document.createElement('p');empty.className='hint';empty.textContent=t('ma_library_empty','Hier ist in Music Assistant noch nichts vorhanden.');list.append(empty)}
 };
 only.onchange=show;block.append(title,hint,label,list);show();
 const loaded=request('/api/admin/external/music-assistant/library').then(data=>{counts=data.counts||null;show()}).catch(()=>{});
 return {block,loaded}
}
if(typeof module!=='undefined')module.exports={maLibraryChoices,maLibraryPicker};
