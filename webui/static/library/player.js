'use strict';
// A remote control for the actual MuPiBox, not a browser audio player.
// Uses the provider-neutral playback API; never copies or streams audio.
(function(){
 const LIB_T=window.MupiLibraryI18n?.t||((value)=>value);
 const root=document.getElementById('mupi-web-player');
 if(!root)return;
 const $=name=>document.getElementById('mupi-player-'+name);
 const title=$('title'),meta=$('meta'),source=$('source');
 const stateLabel=$('state-label'),cover=$('cover-image'),coverFallback=$('cover-fallback');
 const previous=$('prev'),toggle=$('toggle'),next=$('next'),shape=$('toggle-shape');
 const progress=$('progress'),position=$('position'),duration=$('duration');
 const volume=$('volume'),volumeValue=$('volume-value'),mute=$('mute'),muteShape=$('mute-shape'),error=$('error');
 const trackList=$('tracklist'),trackListCount=$('tracklist-count'),trackListItems=$('tracklist-items');
 const PLAY='M8 5v14l11-7z',PAUSE='M6 5h4v14H6zm8 0h4v14h-4z';
 const state={now:{source:'',state:'stopped'},receivedAt:0,volume:0,maxVolume:100,priorVolume:40,
  online:false,volumeDragging:false,progressDragging:false,pending:false,volumePending:false,seekPending:false,polling:false,pollTimer:null,
  queueSession:0,queueFolder:'',queueIndex:-1,queueSize:0,trackListKey:'',trackListPending:false,trackListRetryAt:0,trackListButtons:[]};
 const sources={'spotify':'Spotify','audible':'Audible','radio':'Webradio','podcast':'Podcast','ard-sounds':'ARD Sounds',
   'nas-library':'NAS','local-library':LIB_T("Lokal"),'music-assistant':'Music Assistant','jellyfin':'Jellyfin'};
 const clamp=(n,min,max)=>Math.min(max,Math.max(min,n));
 const time=ms=>{
  const seconds=Math.max(0,Math.floor((Number(ms)||0)/1000));
  const h=Math.floor(seconds/3600),m=Math.floor(seconds%3600/60),s=String(seconds%60).padStart(2,'0');
  return h?h+':'+String(m).padStart(2,'0')+':'+s:m+':'+s;
 };
 const request=async(url,options)=>{
  const response=await fetch(url,{cache:'no-store',credentials:'same-origin',...options});
  const data=await response.json().catch(()=>({}));
  if(!response.ok)throw Error(data.error||'HTTP '+response.status);
  return data;
 };
 const post=(path,data)=>request(path,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)});
 function message(text=''){
  error.hidden=!text;
  error.textContent=text;
 }
 function currentPosition(){
  const now=state.now;
  const length=Number(now.duration_ms)||0;
  const elapsed=now.state==='playing'?Math.max(0,Date.now()-state.receivedAt):0;
  return clamp((Number(now.position_ms)||0)+elapsed,0,length||Infinity);
 }
 function tick(){
  const now=state.now;
  if(!state.progressDragging){
   const pos=currentPosition();
   progress.value=now.duration_ms>0?String(clamp(Math.round(pos/now.duration_ms*1000),0,1000)):'0';
   position.textContent=time(pos);
  }
 }
 // A separate, infrequently fetched list avoids sending large queues on
 // every lightweight status poll. Only the active index is updated on polls.
 function renderTrackList(){
  const available=state.online&&state.now.source==='local'&&
   (state.now.state==='playing'||state.now.state==='paused')&&state.queueSize>1;
  if(!available){trackList.hidden=true;return}
  const key=String(state.queueSession)+':'+state.queueFolder;
  if(state.trackListKey!==key){
   trackList.hidden=true;
   if(!state.trackListPending&&Date.now()>=state.trackListRetryAt)void loadTrackList(key);
   return;
  }
  trackList.hidden=false;
  state.trackListButtons.forEach((button,index)=>{
   const active=index===state.queueIndex;
   button.dataset.active=String(active);
   button.setAttribute('aria-current',active?'true':'false');
   button.disabled=state.pending;
  });
 }
 async function loadTrackList(expectedKey){
  state.trackListPending=true;
  try{
   const data=await request('/api/library/player-tracks');
   if(!data.available||!Array.isArray(data.tracks)||String(data.session)+':'+data.folder_id!==expectedKey||
    state.now.source!=='local'||String(state.queueSession)+':'+state.queueFolder!==expectedKey)return;
   const fragment=document.createDocumentFragment();
   const buttons=[];
   const folder=data.folder_id;
   for(const track of data.tracks){
    const index=Number(track.index),li=document.createElement('li'),button=document.createElement('button');
    button.type='button';button.className='mupi-player-track-choice';
    const number=document.createElement('span'),name=document.createElement('span');
    number.className='mupi-player-track-number';number.textContent=String(index+1).padStart(2,'0');
    name.textContent=track.title||LIB_T('Unbekannter Titel');
    button.append(number,name);
    button.addEventListener('click',()=>{void selectTrack(index,folder,data.session)});
    li.append(button);fragment.append(li);buttons.push(button);
   }
   trackListItems.replaceChildren(fragment);
   state.trackListButtons=buttons;
   state.trackListKey=expectedKey;
   state.trackListRetryAt=0;
   trackListCount.textContent=LIB_T('Titelliste')+' · '+buttons.length+LIB_T(' Titel');
  }catch(err){state.trackListRetryAt=Date.now()+15000;message('Titelliste: '+err.message)}
  finally{
   state.trackListPending=false;
   renderTrackList();
  }
 }
 async function selectTrack(index,folder,session){
  if(state.pending||state.trackListKey!==String(session)+':'+folder||state.queueSession!==Number(session)||state.queueFolder!==folder)return;
  state.pending=true;render();
  try{
   const result=await post('/api/library/player-track',{index,folder_id:folder,session});
   state.queueIndex=Number(result.index);
   message();
   await poll();
  }catch(err){message(LIB_T('Titelsprung')+': '+err.message)}
  finally{state.pending=false;render()}
 }
 function render(){
  const now=state.now,loaded=!!now.source&&(now.state==='playing'||now.state==='paused');
  const playing=loaded&&now.state==='playing';
  const available=state.online;
  root.dataset.state=playing?'playing':loaded?'paused':'stopped';
  title.textContent=loaded?(now.title||LIB_T("Unbekannter Titel")):(available?LIB_T("Noch nichts ausgewählt"):LIB_T("Verbindung zur MuPiBox unterbrochen"));
  meta.textContent=loaded?([now.artist,now.album].filter(Boolean).join(' · ')||LIB_T("Wiedergabe auf der MuPiBox")):LIB_T("Starte Musik oder ein Hörspiel aus der Bibliothek.");
  source.textContent=loaded?(sources[now.provider]||sources[now.source]||'MuPiBox NG'):'MuPiBox NG';
  stateLabel.textContent=!available?'Offline':playing?LIB_T("Wird abgespielt"):loaded?LIB_T("Pausiert"):LIB_T("Bereit");
  stateLabel.dataset.active=playing?'true':'false';
  if(loaded&&typeof now.cover==='string'&&now.cover.startsWith('/')&&!now.cover.startsWith('//')){
   if(cover.getAttribute('src')!==now.cover)cover.src=now.cover;
   cover.hidden=false;coverFallback.hidden=true;
  }else{
   cover.hidden=true;cover.removeAttribute('src');coverFallback.hidden=false;
  }
  for(const b of [previous,toggle,next])b.disabled=!loaded||state.pending;
  // Radio has no track to skip. It can still be paused.
  if(now.live){previous.disabled=true;next.disabled=true}
  const action=playing?'Pausieren':LIB_T("Wiedergabe fortsetzen");
  toggle.setAttribute('aria-label',action);toggle.title=action;
  shape.setAttribute('d',playing?PAUSE:PLAY);
  // A live stream cannot be scrubbed; don't show a frozen 0:00 timeline.
  const seekable=loaded&&!now.live&&Number(now.duration_ms)>0;
  progress.parentElement.hidden=!seekable;
  duration.textContent=time(now.duration_ms);
  progress.disabled=!loaded||!!now.live||now.source==='music-assistant'||!Number(now.duration_ms)||state.pending||state.seekPending;
  if(!state.volumeDragging){
   const percent=Math.round(clamp(state.volume/Math.max(1,state.maxVolume)*100,0,100));
   volume.value=String(percent);volumeValue.textContent=state.online?percent+' %':'—';
  }
  volume.max='100';
  volume.disabled=!available||state.volumePending;
  mute.disabled=!available||state.volumePending;
  muteShape.setAttribute('d',state.volume>0?'M11 5 6 9H3v6h3l5 4z M15 9a4 4 0 0 1 0 6 M18 6a8 8 0 0 1 0 12':'M11 5 6 9H3v6h3l5 4z M16 9l5 6 M21 9l-5 6');
  mute.setAttribute('aria-label',state.volume>0?LIB_T("Stummschalten"):LIB_T("Ton einschalten"));
  mute.title=mute.getAttribute('aria-label');
  tick();
  renderTrackList();
 }
 async function poll(){
  if(state.polling||document.hidden)return;
  state.polling=true;
  try{
   const data=await request('/api/library/player-state');
   state.now=data.playback||{source:'',state:'stopped'};
   state.receivedAt=Date.now();
   state.online=true;
   state.queueSession=Number(data.queue_session)||0;
   state.queueFolder=String(data.queue_folder_id||'');
   state.queueIndex=Number.isInteger(data.queue_index)?data.queue_index:-1;
   state.queueSize=Number(data.queue_size)||0;
   if(!state.volumePending){
    state.maxVolume=Math.max(1,Number(data.max_volume)||100);
    state.volume=clamp(Number(data.volume)||0,0,state.maxVolume);
    if(state.volume>0)state.priorVolume=state.volume;
   }
   message();
   render();
  }catch(err){
   state.online=false;
   state.queueSize=0;
   state.now={source:'',state:'stopped'};
   state.receivedAt=Date.now();
   message('Player nicht erreichbar: '+err.message);
   render();
  }finally{state.polling=false}
 }
 async function transport(action){
  if(state.pending||!state.now.source)return;
  state.pending=true;render();
  try{
   await post('/api/transport',{action});
   message();
   await poll();
  }catch(err){message(err.message)}
  finally{state.pending=false;render()}
 }
 async function setVolume(percent){
  if(!state.online||state.volumePending)return;
  const max=state.maxVolume;
  const target=Math.round(clamp(percent,0,100)*max/100);
  if(target===state.volume){render();return}
  const previousVolume=state.volume;
  state.volumePending=true;
  state.volume=target;
  if(target>0)state.priorVolume=target;
  render();
  try{
   const data=await post('/api/command',{action:'volume',value:target});
   state.maxVolume=Math.max(1,Number(data.max_volume)||max);
   state.volume=clamp(Number(data.volume??target),0,state.maxVolume);
   message();
  }catch(err){
   state.volume=previousVolume;
   message('Lautstärke: '+err.message);
  }finally{
   state.volumePending=false;
   render();
  }
 }
 async function seek(){
  if(progress.disabled||state.seekPending||!state.now.duration_ms)return;
  const at=Math.round(Number(progress.value)/1000*state.now.duration_ms);
  state.seekPending=true;render();
  try{
   await post('/api/library/player-seek',{position_ms:at});
   state.now.position_ms=at;
   state.receivedAt=Date.now();
   message();
   await poll();
  }catch(err){message('Spulen: '+err.message)}
  finally{state.seekPending=false;state.progressDragging=false;render()}
 }
 previous.addEventListener('click',()=>transport('previous'));
 next.addEventListener('click',()=>transport('next'));
 toggle.addEventListener('click',()=>transport('play_pause'));
 progress.addEventListener('input',()=>{
  if(progress.disabled)return;
  state.progressDragging=true;
  position.textContent=time(Number(progress.value)/1000*state.now.duration_ms);
 });
 progress.addEventListener('change',()=>{void seek()});
 volume.addEventListener('input',()=>{
  state.volumeDragging=true;
  volumeValue.textContent=volume.value+' %';
 });
 volume.addEventListener('change',()=>{
  const percent=Number(volume.value);
  state.volumeDragging=false;
  void setVolume(percent);
 });
 mute.addEventListener('click',()=>{
  if(!state.online||state.volumePending)return;
  const target=state.volume===0?Math.round(state.priorVolume/Math.max(1,state.maxVolume)*100):0;
  void setVolume(target);
 });
 cover.addEventListener('error',()=>{cover.hidden=true;coverFallback.hidden=false});
 document.addEventListener('mupibox:playback-changed',()=>{void poll()});
 document.addEventListener('visibilitychange',()=>{if(!document.hidden)void poll()});
 // Track progress locally between server updates; network calls only every 3s.
 window.setInterval(tick,500);
 window.setInterval(()=>{void poll()},3000);
 render();void poll();
})();