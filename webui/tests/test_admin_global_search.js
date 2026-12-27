'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const base=path.join(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(base,'admin.js'),'utf8');
const html=fs.readFileSync(path.join(base,'index.html'),'utf8');
const css=fs.readFileSync(path.join(base,'admin.css'),'utf8');
const ctx={document:{documentElement:{dataset:{adminExpert:'1'}},querySelector:()=>({querySelectorAll:()=>[]})},t:(key,fallback)=>fallback||key};
vm.createContext(ctx);
function evaluate(start,end){
 const a=js.indexOf(start),b=js.indexOf(end,a);
 assert(a>=0&&b>a,`Missing ${start}`);
 vm.runInContext(js.slice(a,b),ctx);
}
evaluate('const ADMIN_GROUPS=','function adminRouteMatches(');
evaluate('const ADMIN_SUBVIEWS=','let adminNavigationReady=');
evaluate('const ADMIN_GLOBAL_SEARCH_SYNONYMS=','function adminDefaultSubview(');
evaluate('function adminSubviewIcon(view,id)', 'function initAdminNavigation()');
function has(query,expected){
 const matches=vm.runInContext(`adminGlobalSearchMatches(${JSON.stringify(query)})`,ctx);
 assert(matches.some(result=>result.key===expected),`${query}: expected ${expected}; got ${matches.map(r=>r.key).join(', ')}`);
}
for(const [term,target] of [
 ['barcode','hardware/rfid'],['WLAN','network/overview'],['gpio','hardware/controls'],
 ['nas','providers/nas'],['Spotify','providers/spotify'],['Lüfter','hardware/fan'],
 ['updates','maintenance/updates'],['Mixed Media','navigation'],
 ['Elternkontrolle','parental'],['bootzeit','system/performance'],
 ['Galerie','providers/gallery'],['profile','profiles'],['user','profiles'],['user accounts','profiles'],['Benutzer','profiles'],['Benutzerkonten','profiles'],['Profilverwaltung','profiles']
])has(term,target);
assert.equal(vm.runInContext('adminGlobalSearchMatches("zzzz-not-existing").length',ctx),0);
assert.equal(vm.runInContext('adminGlobalSearchMatches("  ").length',ctx),0);
assert(html.includes('id="admin-global-search-open"'));
assert(html.includes('id="admin-global-search-dialog"'));
assert(css.includes('.admin-global-search-result:focus-visible'));
for(const locale of ['de','en','es','fr','it','nl','sv']){
 const messages=JSON.parse(fs.readFileSync(path.join(base,'locales',locale+'.json'),'utf8'));
 for(const key of ['admin_search_open','admin_search_title','admin_search_placeholder','admin_search_hint','admin_search_matches','admin_search_empty'])assert(messages[key],`${locale}: ${key}`);
}
console.log('Admin global search: route matching, keyboard-friendly dialog, translations OK.');

const diagnosticsPanel=html.match(/<fieldset id="diagnostics-fieldset"[\s\S]*?<\/fieldset>/)?.[0];
assert(diagnosticsPanel?.includes('href="https://github.com/splitti/MuPiBox-NG/issues"'),
 'The diagnostics panel must link to the GitHub Issues list');

for(const term of ['profile','profiles','user','users','user accounts','Benutzer','Benutzerkonten','Profilverwaltung'])assert.equal(vm.runInContext(`adminGlobalSearchMatches(${JSON.stringify(term)})[0].key`,ctx),'profiles',term+' must lead directly to user profiles');
