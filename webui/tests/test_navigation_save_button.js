'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root=path.join(__dirname,'../static/admin/');
const html=fs.readFileSync(root+'index.html','utf8');
const css=fs.readFileSync(root+'admin.css','utf8');
const js=fs.readFileSync(root+'admin.js','utf8');
assert.match(html, /id="navigation-save-bar"[^>]*>/);
assert.match(html, /id="save-navigation"[^>]*>Speichern<\/button>/);
assert.doesNotMatch(html.match(/<button id="save-navigation"[^>]*>/)[0], /\shidden(?:\s|>)/);
assert.match(css, /\.navigation-save-bar\{position:fixed;/);
assert.match(css, /\.navigation-save-bar\{left:12px;right:12px;bottom:calc\(82px \+ env\(safe-area-inset-bottom\)\)/);
assert.match(css, /#navigation-view\{padding-bottom:106px\}/);
assert.match(js, /\$\('save-navigation'\)\.onclick=\(\)=>\{void saveNavigationPending\(\)\}/);
const statusNode={dataset:{},textContent:''};
const button={hidden:true,disabled:false,textContent:'',setAttribute(name,value){this[name]=value;}};
const elements={'navigation-save-status':statusNode,'save-navigation':button};
const context={locale:'de',t:(key,fallback)=>({save:'Speichern',navigation_save_saving:'Speichert …'}[key]||fallback),$:(id)=>elements[id]};
vm.createContext(context);
const begin=js.indexOf('function navSaveStatus(state){');
const end=js.indexOf('function queueNavigationAutosave(',begin);
assert(begin>=0 && end>begin);
vm.runInContext(js.slice(begin,end),context);
for(const [state,enabled,label,status] of [
 ['idle',false,'Speichern',''],
 ['pending',true,'Speichern','Änderungen noch nicht gespeichert'],
 ['saving',false,'Speichert …','Speichert …'],
 ['saved',true,'Speichern','Gespeichert'],
 ['error',true,'Speichern','Speichern fehlgeschlagen']
]){
 vm.runInContext(`navSaveStatus('${state}')`,context);
 assert.equal(button.hidden,false,`${state} must remain visible`);
 assert.equal(button.disabled,!enabled,`${state} enabled state`);
 assert.equal(button.textContent,label,`${state} label`);
 assert(statusNode.textContent.includes(status),`${state} status message`);
}
for(const language of ['de','en','es','fr','it','nl','sv']){
 const dict=JSON.parse(fs.readFileSync(root+'locales/'+language+'.json','utf8'));
 assert(dict.navigation_save_saving,language+' missing translation');
}
console.log('Persistent navigation save button: visible, save states, locale labels, desktop and mobile placement OK.');
