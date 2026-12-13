'use strict';
// Remote starts open dedicated Player, but never interrupt games or browsing
// on normal progress, pause/resume, or queue chapter transitions.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const qml=fs.readFileSync(path.join(__dirname,'../App.qml'),'utf8');
const begin=qml.indexOf('    function localPlaybackStarted(');
const end=qml.indexOf('    function refreshStatus() {',begin);
assert(begin>=0&&end>begin,'remote playback navigation helpers are present');
let pushes=0;
const root={
 startupAutostartChecked:true,startupAutostartLoading:false,
 playerBootLocalReady:true,playerBootSpotifyReady:true,playerBootInfoReady:true,
 playerMode:'dedicated',playerView:false,playerQueueViewOpen:true,activeSource:'local',
 gamesView:false,coloringBookView:false,galleryView:false,pianoView:false,tonstudioView:false,
 navPush(){pushes++}
};
const helpers=new Function('root',qml.slice(begin,end)+
 '\nreturn {localPlaybackStarted,spotifyPlaybackStarted,presentExternallyStartedPlayback};')(root);
const {localPlaybackStarted,spotifyPlaybackStarted,presentExternallyStartedPlayback}=helpers;
const playing=(session,id='album-1',index=0)=>({
 state:'playing',folder_id:id,index,playback_session:session,
 queue:[{id:'track-1',provider:'local-library'}]
});
assert.equal(localPlaybackStarted(playing(4),playing(5)),true,'new selection of same album is recognized');
assert.equal(localPlaybackStarted(playing(5, 'album-1',0),playing(5,'album-1',1)),false,'automatic next chapter does not reopen');
assert.equal(localPlaybackStarted(playing(5),{...playing(5),position:145}),false,'seek does not reopen');
assert.equal(localPlaybackStarted({...playing(5),state:'paused'},playing(5)),false,'resume does not reopen');
assert.equal(localPlaybackStarted({state:'stopped',queue:[]},playing(1)),true,'first remote start opens');
assert.equal(localPlaybackStarted(playing(4),playing(4,'album-2')),false,'same session does not steal focus');
assert.equal(localPlaybackStarted({state:'playing',folder_id:'old',queue:[{id:'a'}]},{
 state:'playing',folder_id:'new',queue:[{id:'b'}]}),true,'legacy status fallback');
assert.equal(spotifyPlaybackStarted({playing:false,paused:false},{playing:true}),true);
root.activeSource='spotify';
assert.equal(spotifyPlaybackStarted({playing:true,paused:false},{playing:true}),false,'Spotify track change');
assert.equal(spotifyPlaybackStarted({playing:false,paused:true},{playing:true}),false,'Spotify resume');
assert.equal(spotifyPlaybackStarted({playing:true,externally_originated:true,known_content_uri:'spotify:album:a'},{playing:true,externally_originated:true,known_content_uri:'spotify:album:b'}),true,'external context change');
assert.equal(spotifyPlaybackStarted({playing:true,externally_originated:true,known_content_uri:'spotify:album:a'},{playing:true,externally_originated:true,known_content_uri:'spotify:album:a'}),false,'next track in same external album');
root.activeSource='local';
assert.equal(spotifyPlaybackStarted({playing:false,paused:true},{playing:true}),true,'Spotify Connect takeover');
presentExternallyStartedPlayback();
assert.equal(root.playerView,true,'dedicated mode opens the player');
assert.equal(root.playerQueueViewOpen,false,'new session opens the cover, not old queue');
assert.equal(pushes,1);
root.playerView=false;root.playerMode='persistent';presentExternallyStartedPlayback();
assert.equal(pushes,1,'persistent mode stays in browsing with mini-player');
presentExternallyStartedPlayback(true);
assert.equal(pushes,2,'external Spotify opens Fullplayer even in persistent mode');
root.playerView=false;
root.playerMode='dedicated';
for(const flag of ['gamesView','coloringBookView','galleryView','pianoView','tonstudioView']){
 root[flag]=true;presentExternallyStartedPlayback();
 assert.equal(pushes,2,flag+' must not be interrupted');root[flag]=false;
}
root.playerBootInfoReady=false;presentExternallyStartedPlayback();
assert.equal(pushes,2,'boot does not navigate until mode is known');
assert.match(qml,/root\.localPlaybackObserved && root\.localPlaybackStarted\(root\.playerState, data\)/);
assert.match(qml,/root\.spotifyPlaybackObserved && root\.spotifyPlaybackStarted\(root\.spotifyState, data\)/);
console.log('Remote playback display navigation: OK');
