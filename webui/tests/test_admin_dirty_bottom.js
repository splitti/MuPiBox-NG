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

// A field with its own save button is a unit of its own, so that saving it
// clears the warning and "save and switch" really saves it.
const own=vm.runInContext('adminOwnSaves',context);
for(const [buttonID,unit] of Object.entries(own)){
 assert(html.includes('id="'+buttonID+'"'),'Own save button missing: '+buttonID);
 for(const id of unit.fields)assert(html.includes('id="'+id+'"'),'Own save field missing: '+id);
}
const owned=Object.values(own).flatMap(unit=>unit.fields);
const viewOnly=vm.runInContext('adminViewFields',context);
for(const id of viewOnly){
 assert(html.includes('id="'+id+'"'),'View field missing: '+id);
 assert(!owned.includes(id),'A field cannot be both: '+id);
}
// A new credential field has to be sorted in here: either it is a unit of its
// own, or it sits outside every section with a shared save button.
const outsideSections=['current-password','new-password','confirm-password','system-password-new','system-password-confirm',
 'certificate-password','certificate-totp_secret','certificate-token','nas-password','gallery-nextcloud-password','gallery-photoprism-password','gallery-synology-password',
 'abs-stream-token','community-ha-token','mqtt-password','telegram-token','parent-touch-pin',
 'abs-import-token','tts2-online-key','login-password','setup-password','setup-password-confirm'];
for(const [,id] of html.matchAll(/<input id="([A-Za-z0-9_-]+)" type="password"/g))
 assert(owned.includes(id)||outsideSections.includes(id),'Credential field without own save unit: '+id);
const secret={id:'spotify-client-secret',type:'password',value:'',matches:()=>false};
context.document.getElementById=id=>id===secret.id?secret:null;
assert.equal(vm.runInContext('adminOwnScope({id:"spotify-client-secret"})',context),'own:spotify-save-client-secret');
const before=vm.runInContext('adminScopeSnapshot("own:spotify-save-client-secret")',context);
controls.push(secret);
const section=snap();
secret.value='x';
assert.notEqual(vm.runInContext('adminScopeSnapshot("own:spotify-save-client-secret")',context),before);
assert.equal(snap(),section,'Typing a credential must not dirty the section around it');
console.log('Own save buttons: separate unsaved state.');

// One save button for a whole page: everything on it has to count.
assert.match(html,/<section id="parental-view"[^>]*data-admin-scope="parental"/);
class Element{constructor(id){this.id=id}closest(sel){return sel==='[data-admin-scope]'?{dataset:{adminScope:'parental'}}:null}}
context.Element=Element;context.probe=new Element('');context.pin=new Element('touch-sleep-pin');
assert.equal(vm.runInContext('adminControlScope(probe)',context),'parental');
assert.equal(vm.runInContext('adminControlScope(pin)',context),'own:touch-sleep-save');
assert(classic.includes('event.composedPath().find(node=>node instanceof Element&&node.isConnected)'),'Removing a row must count as a change');
