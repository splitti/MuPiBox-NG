'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const root=path.join(__dirname,'../static/admin');
const nodes={};
const node=id=>nodes[id]??={id,value:'',checked:false,hidden:false,options:{length:1},add(){}};
const calls=[];
const made=[];
const ctx=vm.createContext({settings:null,t:(key,fallback)=>fallback||key,
 document:{getElementById:node,createElement(tag){
  const listeners={};
  const el={tag,dataset:{},children:[],open:false,append(...c){this.children.push(...c)},addEventListener(n,f){listeners[n]=f},fire(n){listeners[n]?.()}};
  made.push(el);return el}},
 galleryUploadJPEG:(...args)=>{calls.push(args);return 'jpeg'},
 userMediaArtworkEditor:(kind,id,provider,options)=>({kind,id,options})});
vm.runInContext(fs.readFileSync(path.join(root,'classic-home.js'),'utf8'),ctx);

// Off by default; the layout choice belongs to the switch.
ctx.fillClassicHome({});
assert.equal(node('category-cards').checked,false);
assert.equal(node('category-cards-layout-row').hidden,true);
assert.equal(node('category-cards-layout').value,'three');
node('category-cards').checked=true;node('category-cards').onchange();
assert.equal(node('category-cards-layout-row').hidden,false);
node('category-cards-layout').value='grid';
const saved=ctx.readClassicHome();
assert.equal(saved.category_cards,true);
assert.equal(saved.category_cards_layout,'grid');
ctx.fillClassicHome({category_cards:true,category_cards_layout:'stage'});
assert.equal(node('category-cards').checked,true);
assert.equal(node('category-cards-layout').value,'stage');

// A photo is turned and shrunk before it is sent, also one the box could take.
const editor=ctx.categoryPictureEditor('emma');
assert.equal(editor.kind,'category');
assert.equal(editor.options.accept,'image/*');
assert.equal(editor.options.prepare('photo'),'jpeg');
assert.deepEqual(calls,[['photo',1024,'#fff']]);

// Closed picture editors of the app groups ask the box for nothing.
const details=ctx.categoryPictureDetails('community-games',false);
assert.equal(details.children.length,1);
details.open=true;details.fire('toggle');details.fire('toggle');
assert.equal(details.children.length,2);
assert.equal(details.children[1].id,'community-games');
assert.equal(ctx.categoryPictureDetails('__favorites',true).children.length,2);

const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const admin=fs.readFileSync(path.join(root,'admin.js'),'utf8');
// Outside the Classic-only part: the view exists in both interfaces.
assert(html.indexOf('id="category-cards"')<html.indexOf('id="classic-home-options"'));
assert(admin.includes('if(open)grid.append(categoryPictureEditor(category.id))'));
assert(admin.includes('options.prepare?await preparedArtwork(options.prepare,selected):selected'));
console.log('Category cards: switch, layout and category pictures OK');
