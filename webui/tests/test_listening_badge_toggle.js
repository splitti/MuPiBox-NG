'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const qml=fs.readFileSync(path.join(root,'../../../ui/qtquick/App.qml'),'utf8');
const badge=fs.readFileSync(path.join(root,'../../../ui/qtquick/ListeningBadge.qml'),'utf8');

assert.match(html,/<select name="player_listening_badges">/);
assert.match(js,/field\('player_listening_badges'\)\.value=v\.player\?\.listening_badges==='on'\?'on':'off'/);
assert.match(js,/listening_badges:field\('player_listening_badges'\)\.value/);
assert.match(qml,/showListeningBadges = !!\(data && data\.player && data\.player\.listening_badges === "on"\)/);
const n=(qml.match(/ListeningBadge\s*\{/g)||[]).length;
const gated=(qml.match(/enabledBySettings:\s*root\.showListeningBadges/g)||[]).length;
assert.equal(n,11,'Expected all 11 cover layouts to retain their badges');
assert.equal(gated,n,'Every listening badge must respect the admin setting');
assert.match(badge,/visible: enabledBySettings && \(/);
for(const lang of ['de','en','es','fr','it','nl','sv']){
 const translations=JSON.parse(fs.readFileSync(path.join(root,'locales',lang+'.json'),'utf8'));
 for(const suffix of ['','_on','_off','_hint'])
    assert(translations['player_listening_badges'+suffix],lang+' missing listening badge translation: '+suffix);
}
console.log('Hörstatus badge toggle: admin round-trip, seven locales and 11 cover layouts verified.');
