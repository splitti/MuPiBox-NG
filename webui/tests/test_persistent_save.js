'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.join(__dirname,'../static/admin/');
const html=fs.readFileSync(root+'index.html','utf8');
const css=fs.readFileSync(root+'admin.css','utf8');
const js=fs.readFileSync(root+'persistent-save.js','utf8');
const main=fs.readFileSync(root+'admin.js','utf8');
const classic=fs.readFileSync(root+'classic-navigation.js','utf8');
const webui=fs.readFileSync(path.join(__dirname,'../webui.go'),'utf8');
assert(html.includes('id="admin-persistent-save"') && html.includes('id="admin-persistent-save-button"'));
assert(html.includes('id="admin-persistent-save-special"'));
assert(html.includes('src="/admin/persistent-save.js"'));
assert(css.includes('.admin-persistent-save{position:fixed;'));
assert(css.includes('#admin-main:has(#admin-save-bar:not([hidden])) .admin-persistent-save{display:none!important}'),'Never show both bottom save bars');
assert(css.includes('bottom:calc(82px + env(safe-area-inset-bottom))'));
assert(webui.includes('"/admin/persistent-save.js"'),'Version hash must cover new script');
assert(main.includes("if(typeof renderAdminPersistentSave==='function')renderAdminPersistentSave()"));
assert(classic.includes("if(typeof renderAdminPersistentSave==='function')renderAdminPersistentSave()"));
let persistCalls=[];
const button=(id,scope)=>({id,dataset:scope?{settingsScope:scope}:{},textContent:id,disabled:false,closest:()=>null,getClientRects:()=>[1]});
const scopeSave=button('scope-save','rfid'),password=button('save-password');
const fieldset=(buttons)=>({hidden:false,querySelectorAll:(selector)=>selector==='.scoped-settings-save'?buttons.filter(b=>!!b.dataset.settingsScope):[],querySelector:(selector)=>buttons.find(b=>'#'+b.id===selector)||null});
const rootFieldset=fieldset([scopeSave,password]);
const context={
 document:{getElementById:(id)=>id==='admin-persistent-save'?{dataset:{signature:'test-sig'},hidden:true}:null,querySelectorAll:(selector)=>selector==='.scoped-settings-save'?[scopeSave]:[],querySelector:()=>null},
 t:(k,f)=>f||k,message:()=>{},persistSettingsScope:async(scope)=>{persistCalls.push(scope);return true},
 requestAnimationFrame:(cb)=>cb(), MutationObserver:class {observe(){}},
};
vm.createContext(context);
vm.runInContext(js.replace(/initAdminPersistentSave\(\);\s*$/,''),context);
const actions=vm.runInContext('adminPersistentSaveActions',context)(rootFieldset);
assert.deepEqual([...actions.scopes],['rfid']);
assert.deepEqual([...actions.specials].map(b=>b.id),['save-password']);

// Regression: a screen with only ordinary settings (Theme, Player, RFID)
// must never display an idle Save dock. An actual unsaved edit is shown by
// the existing dirty-state Save/Discard dock instead.
const settingsSection={hidden:false,dataset:{adminView:'box',activeSubview:'display'},querySelectorAll:()=>[scopeSave],querySelector:()=>null};
const dock={hidden:true,dataset:{signature:''}};
context.document.getElementById=(id)=>id==='admin-persistent-save'?dock:null;
context.document.querySelector=()=>settingsSection;
vm.runInContext('renderAdminPersistentSave()',context);
assert.equal(dock.hidden,true,'Idle Theme/Player page must not show a duplicate Save prompt');
assert.equal(vm.runInContext('adminPersistentSaveScopes.length',context),0,'No global save on idle page');
// Sensitive credentials retain a distinct "Go to Save" affordance, never
// invoke an unrelated settings PUT.
const status={dataset:{},textContent:''};
const select={value:'',hidden:true,options:[],replaceChildren(...options){this.options=options},append(option){this.options.push(option)}};
const specialButton={hidden:true,textContent:''};
const title={textContent:''};
const primary={disabled:false,textContent:''};
const pieces={'admin-persistent-save':dock,'admin-persistent-save-target':select,'admin-persistent-save-special':specialButton,'admin-persistent-save-title':title,'admin-persistent-save-status':status,'admin-persistent-save-button':primary};
context.document.getElementById=id=>pieces[id]||null;
context.document.createElement=tag=>({tagName:tag,value:'',textContent:''});
context.document.querySelector=()=>({...settingsSection,querySelector:sel=>sel==='#save-password'?password:null});
vm.runInContext('renderAdminPersistentSave()',context);
assert.equal(dock.hidden,false,'Separate credential action remains accessible');
assert.equal(vm.runInContext('adminPersistentSaveScopes.length',context),0,'No generic settings save in special-action dock');
assert.equal(primary.textContent,'Zum Speichern','Special action is labelled as navigation, not Save');

vm.runInContext("adminPersistentSaveScopes=['rfid']; adminPersistentSaveSpecials=[];",context);
(async()=>{
 await vm.runInContext('adminPersistentSaveClick()',context);
 assert.deepEqual(persistCalls,['rfid'],'Should save only the approved settings scope');
 // Distinct save actions cannot be silently called via a global /settings PUT.
 persistCalls=[];
 vm.runInContext("adminPersistentSaveScopes=[]; adminPersistentSaveSpecials=[{id:'save-password'}];",context);
 vm.runInContext('adminPersistentSaveFocusTarget=()=>{}',context);
 await vm.runInContext('adminPersistentSaveClick()',context);
 assert.deepEqual(persistCalls,[],'Password save must be a separate action');
 persistCalls=[];
 context.persistSettingsScope=async scope=>{persistCalls.push(scope);return false};
 vm.runInContext("adminPersistentSaveScopes=['rfid','buttons']; adminPersistentSaveSpecials=[];",context);
 await vm.runInContext('adminPersistentSaveClick()',context);
 assert.deepEqual(persistCalls,['rfid'],'Stop on failure, never claim all settings saved');
 for(const lang of ['de','en','es','fr','it','nl','sv']){
  const d=JSON.parse(fs.readFileSync(root+'locales/'+lang+'.json','utf8'));
  for(const k of ['persistent_save_title','persistent_save_jump','persistent_save_special','persistent_save_mixed','persistent_save_done','persistent_save_error'])assert(d[k],`${lang}: ${k}`);
 }
 console.log('Persistent save: explicit safe scopes; special actions excluded; failure stops; locale and responsive tests OK.');
})().catch(err=>{console.error(err);process.exitCode=1});
