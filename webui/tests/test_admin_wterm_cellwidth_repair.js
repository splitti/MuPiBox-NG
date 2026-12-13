'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const src=fs.readFileSync(path.resolve(__dirname,'../static/admin/terminal-wterm.js'),'utf8');
const begin=src.indexOf('let cellWidthObserver = null;');
const end=src.indexOf('const encoder = new TextEncoder();',begin);
assert(begin!==-1&&end>begin,'missing measured-cell repair');
class Span {
 constructor(text,cols){
  this.textContent=text;
  this.classList={contains:()=>false};
  this.style={
   width:'8.5px',
   getPropertyValue:key=>key==='--term-span-cols'?String(cols):'',
  };
 }
}
let observer=null;
class FakeMutationObserver{
 constructor(fn){this.callback=fn;observer=this;}
 observe(node,opts){assert.equal(opts.childList,true);assert.equal(opts.subtree,true);}
 disconnect(){this.disconnected=true;}
}
const broken=new Span('A'.repeat(167),1);
const normal=new Span('ok',2);
const row={
 classList:{contains:x=>x==='term-row'},
 querySelectorAll:()=>[broken,normal],
};
const grid={querySelectorAll:()=>[row]};
const host={querySelector:()=>grid};
const context={
 $:()=>host,
 getComputedStyle:()=>({getPropertyValue:k=>k==='--term-cell-width'?'8.5px':''}),
 MutationObserver:FakeMutationObserver,
 Element:class {},
 Set, Number, Array,
};
vm.createContext(context);
vm.runInContext(src.slice(begin,end)+'\nthis.start=startCellWidthRepair;this.stop=stopCellWidthRepair',context);
context.start({cols:195});
assert.equal(broken.style.width,'1419.5px','167-character span must not be clipped to one cell');
assert.equal(normal.style.width,'17px','normal two-character span still occupies two cells');
broken.textContent='B'.repeat(80);
broken.style.width='8.5px';
observer.callback([{target:row}]);
assert.equal(broken.style.width,'680px','MutationObserver must repair rerendered ncurses row');
context.stop();
assert.equal(observer.disconnected,true);
console.log('wterm regression: 167-char/1-cell mismatch repaired; rerenders and cleanup passed');
