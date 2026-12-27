// "Meine Abos": one card per Smart Sync source. Every change names one
// subscription; the server leaves all others alone.
function spotifySubsButton(label,onclick){
 const b=document.createElement('button');b.type='button';b.textContent=label;
 b.onclick=async()=>{
  b.disabled=true;
  try{await onclick()}catch(e){$('spotify-sync-status').textContent=e.message}finally{b.disabled=false}
 };
 return b
}
async function changeSpotifySubscription(body){
 const data=await request('/api/admin/spotify/smart-sync/subscriptions',{method:'POST',body:JSON.stringify(body)});
 // The expert fields show the same settings, so they are read again.
 if(body.action==='add'||body.action==='remove')await loadSpotifySmartSync();
 else showSpotifySubscriptions(data.cards||[],data.enabled)
}
async function loadSpotifySubscriptions(){
 const data=await request('/api/admin/spotify/smart-sync/subscriptions');
 showSpotifySubscriptions(data.cards||[],data.enabled)
}
function spotifySubsName(card){
 if(card.kind==='prefix')return t('spotify_subs_prefix','Playlists, deren Name mit „{name}“ beginnt').replace('{name}',card.name);
 return card.name||card.id
}
function showSpotifySubscriptions(cards,enabled){
 const root=$('spotify-subs-cards'),open=new Set([...root.querySelectorAll('details[open]')].map(d=>d.dataset.id));
 root.replaceChildren();
 if(enabled===false){
  const off=document.createElement('p');off.className='warning-inline';
  off.textContent=t('spotify_subs_disabled','Der automatische Abgleich ist ausgeschaltet. Oben einschalten und speichern, damit die Abos geladen werden.');
  root.append(off)
 }
 for(const card of cards){
  const box=document.createElement('div'),head=document.createElement('div'),text=document.createElement('div'),controls=document.createElement('div');
  box.dataset.id=card.id;head.className='spotify-item-row';controls.className='toolbar';
  if(card.cover)head.append(createAdminArtworkImage(card.cover,'spotify-sub:'+card.id,'spotify'));
  const name=document.createElement('strong'),meta=document.createElement('small');
  const fresh=card.entries.filter(e=>e.new).length;
  name.textContent=spotifySubsName(card);
  meta.textContent=[card.paused?t('spotify_subs_paused','Pausiert'):'',
   card.updated?t('spotify_subs_updated','Zuletzt aktualisiert: {date}').replace('{date}',new Date(card.updated).toLocaleString()):t('spotify_subs_never','Noch nicht abgeglichen'),
   fresh?t('spotify_subs_new_count','{count} neu').replace('{count}',fresh):''].filter(Boolean).join(' · ');
  text.append(name,document.createElement('br'),meta);head.append(text);
  const target=document.createElement('label'),caption=document.createElement('span'),select=$('spotify-sync-row').cloneNode(true),common=document.createElement('option');
  caption.textContent=t('spotify_subs_target','Ziel');common.value='';common.textContent=t('spotify_subs_default_target','Wie oben eingestellt');
  select.removeAttribute('id');select.prepend(common);select.value=card.row_id||'';
  select.onchange=()=>changeSpotifySubscription({id:card.id,action:'update',row_id:select.value}).catch(e=>{$('spotify-sync-status').textContent=e.message});
  target.append(caption,select);
  controls.append(spotifySubsButton(card.paused?t('spotify_subs_resume','Fortsetzen'):t('spotify_subs_pause','Pausieren'),()=>changeSpotifySubscription({id:card.id,action:'update',paused:!card.paused})));
  if(fresh)controls.append(spotifySubsButton(t('spotify_subs_seen','Als gesehen markieren'),()=>changeSpotifySubscription({id:card.id,action:'seen'})));
  if(card.kind!=='prefix')controls.append(spotifySubsButton(t('spotify_subs_remove','Abo beenden'),async()=>{
   if(window.confirm(t('spotify_subs_remove_confirm','Abo „{name}“ beenden? Importierte Einträge bleiben, bis du beim nächsten Abgleich entscheidest.').replace('{name}',spotifySubsName(card))))await changeSpotifySubscription({id:card.id,action:'remove'})
  }));
  box.append(head,target,controls);
  if(card.entries.length){
   const details=document.createElement('details'),summary=document.createElement('summary');
   details.dataset.id=card.id;details.open=open.has(card.id);
   summary.textContent=t('spotify_subs_entries','{count} Einträge').replace('{count}',card.entries.length);details.append(summary);
   for(const entry of card.entries){
    const line=document.createElement('div'),label=document.createElement('span');line.className='toolbar';
    label.textContent=(entry.title||entry.id)+(entry.new?' · '+t('spotify_subs_new','Neu'):'');
    line.append(label,spotifySubsButton(entry.hidden?t('spotify_subs_show','Wieder einblenden'):t('spotify_subs_hide','Ausblenden'),()=>changeSpotifySubscription({id:card.id,action:entry.hidden?'show':'hide',item:entry.id})));
    details.append(line)
   }
   box.append(details)
  }
  root.append(box)
 }
}
function showSpotifySubsResults(items){
 const root=$('spotify-subs-results');
 root.replaceChildren();
 const offered=items.filter(i=>['artist','album','playlist'].includes(i.provider_type));
 if(!offered.length){root.textContent=t('spotify_search_empty','Keine passenden Spotify-Inhalte gefunden.');return}
 for(const item of offered){
  const line=document.createElement('div'),text=document.createElement('div'),name=document.createElement('strong'),meta=document.createElement('small');
  line.className='spotify-item-row';
  if(item.cover)line.append(createAdminArtworkImage(item.cover,'spotify-subs-search:'+item.provider_id,'spotify'));
  name.textContent=item.provider_name||item.provider_id;meta.textContent=item.subtitle||t(typeKeys[item.provider_type]||'',item.provider_type);
  text.append(name,document.createElement('br'),meta);
  line.append(text,spotifySubsButton(t('spotify_add','Hinzufügen'),async()=>{
   await changeSpotifySubscription({id:item.provider_type+':'+item.provider_id,action:'add',name:item.provider_name,cover:item.cover||'',row_id:$('spotify-sync-row').value});
   line.remove()
  }));
  root.append(line)
 }
}
$('spotify-subs-find').onclick=async()=>{
 const query=$('spotify-subs-query').value.trim();
 if(query.length<3)return;
 try{
  const data=await request('/api/admin/spotify/search?q='+encodeURIComponent(query));
  // Playlists are offered from the account only, see the other button.
  showSpotifySubsResults((data.items||[]).filter(i=>i.provider_type!=='playlist'))
 }catch(e){$('spotify-subs-results').textContent=e.message}
};
$('spotify-subs-query').onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();$('spotify-subs-find').click()}};
$('spotify-subs-mine').onclick=async()=>{
 try{showSpotifySubsResults((await request('/api/admin/spotify/smart-sync/playlists')).items||[])}
 catch(e){$('spotify-subs-results').textContent=e.message}
};
function showSpotifyOrphans(orphans,disabled){
 const root=$('spotify-sync-orphans');
 root.replaceChildren();
 if(!orphans.length)return;
 const title=document.createElement('h4'),hint=document.createElement('p');
 title.textContent=t('spotify_sync_orphans_title','Nicht mehr in deinen Abos');
 hint.className='hint';hint.textContent=t('spotify_sync_orphans_hint','Diese Einträge liefert kein Abo mehr. Nichts wird ohne deine Entscheidung gelöscht.');
 root.append(title,hint);
 for(const orphan of orphans){
  const line=document.createElement('div'),label=document.createElement('span');line.className='toolbar';label.textContent=orphan.title||orphan.id;
  line.append(label);
  for(const action of ['keep','remove']){
   const b=spotifySubsButton(action==='keep'?t('spotify_sync_keep','Behalten'):t('spotify_sync_remove','Entfernen'),async()=>{
    await request('/api/admin/spotify/smart-sync/conflicts',{method:'POST',body:JSON.stringify({id:orphan.id,action})});
    await loadSpotifySmartSync(false)
   });
   b.disabled=disabled;line.append(b)
  }
  root.append(line)
 }
}
