'use strict';
// Box language stays independent of Admin/TTS; saving it must not rewrite
// unrelated configuration fields.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const locales=['de','en','es','fr','it','nl','sv'];
const i=html.indexOf('id="box-language-settings"');
assert(i>=0,'Box language settings must exist');
assert(html.indexOf('data-settings-scope="box-language"',i)>i,'Explicit save button required');
assert(html.indexOf('id="box-language-select"',i)>i);
assert(i>html.indexOf('id="hostname-input"')&&i<html.indexOf('id="timezone-select"'),
  'Box language must be under General, between hostname and timezone');
assert(html.indexOf('name="admin_language"')<html.indexOf('<form id="settings-form">'),
  'Admin language stays in the global toolbar');
for(const lang of locales){
 const dict=JSON.parse(fs.readFileSync(path.join(root,'locales',lang+'.json'),'utf8'));
 for(const key of ['box_language_title','box_language_label','box_language_hint','box_language_live_hint','box_language_save','box_language_saved','box_language_save_failed']){
  assert(dict[key]?.trim(),'Missing '+lang+' translation for '+key);
 }
}
function extract(name){
 const i=js.indexOf('function '+name+'(');
 assert(i>=0,'Missing '+name);
 const start=js.indexOf('{',i);let level=0;
 for(let j=start;j<js.length;j++){
  if(js[j]==='{')level++;
  if(js[j]==='}'&&--level===0)return js.slice(i,j+1);
 }
 throw new Error('Missing function close: '+name);
}
const original={
 language:'de',admin_language:'fr',tts:{language:'de-DE',voice_id:'local-voice'},
 providers:{spotify:{enabled:true}},display:{ui_size:'large'},
 parental_control:{enabled:true}
};
const mockForm={language:'en'};
const ctx=vm.createContext({
 settings:original,readSettings:()=>mockForm,document:{querySelector:()=>null}
});
const scoped=vm.runInContext('('+extract('scopedSettingsPayload')+')',ctx);
const en=scoped('box-language');
assert.equal(en.language,'en');
assert.equal(en.admin_language,'fr');
assert.equal(en.tts.language,'de-DE');
assert.equal(en.providers.spotify.enabled,true);
assert.equal(en.parental_control.enabled,true);
assert.equal(original.language,'de','State must not mutate before save');
assert.deepEqual(JSON.parse(JSON.stringify({...en,language:'de'})),original,
  'Language saving must not include any other setting changes');
console.log('Box language selector, 7 Admin locales and isolated scoped save: OK');
