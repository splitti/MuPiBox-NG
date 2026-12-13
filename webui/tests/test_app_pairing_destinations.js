'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const root=path.join(__dirname,'..','static','admin');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const sw=fs.readFileSync(path.join(root,'sw.js'),'utf8');

// The local app is bound to its box's origin and the central app to its HTTPS origin.
// Deep linking to a different origin does not magically launch a locally installed PWA.
assert.match(html, /id="app-pairing-open"[^>]*href="\/app\/"/);
assert.match(html, /id="app-pairing-central"[^>]*href="https:\/\/app\.mupibox\.de\/"/);
assert.doesNotMatch(html.match(/<a id="app-pairing-open"[^>]*>/)[0],/target="_blank"/);
assert.match(js, /\$\('app-pairing-open'\)\.href=appPairingLocalURL\(code\)/);
assert.match(js, /\$\('app-pairing-central'\)\.href='https:\/\/app\.mupibox\.de\/#pair='\+appPairPayload\(code\)/);
assert.match(js, /link\.href=appPairingLocalURL\(code\)/);
assert.match(js, /central\.href='https:\/\/app\.mupibox\.de\/#pair='\+appPairPayload\(code\)/);

for(const lang of ['de','en','es','fr','it','nl','sv']){
 const messages=JSON.parse(fs.readFileSync(path.join(root,'locales',lang+'.json'),'utf8'));
 for(const key of ['app_pairing_open','app_pairing_open_central','app_pairing_install_scope_hint'])
  assert(messages[key],lang+' missing '+key);
}
assert.match(sw,/mupibox-admin-v[0-9]+/);
console.log('App pairing security links: local origin, central origin and translations OK');