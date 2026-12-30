'use strict';
// Issue 157: the title list must follow the album the box itself started.
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const app=fs.readFileSync(path.join(__dirname,'../App.qml'),'utf8');

const start=app.indexOf('    function followSpotifyContext(previous, current) {');
assert.ok(start!==-1,'missing followSpotifyContext');
const text=app.slice(start,app.indexOf('\n    function refreshSpotify(',start));
const follow=new Function('root','previous','current',text.slice(text.indexOf('{')+1,text.lastIndexOf('}')));

function box(type,id){
  const root={spotifyActiveContentType:type,spotifyActiveContentId:id,playerQueueViewOpen:true,loaded:[],
    parseSpotifyContainerURI(uri){const m=/^spotify:(album|playlist|show):([^:]+)$/.exec(uri||'');return m?{type:m[1],id:m[2]}:null},
    clearSpotifyActiveContent(){root.spotifyActiveContentType='';root.spotifyActiveContentId=''},
    ensureSpotifyQueueItems(t,i){root.loaded.push(t+':'+i)}};
  return root;
}
const playing=uri=>({playing:true,context_uri:uri});

// Feeds the reports one after another, as the poll does.
function reports(root,...uris){
  let last=null;
  for(const uri of uris){const now=playing(uri);follow(root,last,now);last=now}
}

test('a card that starts another album replaces the list',()=>{
  const root=box('album','nine');
  reports(root,'spotify:album:nine','spotify:album:one','spotify:album:one','spotify:album:one');
  assert.equal(root.spotifyActiveContentId,'one');
  assert.deepEqual(root.loaded,['album:one']);
});

test('a card that starts an album replaces a playlist',()=>{
  const root=box('playlist','mix');
  reports(root,'spotify:playlist:mix','spotify:album:one','spotify:album:one');
  assert.equal(root.spotifyActiveContentType+':'+root.spotifyActiveContentId,'album:one');
});

test('one late report cannot undo a fresh tap',()=>{
  const root=box('album','new');
  reports(root,'spotify:album:new','spotify:album:old','spotify:album:new','spotify:album:new');
  assert.equal(root.spotifyActiveContentId,'new');
  assert.deepEqual(root.loaded,[]);
});

test('a list that was wrong from the start is corrected',()=>{
  const root=box('album','six');
  reports(root,'spotify:album:eleven','spotify:album:eleven');
  assert.equal(root.spotifyActiveContentId,'eleven');
  assert.deepEqual(root.loaded,['album:eleven']);
});

test('no context keeps the list, a bare title or an artist clears it',()=>{
  const root=box('album','one');
  reports(root,'','','');
  assert.equal(root.spotifyActiveContentId,'one');
  reports(root,'spotify:track:x','spotify:track:x');
  assert.equal(root.spotifyActiveContentType,'');
  const other=box('album','one');
  reports(other,'spotify:artist:x','spotify:artist:x');
  assert.equal(other.spotifyActiveContentType,'');
});

test('a phone session is left to its own rule',()=>{
  const root=box('album','one');
  const now={playing:true,externally_originated:true,context_uri:'spotify:album:two'};
  follow(root,now,now);
  assert.equal(root.spotifyActiveContentId,'one');
});
