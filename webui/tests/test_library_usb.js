'use strict';
// A USB stick must show its content on the library page, not just a source button (#191).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const source = fs.readFileSync(path.join(__dirname, '../static/library/browser.js'), 'utf8');
const begin = source.indexOf(' Library.prototype.providerOf=function(item){');
const end = source.indexOf(' Library.prototype.drawBreadcrumb=function(){', begin);
assert(begin >= 0 && end > begin, 'library logic must be present');

const album = {provider:'usb-library', title:'Album on the stick', playback_target:{provider:'usb-library', type:'local-folder', id:'a'}};
const local = {id:'music', labels:{de:'Musik'}, rows:[{items:[{provider:'local-library', title:'On the box'}]}]};

async function show(source_, home, usb) {
  const asked = [];
  const node = () => ({children:[], dataset:{}, append(...c){this.children.push(...c)}, replaceChildren(){this.children=[]},
    setAttribute(){}, querySelectorAll:()=>[]});
  const ctx = {node, LIB_T:de=>de, label:l=>l?.de, Library:function(){}, URLSearchParams, Date,
    api:async url=>{asked.push(url); if(url==='/api/home')return {categories:home}; if(url==='/api/usb-media'){if(usb instanceof Error)throw usb; return usb} throw Error(url)}};
  vm.createContext(ctx);
  vm.runInContext(source.slice(begin, end), ctx);
  const page = new ctx.Library();
  Object.assign(page, {source:source_, tab:'categories', stack:[], query:'', sequence:0, homeCategories:[],
    results:node(), tabs:node(), sources:node(), setStatus(){}, drawBreadcrumb(){}, error(e){throw e},
    drawCategories(c){this.shown=c}});
  await page.refresh();
  return {asked, buttons:page.sources.children.map(b=>b.dataset.source).filter(Boolean),
    titles:page.shown.flatMap(c=>c.items.map(i=>i.title)), rows:page.shown.flatMap(c=>c.rows.flatMap(r=>r.items.map(i=>i.title)))};
}

(async()=>{
  const row = {id:'__usb', labels:{de:'USB'}, rows:[{items:[album]}]};
  // Home with a USB row: once, under "USB" and under "all sources".
  let got = await show('usb-library', [row, local], {items:[]});
  assert.deepEqual([...got.titles], ['Album on the stick']);
  assert.deepEqual([...got.rows], ['Album on the stick']);
  assert(!got.asked.includes('/api/usb-media'), 'the row is already there');
  got = await show('all', [row, local], {items:[]});
  assert.deepEqual([...got.titles], ['Album on the stick', 'On the box']);
  // Home style with a symbol instead of a row.
  got = await show('usb-library', [local], {items:[album]});
  assert(got.buttons.includes('usb-library'));
  assert.deepEqual([...got.titles], ['Album on the stick']);
  // No stick, or the question fails: the page works as before.
  for (const none of [{items:[]}, {}, new Error('offline')]) {
    got = await show('all', [local], none);
    assert(!got.buttons.includes('usb-library'));
    assert.deepEqual([...got.titles], ['On the box']);
  }
  console.log('Library USB content: OK');
})().catch(e=>{console.error(e);process.exit(1)});
