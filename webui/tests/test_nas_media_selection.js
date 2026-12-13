'use strict';
// The "whole share" toggle is gone: media sources are the ticked folders.
// A legacy whole-share config ("" media path) is shown as inherited ticks.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const dir=path.join(__dirname,'../static/admin/');
const js=fs.readFileSync(dir+'admin.js','utf8');
const html=fs.readFileSync(dir+'index.html','utf8');

assert(!html.includes('nas-select-current'),'whole-share toggle must not return');
assert(html.includes('id="nas-root-legacy"')&&html.includes('id="nas-root-legacy-convert"'));
for(const lang of ['de','en','es','fr','it','nl','sv']){
 const locale=JSON.parse(fs.readFileSync(dir+'locales/'+lang+'.json','utf8'));
 for(const key of ['nas_root_legacy','nas_root_legacy_convert','nas_root_legacy_confirm','nas_root_legacy_inherited','nas_selected_whole','nas_filtered_parent_label','media_wizard_nas_filtered_parent','media_wizard_nas_stream_hint','nas_partially_selected'])
  assert(locale[key],lang+' misses '+key);
 assert(!('nas_select_root' in locale),lang+' still has the removed toggle text');
}

function element(tag){
 const el={tagName:tag,children:[],dataset:{},attributes:{},style:{setProperty(){}},
  classList:{add(){}},append(...nodes){this.children.push(...nodes)},replaceChildren(...nodes){this.children=nodes},
  setAttribute(k,v){this.attributes[k]=v}};
 return el;
}
const ctx={document:{createElement:element},t:(key,fallback)=>fallback,request:async()=>({}),message(){},
 nasLocalCopyStateLabel:()=>'',setNASLocalCopy(){},setNASMediaPath(){},nasMountByID:()=>null};
vm.createContext(ctx);
const a=js.indexOf('function nasCopyModeSelect'),b=js.indexOf('async function openNASBrowser');
assert(a>=0&&b>a,'tree source missing');
vm.runInContext(js.slice(a,b),ctx);
const labelStart=js.indexOf('function nasSourceDisplayLabel'),labelEnd=js.indexOf('function nasMountByID');
assert(labelStart>=0&&labelEnd>labelStart,'filtered source label helper missing');
vm.runInContext(js.slice(labelStart,labelEnd),ctx);
assert.equal(vm.runInContext('nasSourceDisplayLabel({label:"Synology · Audio Books",filtered_parent:true})',ctx),
 'Synology · Audio Books · Only checked subfolders');
assert.equal(vm.runInContext('nasSourceDisplayLabel({label:"Synology · Audio Books/Ember Books",filtered_parent:false})',ctx),
 'Synology · Audio Books/Ember Books');
assert(js.includes('media_wizard_nas_filtered_parent'),'NAS parent streaming explanation missing');
const checkbox=node=>node.children[0].children[1];

let row=vm.runInContext('nasTreeRow("nas1",{path:"Hörbücher",name:"Hörbücher"},["Musik"],0)',ctx);
assert.equal(checkbox(row).checked,false);
assert.equal(checkbox(row).disabled,false);
row=vm.runInContext('nasTreeRow("nas1",{path:"Musik",name:"Musik"},["Musik"],0)',ctx);
assert.equal(checkbox(row).checked,true);
assert.equal(checkbox(row).disabled,false);
row=vm.runInContext('nasTreeRow("nas1",{path:"Audio Books",name:"Audio Books"},["Audio Books/Adventures in Odyssey","Audio Books/Ember Books"],0)',ctx);
assert.equal(checkbox(row).checked,false,'parent should not become fully selected');
assert.equal(checkbox(row).indeterminate,true,'some child folders selected show a dash');
assert.equal(checkbox(row).disabled,false,'parent remains selectable to include all children');
row=vm.runInContext('nasTreeRow("nas1",{path:"Audio Books/Adventures in Odyssey",name:"Adventures in Odyssey"},["Audio Books"],1)',ctx);
assert.equal(checkbox(row).checked,true,'selected parent inherits into children');
assert.equal(checkbox(row).disabled,true,'inherited child selection is locked');
row=vm.runInContext('nasTreeRow("nas1",{path:"Hörbücher",name:"Hörbücher"},[""],0)',ctx);
assert.equal(checkbox(row).checked,true,'legacy whole share covers every folder');
assert.equal(checkbox(row).disabled,true,'ticks would be normalised away, so they are locked');
// SMB shares show as \\server\share, WebDAV shares as their URL.
const l=js.indexOf('function nasLocation'),le=js.indexOf('function openNASEditor');
assert(l>=0&&le>l,'nasLocation missing');
vm.runInContext(js.slice(l,le),ctx);
assert.equal(vm.runInContext('nasLocation({server:"192.168.249.5",share:"Multimedia"})',ctx),'\\\\192.168.249.5\\Multimedia');
assert.equal(vm.runInContext('nasLocation({protocol:"webdav",url:"https://nas:8443/Multimedia",server:"",share:""})',ctx),'https://nas:8443/Multimedia');
for(const id of ['nas-protocol','nas-url','nas-insecure-tls','nas-smb-fields','nas-webdav-fields','nas-domain-field'])
 assert(html.includes('id="'+id+'"'),id+' missing in the NAS editor');
assert(/protocol:\$\('nas-protocol'\)\.value/.test(js),'editor must send the protocol');
assert(/protocol:item\.protocol\|\|'smb'/.test(js),'media folder changes must keep the protocol');
console.log('nas media selection ok');
