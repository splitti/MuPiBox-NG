'use strict';
// Both old "nas" and canonical "nas-library" must share one library filter.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const source = fs.readFileSync(path.join(__dirname, '../static/library/browser.js'), 'utf8');
const begin = source.indexOf(' Library.prototype.providerOf=function(item){');
const end = source.indexOf(' Library.prototype.favoriteSnapshot=function(item,title){', begin);
assert(begin >= 0 && end > begin, 'provider and filter logic must be present');
function node(tag, cls = '', text = '') {
  return {tag, cls, textContent:text, children:[], dataset:{}, attributes:{},
    append(...items){this.children.push(...items)},
    replaceChildren(...items){this.children=[...items]},
    setAttribute(name,value){this.attributes[name]=value}};
}
const ctx = {node, LIB_T:de=>de, Library:function(){}};
vm.createContext(ctx);
vm.runInContext(source.slice(begin,end),ctx);
const browser = new ctx.Library();
browser.source='all';
browser.sources=node('nav');
browser.homeCategories=[{items:[
  {provider:'nas',title:'Legacy NAS'},
  {provider:'nas-library',title:'Current NAS'},
  {provider:'local-library',title:'On the box'}
]}];
browser.refresh=()=>{};
assert.equal(browser.providerOf({provider:'nas'}),'nas-library');
assert.equal(browser.providerOf({provider:'nas-library'}),'nas-library');
assert.equal(browser.providerOf({playback_target:{provider:'nas'}}),'nas-library');
browser.drawSources();
const buttons=browser.sources.children.filter(entry=>entry.tag==='button');
const nas=buttons.filter(button=>button.dataset.source==='nas-library');
assert.equal(nas.length,1,'NAS must be listed exactly once');
assert.equal(nas[0].textContent,'NAS');
assert(!buttons.some(button=>button.dataset.source==='nas'),'legacy NAS must not have a separate filter');
nas[0].onclick();
assert.equal(browser.source,'nas-library','legacy and canonical rows must use one search source');
assert(source.includes("this.providerOf(item)===this.source"),'category filters use the canonical provider');
console.log('Library NAS source deduplication: OK');
