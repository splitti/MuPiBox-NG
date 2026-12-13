'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const js=fs.readFileSync(path.join(__dirname,'../static/admin/admin.js'),'utf8');

class Node {
 constructor(tag){this.tag=tag;this.children=[];this.dataset={};this.value='';this.classList={toggle(){},remove(){}}}
 append(...nodes){this.children.push(...nodes)}
 replaceChildren(){this.children=[]}
 setAttribute(){}
 addEventListener(){}
 querySelectorAll(selector){return this.children.filter(n=>selector==='button'&&n.tag==='button')}
}
const category={id:'apps',labels:{de:'Apps'},rows:[]};
const body=new Node('body');
let enabled=true,saves=0;
const ctx={
 document:{body,createElement:tag=>new Node(tag)},
 navigation:{categories:[category]},settings:{},nasSources:[],idCounter:0,
 t:(key,fallback)=>fallback,activeContentLanguage:()=> 'de',
 labelFor:(labels,id)=>labels.de||id,
 closeMediaWizard:()=>body.replaceChildren(),message:()=>{},
 request:async url=>{if(url==='/api/admin/settings')return {services:{tonstudio:{enabled}}};
 if(url==='/api/admin/nas/sources')return {sources:[]};throw Error('Unexpected API '+url)},
 MEDIA_WIZARD_SOURCES:[{provider:'tonstudio',desc:'media_wizard_tonstudio_desc',fallback:'Tonstudio'}],
 mediaWizardProviderLabel:()=> 'Tonstudio',createProviderIcon:()=>new Node('icon'),
 providerCatalog:{tonstudio:{types:[]}},expandedCategories:new WeakSet(),expandedMedia:new WeakSet(),
 saveNavigationPending:async()=>{saves++;return true},renderNavigation:()=>{},
 refreshContentStorage:async()=>{},requestAnimationFrame:()=>{},console
};
vm.createContext(ctx);
function load(from,to){
 const start=js.indexOf(from),end=js.indexOf(to,start);
 assert(start>=0&&end>start);
 vm.runInContext(js.slice(start,end),ctx);
}
load('function providerEnabledForContent(','const MEDIA_WIZARD_SOURCES=');
load('async function createMediaFromWizard(','function bindSpotifyWizardSearch(');
load('async function openAddMediaWizard(','function mediaRowHasGenericLabel(');
(async()=>{
 await ctx.openAddMediaWizard('apps');
 const dialog=body.children[0].children[0];
 const sources=dialog.children[4],details=dialog.children[5],add=dialog.children[6].children[2];
 assert.equal(add.disabled,true);
 await sources.children[0].onclick();
 assert.equal(details.hidden,false);
 assert.equal(details.children[0].children[0].textContent,'Tonstudio');
 assert.equal(add.disabled,false);
 await add.onclick();
 assert.equal(saves,1);
 assert.equal(category.rows.length,1);
 const row=category.rows[0];
 assert.equal(row.provider,'tonstudio');
 assert.equal(row.labels.de,'Tonstudio');
 assert.equal(row.source_type,'');
 assert.equal(row.source_ref,'');
 assert.equal(row.collection,false);
 enabled=false;
 await ctx.openAddMediaWizard('apps','tonstudio');
 const disabledDialog=body.children[0].children[0];
 assert.equal(disabledDialog.children[4].children.length,0);
 assert.equal(disabledDialog.children[6].children[2].disabled,true);
 await assert.rejects(ctx.createMediaFromWizard('tonstudio','apps'),/deaktiviert/);
 assert.equal(saves,1);
 console.log('Tonstudio wizard: selection, save and disabled-service guard OK');
})().catch(error=>{console.error(error);process.exitCode=1});
