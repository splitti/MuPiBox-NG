'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const dir=path.join(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(dir,'admin.js'),'utf8');
const css=fs.readFileSync(path.join(dir,'admin.css'),'utf8');
const svg=fs.readFileSync(path.join(dir,'icons/providers/mixed-collection.svg'),'utf8');
const ctx={
 navigation:{categories:[]},idCounter:0,
 providerCatalog:{'local-library':{types:['path']}},
 expandedCategories:new WeakSet(),expandedMedia:new WeakSet(),
 providerEnabledForContent:()=>true,activeContentLanguage:()=> 'de',
 saveNavigationPending:async()=>true,refreshContentStorage:async()=>{},
 renderNavigation:()=>{ctx.renders=(ctx.renders||0)+1},
 message:()=>{},closeMediaWizard:()=>{},requestAnimationFrame:()=>{},
 t:(key,fallback)=>fallback,contentCountLabel:n=>n+' media items',
 labelFor:(labels,id)=>labels?.de||id,
 mediaWizardProviderLabel:provider=>provider,
};
vm.createContext(ctx);
function slice(from,to){
 const start=js.indexOf(from),end=js.indexOf(to,start);
 assert(start>=0&&end>start,'missing '+from+' -> '+to);
 vm.runInContext(js.slice(start,end),ctx)
}
slice('function mixedSelectedRows(row){','function renderMixedMembers(grid,row,category){');
slice('function renderMixedMembers(grid,row,category){','function mediaEditorSummary(row){');
slice('async function createMediaFromWizard(provider,categoryID,picked=null,','async function openAddMediaWizard(');
slice('function categoryRowsForDisplay(category){','// Content editor saves the complete navigation atomically.');
const cat={id:'stories',sort_mode:'manual',rows:[
 {id:'spotify',provider:'spotify',labels:{de:'Drei ???'}},
 {id:'audible',provider:'audible',labels:{de:'Die Seiten der Welt'}},
 {id:'mix',provider:'mixed-collection',labels:{de:'Test'},source_ref:'["spotify","audible"]'},
 {id:'other',provider:'local-library',labels:{de:'Unverknüpft'}}
]};
ctx.navigation.categories=[cat];
let top=vm.runInContext('categoryTopLevelRows(navigation.categories[0]).map(r=>r.id)',ctx);
assert.deepEqual(Array.from(top),['mix','other'],'mixed members must be absent at category level');
top=vm.runInContext('categoryRowsForDisplay(navigation.categories[0]).map(e=>e.row.id)',ctx);
assert.deepEqual(Array.from(top),['mix','other'],'top-level sort must not reintroduce members');
class Node{
 constructor(tag){this.tag=tag;this.children=[];this.style={};this.dataset={};this.disabled=false}
 append(...children){this.children.push(...children)}
 setAttribute(key,value){this[key]=value}
}
ctx.document={createElement:tag=>new Node(tag)};
ctx.renderMediaSource=(row,category,index,options)=>{
 assert.equal(category,cat);
 assert.equal(options.mixedParent,cat.rows[2]);
 assert.equal(index,cat.rows.indexOf(row));
 ctx.childRenderOptions=(ctx.childRenderOptions||[]).concat([options]);
 const element=new Node('child');
 element.id=row.id;
 return element
};
ctx.openAddMediaWizard=(...args)=>{ctx.wizardArgs=args};
const grid=new Node('grid');
ctx.grid=grid;
vm.runInContext('renderMixedMembers(grid,navigation.categories[0].rows[2],navigation.categories[0])',ctx);
assert.equal(grid.children.length,1);
const wrapper=grid.children[0];
assert.equal(wrapper.children[1].children.length,2,'two source cards must be nested');
assert.equal(wrapper.children[1].children[0].id,'spotify');
assert.equal(wrapper.children[1].children[1].id,'audible');
assert.equal(wrapper.children.at(-1).className,'mixed-add-media');
wrapper.children.at(-1).onclick();
assert.deepEqual(Array.from(ctx.wizardArgs),['stories','','mix'],'wizard must target the collection');
ctx.childRenderOptions[0].mixedMove(0,1);
assert.deepEqual(JSON.parse(cat.rows[2].source_ref),['audible','spotify'],'reorder must update mixed parent links');
const detached=cat.rows[3];
assert.equal(detached.id,'other');
(async()=>{
 await vm.runInContext('createMediaFromWizard("local-library","stories",{name:"Neues Hörspiel",source_type:"path",source_ref:"music/new"},{mixedParentID:"mix"})',ctx);
 const newRow=cat.rows.at(-1);
 assert.equal(newRow.labels.de,'Neues Hörspiel');
 assert(JSON.parse(cat.rows[2].source_ref).includes(newRow.id),'newly created media must be linked to mixed parent');
 const overview=Array.from(vm.runInContext('categoryTopLevelRows(navigation.categories[0]).map(r=>r.id)',ctx));
 assert(!overview.includes(newRow.id),'new media must not appear separately at category level');
 assert(overview.includes('mix'));
 const disney={id:'disney',provider:'mixed-collection',labels:{de:'Disney'},source_ref:'["mix"]',collection:true};
 cat.rows.push(disney);
 const nestedTop=Array.from(vm.runInContext('categoryTopLevelRows(navigation.categories[0]).map(r=>r.id)',ctx));
 assert.deepEqual(nestedTop,['other','disney']);
 assert.equal(vm.runInContext('mixedContainsRow(navigation.categories[0],"disney","mix")',ctx),true);
 assert.equal(vm.runInContext('mixedContainsRow(navigation.categories[0],"mix","disney")',ctx),false);
 assert.equal(vm.runInContext('mixedNestingDepth(navigation.categories[0],"disney")',ctx),2);
 ctx.renderMediaSource=(row,category,index,options)=>{
  assert.equal(options.mixedParent,disney);
  const element=new Node('child');element.id=row.id;return element
 };
 const nestedGrid=new Node('grid');
 ctx.nestedGrid=nestedGrid;
 vm.runInContext('renderMixedMembers(nestedGrid,navigation.categories[0].rows.at(-1),navigation.categories[0])',ctx);
 assert.equal(nestedGrid.children[0].children[1].children[0].id,'mix');
 await vm.runInContext('createMediaFromWizard("mixed-collection","stories",{name:"Neue Untersammlung",source_type:"rows",source_ref:"[]"},{mixedParentID:"disney"})',ctx);
 assert(JSON.parse(disney.source_ref).includes(cat.rows.at(-1).id));
 assert.equal(cat.rows.at(-1).provider,'mixed-collection');
 assert(svg.includes('<svg')&&svg.includes('path')&&svg.includes('B9CEFF'));
 assert(js.includes("iconSrc:'/admin/icons/providers/mixed-collection.svg'"));
 assert(css.includes('.mixed-member-list'));
 console.log('Mixed collection admin: grouped-only display, nested editing, reordering, creation, icon OK.');
})().catch(error=>{console.error(error);process.exitCode=1});
