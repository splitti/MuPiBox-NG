'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.resolve(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
assert.match(html, /id="headphones-max-volume"[^>]*min="1" max="100"[^>]*value="30"/);
const controls={'headphones-volume-warning':{},'headphones-enabled':{checked:true},'headphones-max-volume':{value:'30'}};
const a=js.indexOf('function updateHeadphoneVolumeWarning(){'),b=js.indexOf("$('headphones-max-volume').addEventListener",a);
assert(a>=0&&b>a);
const ctx=vm.createContext({$:id=>controls[id]});
vm.runInContext(js.slice(a,b),ctx);
for (const [enabled,value,hidden] of [[true,'30',true],[true,'50',true],[true,'51',false],[true,'100',false],[false,'100',true]]) {
 controls['headphones-enabled'].checked=enabled;
 controls['headphones-max-volume'].value=value;
 ctx.updateHeadphoneVolumeWarning();
 assert.equal(controls['headphones-volume-warning'].hidden,hidden);
}
for(const file of fs.readdirSync(path.join(root,'locales')).filter(f=>f.endsWith('.json'))){
 const t=JSON.parse(fs.readFileSync(path.join(root,'locales',file),'utf8'));
 assert(t.headphones_limit.includes('100'));
 assert(t.headphones_volume_warning.includes('50'));
}
console.log('Headphone range, dynamic warning and translations OK');
