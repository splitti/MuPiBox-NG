'use strict';
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
function element(tag){return{tag,children:[],className:'',textContent:'',checked:false,append(...n){this.children.push(...n)},replaceChildren(...n){this.children=n}}}
global.document={createElement:element};
const dir=path.join(__dirname,'../static/admin/');
const {maLibraryChoices,maLibraryPicker}=require(dir+'ma-library.js');
const t=(key,fallback)=>fallback;
(async()=>{
 // The server accepts exactly these addresses.
 assert.deepEqual(maLibraryChoices(false,null,t).map(c=>c.picked.provider_id),['albums:all','artists:all','playlists:all','audiobooks:all']);
 assert.deepEqual(maLibraryChoices(true,{'albums:all':9,'albums:favorites':2,'artists:favorites':0},t).map(c=>[c.picked.provider_id,c.meta,c.picked.name]),[['albums:favorites','2 Einträge','Lieblingsalben']]);
 let answer,changes=0;
 const line=(name,meta,picked)=>({name,meta,picked});
 const picker=maLibraryPicker({t,request:url=>{assert.equal(url,'/api/admin/external/music-assistant/library');return new Promise(done=>{answer=done})},line,changed:()=>changes++});
 const [, ,label,list]=picker.block.children;
 assert.equal(list.children.length,4,'usable before the counts arrive');
 answer({counts:{'albums:all':312,'albums:favorites':0}});await picker.loaded;
 assert.deepEqual(list.children.map(c=>c.name+'/'+c.meta),['Alle Alben/312 Einträge']);
 label.children[0].checked=true;label.children[0].onchange();
 assert.equal(list.children.length,1);assert.match(list.children[0].textContent,/noch nichts/);assert.equal(changes,3);
 const offline=maLibraryPicker({t,request:()=>Promise.reject(new Error('offline')),line});await offline.loaded;
 assert.equal(offline.block.children[3].children.length,4,'offered without counts');
 const admin=fs.readFileSync(dir+'admin.js','utf8');
 assert(admin.includes("if(item.media_type==='library')line.append(text,del)"),'a library cannot be reassigned to a title');
 for(const file of ['index.html','sw.js'])assert(fs.readFileSync(dir+file,'utf8').includes('/admin/ma-library.js'));
 for(const lang of ['de','en','es','fr','it','nl','sv']){
  const words=JSON.parse(fs.readFileSync(dir+'locales/'+lang+'.json','utf8'));
  assert.equal(Object.keys(words).filter(k=>k.startsWith('ma_library_')).length,13,lang);assert(words.ma_library_count.includes('{count}'),lang)
 }
 console.log('ma library: OK');
})().catch(error=>{console.error(error);process.exit(1)});
