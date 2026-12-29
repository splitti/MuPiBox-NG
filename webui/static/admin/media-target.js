'use strict';
// Choose the medium that a button or a card starts: a tile of "Media &
// categories", or another source by its ID. Writes into target_type/target.
(()=>{
 const TYPES=[['navigation-row','media_target_tile','Kachel aus „Medien & Kategorien“'],['local-folder','rfid_target_local_folder','Lokaler Ordner'],['spotify-album','','Spotify Album'],['spotify-playlist','','Spotify Playlist'],['radio-station','rfid_target_radio_station','Radiosender'],['ard-sounds-episode','rfid_target_ard_episode','ARD-Sounds-Folge'],['audible-book','rfid_target_audible_book','Audible-Hörbuch'],['audiobookshelf-book','rfid_target_abs_book','Audiobookshelf-Hörbuch']];
 const label=labels=>labels?.[document.documentElement.lang]||labels?.de||labels?.en||Object.values(labels||{})[0]||'';
 const tiles=navigation=>(navigation?.categories||[]).flatMap(c=>(c.rows||[]).map(r=>({id:r.id,name:label(c.labels)+' › '+(label(r.labels)||r.id)})));
 function option(value,text){const o=document.createElement('option');o.value=value;o.textContent=text;return o}
 function field(text,control){const l=document.createElement('label'),s=document.createElement('span');s.textContent=text;l.append(s,control);return l}
 // known is the name the box gave the saved medium, if any.
 function mediaTarget(action,navigation,known,changed){
  const box=document.createElement('div');box.className='profile-grid';
  const type=document.createElement('select');
  for(const [id,key,fallback] of TYPES)type.append(option(id,key?t(key,fallback):fallback));
  if(!action.target_type)action.target_type='navigation-row';
  if(!TYPES.some(x=>x[0]===action.target_type))type.append(option(action.target_type,action.target_type));
  type.value=action.target_type;
  let value;
  const draw=()=>{
   let control;
   if(action.target_type==='navigation-row'){
    control=document.createElement('select');control.append(option('',t('media_target_choose','Bitte wählen …')));
    const list=tiles(navigation);
    for(const tile of list)control.append(option(tile.id,tile.name));
    if(action.target&&!list.some(x=>x.id===action.target))control.append(option(action.target,known||action.target));
   }else{control=document.createElement('input');control.type='text';control.maxLength=512}
   control.value=action.target||'';
   control.onchange=control.oninput=()=>{action.target=control.value;changed()};
   const next=field(action.target_type==='navigation-row'?t('media_target_medium','Medium'):t('rfid_target_id','Ziel-ID'),control);
   if(known&&control.tagName==='INPUT'&&action.target){const small=document.createElement('small');small.className='hint';small.textContent=known;next.append(small)}
   if(value)value.replaceWith(next);else box.append(next);
   value=next;
  };
  type.onchange=()=>{action.target_type=type.value;action.target='';known='';draw();changed()};
  box.append(field(t('rfid_target_type','Medienquelle'),type));draw();
  return box;
 }
 globalThis.mupiboxMediaTarget=mediaTarget;
})();
