'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const source=fs.readFileSync(path.resolve(__dirname,'../static/library/browser.js'),'utf8');
const start=source.indexOf(' Library.prototype.drawCategories=function(categories){');
const end=source.indexOf(' Library.prototype.makeCard=function(item){',start);
assert(start>=0&&end>start,'library category renderer missing');
function node(tag,cls='',content=''){
 const el={tag,cls,textContent:content,children:[],attributes:{},
  append(...elements){this.children.push(...elements)},
  replaceChildren(...elements){this.children=[...elements]},
  setAttribute(name,value){this.attributes[name]=value},
  querySelector(selector){
   if(selector==='.mupi-library-card-text')return this.children.find(x=>x.cls==='mupi-library-card-text')||null;
   return null
  }
 };
 return el;
}
const context={node,label:labels=>labels?.de||labels?.en||'',LIB_T:text=>text};
context.Library=function Library(){this.results=node('div','results')};
context.Library.prototype.setStatus=function(status){this.status=status};
context.Library.prototype.makeCard=function(item){
 const card=node('article','mupi-library-card',item.title);
 card.append(node('div','mupi-library-card-text',item.title));
 return card;
};
vm.createContext(context);
vm.runInContext(source.slice(start,end),context);
const row=(label,titles)=>({labels:{de:label},items:titles.map(title=>({title}))});
function render(rows){
 const library=new context.Library();
 library.drawCategories([{name:'Podcasts',items:rows.flatMap(row=>row.items),rows}]);
 return library;
}
function child(parent,cls){return parent.children.filter(node=>node.cls===cls)}
const podcast=render([row('Meine Sammlung',['Meine Sammlung']),row('Wissen mit Johnny',['Wissen mit Johnny']),row('Wissen mit Zoé',['Wissen mit Zoé'])]);
const section=child(podcast.results,'mupi-library-shelf')[0];
assert(section,'Podcasts section missing');
const condensed=child(section,'mupi-library-condensed-rows');
assert.equal(condensed.length,1,'three single-item podcast rows should share one cover grid');
assert.equal(condensed[0].children.length,3,'all three covers must be visible in the shared grid');
assert.deepEqual(condensed[0].children.map(card=>card.textContent),['Meine Sammlung','Wissen mit Johnny','Wissen mit Zoé']);
assert.equal(child(section,'mupi-library-cover-row').length,0,'no redundant single-card shelves');
const mixed=render([row('Einzel',['Solo']),row('Staffel',['Folge 1','Folge 2']),row('Andere',['Weitere'])]);
const mixedSection=child(mixed.results,'mupi-library-shelf')[0];
assert.equal(child(mixedSection,'mupi-library-condensed-rows').length,0,'do not merge separate groups across multi-item rows');
assert.equal(child(mixedSection,'mupi-library-cover-row').length,3,'existing shelf layout is retained for other rows');
const different=render([row('Unsere Auswahl',['Podcast A']),row('Ein weiterer Podcast',['Podcast B'])]);
const differentGrid=child(child(different.results,'mupi-library-shelf')[0],'mupi-library-condensed-rows')[0];
const caption=child(differentGrid.children[0].children[0],'mupi-library-row-context');
assert.equal(caption[0]?.textContent,'Unsere Auswahl','different row name must remain visible');
console.log('Library: three singleton podcasts share one grid; multiple-item rows retain grouping; row context preserved.');