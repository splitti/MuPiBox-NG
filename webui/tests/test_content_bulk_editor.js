'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const script=fs.readFileSync(path.join(root,'content-bulk-editor.js'),'utf8');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const css=fs.readFileSync(path.join(root,'content-bulk-editor.css'),'utf8');
const sw=fs.readFileSync(path.join(root,'sw.js'),'utf8');
const hooks={};
const context={
 window:{},
 document:{readyState:'loading',addEventListener(name,cb){hooks[name]=cb}},
 console,
 locale:'de',
 t:(_key,fallback)=>fallback
};
vm.createContext(context);
vm.runInContext(script,context);
const editor=context.window.MupiContentEditor;
const native=x=>JSON.parse(JSON.stringify(x));
const documentFixture={categories:[
 {id:'stories',labels:{de:'Hörspiele',en:'Stories',fr:'Histoires'},
  sort_mode:'manual',rows:[
   {id:'podcasts',labels:{de:'Podcasts',en:'Podcasts'},provider:'podcast',source_type:'feed',
    source_ref:'https://example.org/feed?a=1;b=2',offline_cache_mode:'3',
    child_offline_downloads:true,sort_mode:'date_desc',display_mode:'coverflow',collection:true},
   {id:'local',labels:{de:'Kinder; "Musik"',en:'Children music'},provider:'local-library',source_type:'path',source_ref:'Meine Musik',collection:false}
  ]},
 {id:'radio',labels:{de:'Radio'},rows:[
  {id:'stream',labels:{de:'Sender'},provider:'stream',source_type:'url',source_ref:'https://radio.example.org/a?x=2&y=3'}
 ]}
]};
const records=editor.asRecords(documentFixture);
assert.equal(records.length,5);
assert.deepEqual(native(editor.fromRecords(records)),native(editor.validateDocument(documentFixture)));
assert.equal(editor.fromRecords(records).categories[0].labels.fr,'Histoires','Other language labels survive table edits');
assert.equal(editor.fromRecords(records).categories[0].rows[0].offline_cache_mode,'3','Offline cache setting preserved');
assert.equal(editor.fromRecords(records).categories[0].rows[0].child_offline_downloads,true,'Download setting preserved');
const catSort=editor.sortOptions({kind:'category'});
const mediaSort=editor.sortOptions({kind:'media',provider:'spotify'});
const localSort=editor.sortOptions({kind:'media',provider:'local-library'});
assert.deepEqual(native(catSort.map(x=>x.value)),['manual','alpha_asc','alpha_desc'],'Categories have supported options only');
assert.ok(mediaSort.some(x=>x.value==='natural_asc'),'Alphanumeric natural sorting is a dropdown option');
assert.ok(mediaSort.some(x=>x.value==='numeric_desc'),'Episode number descending is a dropdown option');
assert.match(mediaSort.find(x=>x.value==='date_asc').label,/Erscheinungsdatum/,'Spotify album date is release date');
assert.match(localSort.find(x=>x.value==='date_asc').label,/Hinzugefügt/,'Local date does not claim release metadata');
const sortedRecords=records.map(x=>({...x}));
sortedRecords[2].sort_mode='natural_asc';
assert.equal(editor.fromRecords(sortedRecords).categories[0].rows[1].sort_mode,'natural_asc','New sort mode roundtrips');
assert.throws(()=>editor.fromRecords(records.map((x,i)=>i===2?{...x,sort_mode:'garbage'}:x)),/sort_mode/);
assert.match(script,/key==='sort_mode'.*?document.createElement\('select'\)/s,'Sort column renders a select instead of a free text input');
const csv=editor.toCSV(records);
assert.match(csv,/"Kinder; ""Musik"""/,'CSV quotes German semicolon and embedded quotes');
assert.match(csv,/kind;category_id;id;/,'Excel CSV uses semicolon delimiters');
const imported=editor.parseCSV(csv);
assert.equal(imported.length,records.length);
assert.deepEqual(native(imported.map(x=>x.id)),native(records.map(x=>x.id)));
assert.equal(imported[2].label_de,'Kinder; "Musik"');
assert.throws(()=>editor.fromRecords([...records,records[1]]),/ID/,'Duplicate IDs are rejected');
const missing=records.map(x=>({...x}));
missing[1].category_id='nonexistent';
assert.throws(()=>editor.fromRecords(missing),/Kategorie|category/i,'Media cannot silently be orphaned');
const edited=records.map(x=>({...x}));
edited[2].label_de='Neue Musik';
const draft=editor.fromRecords(edited);
assert.equal(draft.categories[0].rows[1].labels.de,'Neue Musik');
assert.equal(draft.categories[0].rows[0].source_ref,'https://example.org/feed?a=1;b=2');
// Provider-specific field options must follow the actual navigation model.
const podcastRecord=records.find(item=>item.id==='podcasts');
assert.deepEqual(native(editor.selectOptions(podcastRecord,'offline_cache_mode').map(x=>x.value)),
 ['off','1','3','5','10','all']);
