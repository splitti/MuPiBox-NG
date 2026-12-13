'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const js = fs.readFileSync(path.join(__dirname,'../static/admin/admin.js'),'utf8');
const ctx = {
  document: {createElement(tag){return {
    tag,children:[],disabled:false,
    append(...children){this.children.push(...children)}
  }}},
  t: (_key,fallback)=>fallback,
  locale:'de',
  activeContentLanguage:()=> 'de',
  categoryTopLevelRows:category=>category.rows.filter(row=>!row.hidden),
  mediaWizardProviderLabel:()=> 'Medium',
  labelFor:(labels,id)=>labels?.de||id,
  renderNavigation:()=>{ctx.renderCount++},
  renderCount:0
};
vm.createContext(ctx);
function load(from,to){
  const start=js.indexOf(from),end=js.indexOf(to,start);
  assert(start>=0&&end>start,from+' -> '+to);
  vm.runInContext(js.slice(start,end),ctx);
}
load('function actions(list,index,remove,options={}){','function sourceReferenceLabel(type){');
load('function categoryRowsForDisplay(category){','// Content editor saves the complete navigation atomically.');
assert.match(js,/onMove:direction=>moveVisibleMedia\(category,row\.id,direction\)/,
  'The normal media overview must connect its arrows to moveVisibleMedia');
assert.doesNotMatch(js,/movesEnabled:\(category\.sort_mode\|\|'alpha_asc'\)===\'manual\'/,
  'Alphabetic sorting must not disable overview arrows');
const entry=(id,hidden=false)=>({id,provider:'local-library',labels:{de:id},hidden});
const cat={sort_mode:'alpha_asc',rows:[
  entry('hidden',true),entry('Charlie'),entry('Bravo'),entry('Alpha')
]};
ctx.cat=cat;
function ids(){return cat.rows.map(row=>row.id)}
function displayed(){return Array.from(vm.runInContext('categoryRowsForDisplay(cat).map(entry=>entry.row.id)',ctx))}
assert.deepEqual(displayed(),['Alpha','Bravo','Charlie']);
assert.equal(vm.runInContext('moveVisibleMedia(cat,"Bravo",-1)',ctx),true);
assert.equal(cat.sort_mode,'manual');
assert.deepEqual(ids(),['hidden','Bravo','Alpha','Charlie']);
assert.deepEqual(displayed(),['Bravo','Alpha','Charlie']);
assert.equal(vm.runInContext('moveVisibleMedia(cat,"Bravo",-1)',ctx),false);
assert.equal(vm.runInContext('moveVisibleMedia(cat,"missing",1)',ctx),false);
assert.deepEqual(ids(),['hidden','Bravo','Alpha','Charlie']);

cat.sort_mode='alpha_desc';
assert.deepEqual(displayed(),['Charlie','Bravo','Alpha']);
assert.equal(vm.runInContext('moveVisibleMedia(cat,"Bravo",1)',ctx),true);
assert.equal(cat.sort_mode,'manual');
assert.deepEqual(displayed(),['Charlie','Alpha','Bravo']);
// Exercise the real arrow button factory, including visible-index boundary checks.
const buttons=vm.runInContext('actions(cat.rows,cat.rows.findIndex(row=>row.id==="Alpha"),()=>{},'+
  '{visibleIndices:categoryRowsForDisplay(cat).map(entry=>entry.index),onMove:d=>moveVisibleMedia(cat,"Alpha",d)})',ctx).children;
assert.equal(buttons[0].disabled,false);
assert.equal(buttons[1].disabled,false);
buttons[0].onclick();
assert.deepEqual(displayed(),['Alpha','Charlie','Bravo']);
assert.equal(ctx.renderCount,1);
const first=vm.runInContext('actions(cat.rows,cat.rows.findIndex(row=>row.id==="Alpha"),()=>{},'+
  '{visibleIndices:categoryRowsForDisplay(cat).map(entry=>entry.index),onMove:d=>moveVisibleMedia(cat,"Alpha",d)})',ctx).children;
assert.equal(first[0].disabled,true,'first item cannot move up');
assert.equal(first[1].disabled,false);
console.log('Overview media arrows: alphabetic-to-manual reorder, hidden rows, boundaries and buttons OK');