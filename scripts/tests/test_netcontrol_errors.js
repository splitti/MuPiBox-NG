// Every code the backend can report needs a text the page actually looks up.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const sources=['internal/server/network_control.go','internal/netguard/guard.go'].map(p=>fs.readFileSync(p,'utf8')).join('\n');
const codes=new Set([...sources.matchAll(/"(network_[a-z_]+)"/g)].map(m=>m[1]));
assert(codes.size>15);
for(const lang of ['de','en','es','fr','it','nl','sv']){
 const texts=JSON.parse(fs.readFileSync('webui/static/admin/locales/'+lang+'.json','utf8'));
 for(const code of codes){
  const key='netcontrol_error_'+code.replace(/^network_/,'');
  assert(texts[key],lang+': '+key+' is missing');
 }
}
console.log('network change error texts cover '+codes.size+' codes');
