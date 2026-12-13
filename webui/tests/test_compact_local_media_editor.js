'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');

const base=path.resolve(__dirname,'../static/admin');
const admin=fs.readFileSync(path.join(base,'admin.js'),'utf8');
const css=fs.readFileSync(path.join(base,'admin.css'),'utf8');
const start=admin.indexOf('function localMediaToolPanels(row){');
const end=admin.indexOf('\nfunction mediaWizardProviderLabel',start);
assert(start>=0&&end>start,'compact local-media panels must exist');
assert(admin.includes("if(row.provider!=='local-library')grid.append(advanced);"),'local media advanced settings move below primary source fields');
assert(admin.includes('if(open)grid.append(localMediaToolPanels(row));'),'local media uses compact tools');
assert(css.includes('grid-template-columns:repeat(auto-fit,minmax(min(100%,330px),1fr))'),'tools must stack at narrow widths');

class Element {
 constructor(tag){this.tag=tag;this.children=[];this.open=false;this.events={};this.className=''}
 append(...nodes){this.children.push(...nodes)}
 addEventListener(event,listener){this.events[event]=listener}
}
let coverCalls=0,uploadCalls=0;
const context={
 document:{createElement:tag=>new Element(tag)},
 expandedLocalMediaTools:new WeakMap(),
 t:(_key,fallback)=>fallback,
 localMediaArtworkManager:()=>{coverCalls++;return new Element('cover')},
 localMediaUploadPanel:(...args)=>{uploadCalls++;return {tag:'upload',args}},
};
vm.runInNewContext(admin.slice(start,end)+'\nthis.makePanels=localMediaToolPanels;',context);
const row={provider:'local-library',source_type:'path',source_ref:'Hörspiele'};
const panels=context.makePanels(row);
assert.equal(panels.children.length,2);
const [cover,upload]=panels.children;
assert.equal(cover.tag,'details');
assert.equal(upload.tag,'details');
assert.equal(cover.open,false,'cover closed initially');
assert.equal(upload.open,false,'upload closed initially');
assert.equal(coverCalls,0,'avoid an unnecessary initial cover API fetch');
assert.equal(uploadCalls,0,'upload controls are lazy');
upload.open=true;upload.events.toggle();
assert.equal(uploadCalls,1,'upload controls appear on expansion');
assert.equal(upload.children[1].args[0],'Hörspiele');
assert.equal(upload.children[1].args[2],'Hörspiele','upload must remain scoped to the source folder');
upload.open=false;upload.events.toggle();
upload.open=true;upload.events.toggle();
assert.equal(uploadCalls,1,'reopening must preserve upload input and progress state');
const rebuilt=context.makePanels(row);
assert.equal(rebuilt.children[0].open,false);
assert.equal(rebuilt.children[1].open,true,'expanded state survives an editor rerender');
assert.equal(uploadCalls,2,'expanded panel is recreated after a rerender');
rebuilt.children[0].open=true;rebuilt.children[0].events.toggle();
assert.equal(coverCalls,1,'cover management is available when expanded');
console.log('Compact local media editor: collapsed tools, responsive layout, lazy upload, folder scoping and expansion state OK');
