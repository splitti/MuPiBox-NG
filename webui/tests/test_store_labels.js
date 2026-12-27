// The store takes its words from the locale files; every group and state the
// code asks for is there in every language.
const fs=require('fs'),path=require('path'),assert=require('assert'),test=require('node:test');
const admin=path.join(__dirname,'../static/admin');
const store=require('../static/admin/store-model.js');
test('store words are complete in every language',()=>{
  const source=fs.readFileSync(path.join(admin,'plugin-apps.js'),'utf8');
  const keys=[...new Set([...source.matchAll(/tx\('(store_[a-z_]+)'/g)].map(m=>m[1]))];
  assert.ok(keys.length>10);
  keys.push(...store.GROUPS.map(group=>'store_group_'+group.replace('-','_')));
  for(const lang of ['de','en','es','fr','it','nl','sv']){
    const words=JSON.parse(fs.readFileSync(path.join(admin,'locales',lang+'.json'),'utf8'));
    for(const key of keys.filter(key=>key!=='store_group_'))assert.ok(words[key],lang+' missing '+key);
  }
});
