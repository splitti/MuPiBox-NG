'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const classic=fs.readFileSync(path.join(root,'classic-navigation.js'),'utf8');
const css=fs.readFileSync(path.join(root,'classic-navigation.css'),'utf8');
const globalCss=fs.readFileSync(path.join(root,'admin.css'),'utf8');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
assert.match(css,/\.admin-save-bar\{position:fixed;right:clamp\(/,'Unsaved settings dock must be fixed at bottom');
assert.match(css,/\.admin-save-bar\{left:12px;right:12px;bottom:calc\(82px \+ env\(safe-area-inset-bottom\)\)/,'Mobile dock must be above bottom navigation');
assert.doesNotMatch(css,/\.admin-save-bar\{top:(?:54|62|70)px/,'No old sticky-top position');
assert.match(globalCss,/#admin-main:has\(#admin-save-bar:not\(\[hidden\]\)\) \.admin-persistent-save\{display:none!important\}/,'Never show two overlapping save docks');
assert(html.includes('id="admin-dirty-save"')&&html.includes('id="admin-dirty-discard"'));
const controls=[
 {name:'theme',type:'text',value:'modern-dark',get checked(){return false},matches:()=>false},
 {name:'status_icon_clock',type:'checkbox',checked:true,matches:s=>s==='[data-status-icon]'},
 {name:'status_icon_wifi',type:'checkbox',checked:true,matches:s=>s==='[data-status-icon]'},
];
const fieldset={querySelectorAll:()=>controls};
const button={dataset:{settingsScope:'theme'},closest:()=>fieldset};
const context={location:{hash:'#box/display'},document:{querySelectorAll:sel=>sel==='.scoped-settings-save'?[button]:[]}};
vm.createContext(context);
const start=classic.indexOf('const adminDirtyScopes=');
const end=classic.indexOf('function adminResetDirtyBaselines()',start);
assert(start!==-1&&end>start);
vm.runInContext(classic.slice(start,end),context);
const snap=()=>vm.runInContext('adminScopeSnapshot("theme")',context);
const baseline=snap();
controls[1].checked=false;
assert.equal(snap(),baseline,'Clock toggle auto-saves and must not dirty Theme');
controls[2].checked=false;
assert.equal(snap(),baseline,'Wi-Fi icon toggle auto-saves and must not dirty Theme');
controls[0].value='dreamy-pastel';
assert.notEqual(snap(),baseline,'A real theme edit must still count as unsaved');
assert.equal(vm.runInContext('adminIsImmediateControl({name:"status_icon_clock",matches:()=>false})',context),true);
assert.equal(vm.runInContext('adminIsImmediateControl({name:"custom_icon_new",matches:()=>true})',context),true,'Future status icons must also be excluded');
assert(classic.includes('if(adminIsImmediateControl(event.target)||event.target.closest(\'[data-status-icon]\'))return;'),'Click listener must ignore immediate controls');
assert(classic.includes('if(!event.isTrusted||adminIsImmediateControl(event.target))return;'),'Input/change listeners must ignore immediate controls');
console.log('Save dock: fixed bottom on desktop/mobile, no duplicate, immediate clock and status icons excluded from dirty state.');
