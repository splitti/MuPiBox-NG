'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const classic=fs.readFileSync(path.join(root,'classic-navigation.js'),'utf8');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');

assert.match(html,/<section class="plugin-catalog-section" data-admin-no-dirty\b/,
 'Plugin catalog must be explicitly excluded from settings dirty-state detection');

// Only the main Community Apps enable switch belongs to the plugins settings
// scope. Catalog, install flows and independently saved configurations do not.
for(const [tag,attrs] of [
 ['section','class="plugin-installed-section" id="community-themes-panel"'],
 ['section','class="plugin-prerequisites-section"'],
 ['details','id="community-links-config"'],
 ['details','id="community-ha-config"'],
 ['details','class="plugin-developer-upload" id="plugin-apps-developer"']
]){
 const expected=`<${tag} ${attrs} data-admin-no-dirty`;
 assert.ok(html.includes(expected),`Independent plugin UI must not dirty settings: ${attrs}`);
}

const viewOnly={};
function control(name,value,inCatalog=false,type="select-one"){
 return {
  name,id:name,type,value,
  matches:()=>false,
  closest:selector=>selector==='[data-admin-no-dirty]'&&inCatalog?viewOnly:null
 };
}
const toggle={
 name:'community_apps_enabled',type:'checkbox',checked:false,
 matches:()=>false,closest:()=>null
};
const sort=control('plugin-apps-sort','name',true);
const category=control('plugin-apps-category','all',true);
const upload=control('plugin-apps-upload','',true,'file');
const themeUpload=control('community-themes-upload','',true,'file');
const haUrl=control('community-ha-url','',true,'url');
const linksAllowlist=control('community-links-allowed','',true,'textarea');
const controls=[toggle,sort,category,upload,themeUpload,haUrl,linksAllowlist];
const fieldset={querySelectorAll:()=>controls};
const button={dataset:{settingsScope:'plugins'},closest:()=>fieldset};
const context={
 location:{hash:'#providers/plugins'},
 document:{querySelectorAll:selector=>selector==='.scoped-settings-save'?[button]:[]}
};
vm.createContext(context);
const start=classic.indexOf('const adminDirtyScopes=');
const end=classic.indexOf('function adminResetDirtyBaselines()',start);
assert(start>=0&&end>start);
vm.runInContext(classic.slice(start,end),context);
const snapshot=()=>vm.runInContext('adminScopeSnapshot("plugins")',context);
const baseline=snapshot();
assert.equal(vm.runInContext('adminIsImmediateControl',context)(sort),true);
assert.equal(vm.runInContext('adminIsImmediateControl',context)(category),true);

sort.value='published';
assert.equal(snapshot(),baseline,'Changing catalog sort may not dirty plugin settings');
category.value='learning';
assert.equal(snapshot(),baseline,'Changing catalog filter may not dirty plugin settings');
upload.value='C:\\fakepath\\fotospass-1.0.0.mupiapp';
assert.equal(snapshot(),baseline,'Selecting a .mupiapp file must not trigger settings save');
themeUpload.value='C:\\fakepath\\theme.mupitheme';
assert.equal(snapshot(),baseline,'Selecting a theme file must not trigger settings save');
haUrl.value='http://192.0.2.1:8123';
assert.equal(snapshot(),baseline,'Independently saved HA setup must not dirty plugin settings');
linksAllowlist.value='https://example.org';
assert.equal(snapshot(),baseline,'Independently saved URL list must not dirty plugin settings');

toggle.checked=true;
assert.notEqual(snapshot(),baseline,'Changing Community Apps enabled must still require saving');
console.log('Catalog sort and category filter do not trigger unsaved-settings state; actual plugin settings still do.');
