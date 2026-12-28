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

test('a card that starts another album replaces the list',()=>{
  const root=box('album','nine');
  follow(root,playing('spotify:album:nine'),playing('spotify:album:one'));
  assert.equal(root.spotifyActiveContentId,'one');
  assert.deepEqual(root.loaded,['album:one']);
});

test('an unchanged, late report cannot undo a fresh tap',()=>{
  const root=box('album','new');
  follow(root,playing('spotify:album:old'),playing('spotify:album:old'));
  assert.equal(root.spotifyActiveContentId,'new');
  assert.deepEqual(root.loaded,[]);
});

test('no context keeps the list, another kind of context clears it',()=>{
  const root=box('album','one');
  follow(root,playing('spotify:album:one'),playing(''));
  assert.equal(root.spotifyActiveContentId,'one');
  follow(root,playing('spotify:album:one'),playing('spotify:artist:x'));
  assert.equal(root.spotifyActiveContentType,'');
});