assert.deepEqual(native(editor.selectOptions(podcastRecord,'source_type').map(x=>x.value)),['feed']);
assert.deepEqual(native(editor.selectOptions(records.find(x=>x.id==='local'),'source_type').map(x=>x.value)),['library','path']);
assert(editor.selectOptions(records.find(x=>x.id==='local'),'provider').some(x=>x.value==='spotify'));
assert.deepEqual(native(editor.selectOptions(podcastRecord,'category_id',records).map(x=>x.value)),['stories','radio']);
assert.deepEqual(native(editor.selectOptions(records[0],'sort_mode').map(x=>x.value)),['manual','alpha_asc','alpha_desc']);
assert.equal(editor.isApplicable(records.find(x=>x.id==='stream'),'offline_cache_mode'),false);
assert.equal(editor.isApplicable({...podcastRecord,provider:'spotify'},'source_type'),false);
assert.equal(editor.isApplicable(podcastRecord,'child_offline_downloads'),true);

context.localDirectories=[{path:'Hörbücher'},{path:'Podcasts'}];
assert.deepEqual(native(editor.selectOptions(records.find(x=>x.id==='local'),'source_ref').map(x=>x.value)),['Hörbücher','Podcasts']);
context.nasSources=[{ref:'nas-test:/Musik',label:'NAS Musik'}];
assert.deepEqual(native(editor.selectOptions({...podcastRecord,provider:'nas-library'},'source_ref').map(x=>x.value)),['nas-test:/Musik']);

assert.deepEqual(native(editor.selectOptions({...podcastRecord,provider:'audible'},'source_type').map(x=>x.value)),['book','collection']);

// Moving rows must preserve source references and IDs, update manual order,
// and never silently orphan members of a mixed collection.
const ordered=editor.asRecords(documentFixture);
assert.equal(editor.moveRecord(ordered,'local',-1),true);
let out=editor.fromRecords(ordered);
assert.deepEqual(native(out.categories[0].rows.map(x=>x.id)),['local','podcasts']);
assert.equal(out.categories[0].sort_mode,'manual');
assert.equal(editor.moveRecord(ordered,'local',-1),false);
const relocated=editor.asRecords(documentFixture);
assert.equal(editor.moveToCategory(relocated,'local','radio'),true);
out=editor.fromRecords(relocated);
assert.deepEqual(native(out.categories[0].rows.map(x=>x.id)),['podcasts']);
assert.deepEqual(native(out.categories[1].rows.map(x=>x.id)),['stream','local']);
assert.equal(out.categories[1].sort_mode,'manual');
assert.equal(out.categories[1].rows[1].source_ref,'Meine Musik');
assert.equal(editor.placeMedia(relocated,'local','stream',false),true);
out=editor.fromRecords(relocated);
assert.deepEqual(native(out.categories[1].rows.map(x=>x.id)),['local','stream']);
assert.equal(editor.moveCategory(relocated,'radio',-1),true);
assert.deepEqual(native(editor.fromRecords(relocated).categories.map(x=>x.id)),['radio','stories']);
const linked=editor.asRecords(documentFixture);
linked.push({kind:'media',id:'mix',category_id:'stories',provider:'mixed-collection',
 source_type:'rows',source_ref:'["podcasts"]',collection:true,label_de:'Mix',label_en:'',source:{}});
assert.throws(()=>editor.moveToCategory(linked,'podcasts','radio'),/Sammlung|collection/);
assert.throws(()=>editor.moveToCategory(linked,'mix','radio'),/Sammlung|collection/);
assert.equal(editor.fromRecords(linked).categories[0].rows.length,3);
context.window.confirm=()=>true;
const changed={...podcastRecord,source:{provider:'podcast'}};
assert.equal(editor.assignField(changed,'provider','local-library'),true);
assert.equal(changed.source_type,'library');
assert.equal(changed.offline_cache_mode,'off');
assert.equal(changed.child_offline_downloads,false);
assert.equal(changed.source_ref,'');
assert.match(script,/\.ondragstart=/,'Drag handle must support desktop dragging');
assert.match(script,/\.ondrop=/,'Rows must be droppable');
assert.match(html,/id="content-bulk-open"/);
assert.match(html,/id="bulk-edit-preview"/);
assert.match(html,/id="bulk-edit-apply"/);
assert.match(css,/html:not\(\[data-admin-expert="1"\]\) #content-bulk-panel/);
assert.match(sw,/\/admin\/content-bulk-editor.js/);
console.log('Content bulk editor: CSV roundtrip, preservation, ID rules, validation and expert-only UI OK');
