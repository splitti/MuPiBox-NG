'use strict';
const fs=require('node:fs');
const assert=require('node:assert/strict');
const qml=fs.readFileSync(__dirname+'/../App.qml','utf8');
const ken=fs.readFileSync(__dirname+'/../KenBurnsPhoto.qml','utf8');
function extract(name){
 const start=qml.indexOf('function '+name+'(');
 assert(start>=0,'missing '+name);
 const brace=qml.indexOf('{',start);
 let level=0;
 for(let i=brace;i<qml.length;i++){
  if(qml[i]==='{')level++;
  if(qml[i]==='}' && --level===0)return qml.slice(start,i+1);
 }
 throw Error('unbalanced '+name);
}
const order=Function('return ('+extract('galleryShuffleIndices')+')')();
for(let n of [0,1,2,120,300]){
 const result=order(0,n);
 assert.equal(result.length,n);
 assert.deepEqual(result.slice().sort((a,b)=>a-b),Array.from({length:n},(_,i)=>i));
}
const root={
 galleryShuffle:'album',galleryPhotoIndex:0,galleryPlayOrder:[],galleryPlayStep:0,
 gallerySlideshowRunning:true,galleryPhotoHasMore:false,galleryPhotoLoading:false,
 galleryPhotoPage:1,galleryAlbumIndex:0,galleryAlbums:[{name:'Test'}],
 galleryPhotos:()=>Array.from({length:21},(_,i)=>({url:'p'+i})),
 galleryShuffleIndices:order,
 galleryResetPlayOrder(){this.galleryPlayOrder=order(0,21);this.galleryPlayStep=0;this.galleryPhotoIndex=this.galleryPlayOrder[0]},
 galleryLoadPage(){throw Error('Unexpected paging')},galleryOpenAlbum(){throw Error('Unexpected album switch')}
};
const image={restartMotion(){}};
const advance=new Function('root','galleryImage','return ('+extract('gallerySlideshowNext')+')')(root,image);
root.galleryResetPlayOrder();
const visited=[root.galleryPhotoIndex];
for(let i=0;i<20;i++){advance();visited.push(root.galleryPhotoIndex)}
assert.equal(new Set(visited).size,21,'all 21 pictures must be shown once per randomized cycle');
advance();
assert.equal(root.galleryPlayStep,0);
assert.match(qml,/fadeDurationMs:\s*root\.gallerySlideshowFadeTenths \* 100/g);
assert.match(ken,/duration:\s*buffer\.fadeDurationMs/g);
assert.match(qml,/root\.gallerySlideshowRunning\)/,'status bar must hide while slideshow runs');
assert.match(qml, /objectName: "gallery-slideshow-toggle"\s+anchors\.horizontalCenter: parent\.horizontalCenter\s+anchors\.bottom: galleryPhotoCaption\.top\s+anchors\.bottomMargin: 12/,
 'slideshow toggle must be anchored above the bottom caption, away from the global status icons');
assert.match(qml, /id: galleryPhotoCaption\s+anchors\.horizontalCenter: parent\.horizontalCenter\s+anchors\.bottom: parent\.bottom/);
console.log('Gallery shuffle, transition controls and slideshow fullscreen: OK');
