'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const sidebar=fs.readFileSync(path.join(root,'classic-navigation.js'),'utf8');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const css=fs.readFileSync(path.join(root,'classic-navigation.css'),'utf8');
assert(html.includes('classic-navigation.js')&&html.includes('classic-navigation.css'));
assert(html.includes('id="admin-unsaved-dialog"')&&html.includes('id="admin-save-bar"'));
assert(!html.includes('<header class="admin-header">'),'Legacy full-width header must be removed');
assert(html.includes('id="admin-tools"')&&html.includes('id="admin-context-docs"')&&html.includes('id="admin-appearance-toggle"'));
assert.equal((html.match(/name="admin_language"/g)||[]).length,1,'Single admin language selection');
assert.equal((html.match(/id="logout"/g)||[]).length,1,'Single logout control');
assert(html.indexOf('id="logout"')>html.indexOf('id="admin-tools"')&&html.indexOf('id="logout"')<html.indexOf('<form id="settings-form">'),'Logout must be in the fixed tools');
assert(css.includes('.admin-tools #state{display:none!important}'),'SQLite runtime badge must not be visible');
assert(css.includes('.admin-tools .admin-tools-logout[hidden]'),'Hide logout unless authenticated and password-protected');
assert(js.includes("$('logout').hidden=!protectedMode")&&js.includes("$('logout').onclick=logout"));

assert(html.indexOf('name="admin_language"')<html.indexOf('<form id="settings-form">'),'Language selector must live in fixed tools');
assert(sidebar.includes('/admin/assets/mupi-loading-wordmark.png'),'MuPiBox text-logo expected in sidebar');
assert(sidebar.includes("fetch('/api/health',{cache:'no-store'})"), 'Installed NG version must come from the running backend');
assert(sidebar.includes("versionLink.onclick=()=>navigateAdmin('maintenance','updates')"), 'Version link must open Updates with the existing unsaved-settings guard');
assert(sidebar.includes('classicVersionParts(version)')&&sidebar.includes('\\d{12,14}'), 'Long test-build versions must be handled');
assert(css.includes('.classic-version-link')&&css.includes('.classic-version-tag')&&css.includes('.classic-version-build'), 'Warm-gold version badge must have responsive text styling');
assert(css.includes('html[data-admin-appearance="light"] #admin-nav .classic-sidebar .classic-version-link'), 'Version badge must support light appearance');

assert(sidebar.includes("if(id==='settings')return ADMIN_SETTINGS_CATEGORIES"),'All settings belong under Settings');
assert(!sidebar.slice(sidebar.indexOf("if(id==='content')"),sidebar.indexOf("if(id==='settings')")).includes("view:'tts'"),'Content must not show TTS');
assert(sidebar.includes('classic-app-standalone'),'MuPiBox App must have its own main navigation item');

assert(css.includes('@media(min-width:900px)')&&css.includes('#network-view[data-active-subview="wifi"]'));
assert(sidebar.includes('classicSidebarLink(')&&sidebar.includes('classicCollapsedSubgroups'), 'Nested pages must have persistent expand/collapse state');
assert(sidebar.includes("toggle.setAttribute('aria-expanded',String(open))")&&sidebar.includes("toggle.setAttribute('aria-controls',subtree.id)"), 'Nested chevrons must expose expansion state and controlled subtree');
assert(sidebar.includes("subtree.hidden=!open")&&sidebar.includes("classicSidebarLink(routes[++i]"), 'Submenu visibility and links must be controlled independently');
assert(!sidebar.includes("classicIcon('child')"), 'No circled child-arrow markers');
assert(css.includes('.classic-sidebar-subtree')&&css.includes('.classic-sidebar-child::before'), 'Tree guides must be anchored to actual link rows');
assert(css.includes('.classic-sidebar-child::before{content:"";position:absolute;top:50%'), 'Branch horizontal must center on the link, not the outer entry');
assert(css.includes('.classic-sidebar-entry:last-child::after{content:none}'), 'No outer vertical guide beyond final row');
assert(css.includes('.classic-sidebar-entry:last-child > .classic-sidebar-parent > .classic-sidebar-child::after'), 'Wrapped parent group must end the outer guide at its own center');
assert(css.includes('width:1px;height:50%'), 'Final guide height follows link size dynamically');
assert(!css.includes('.classic-sidebar-children{display:flex;flex-direction:column;gap:1px;position:relative;margin:4px 0 9px 19px;padding:0 0 0 8px;border-left:'), 'No full-height parent border');
assert(!css.includes('.classic-sidebar-subtree{display:flex;flex-direction:column;gap:1px;position:relative;margin:0 0 3px 11px;padding:0 0 0 7px;border-left:'), 'No full-height nested border');
assert(!css.includes('border-radius:50%;opacity:.48')&&!css.includes('width:7px;height:2px;border-radius:2px'), 'Navigation links must have no dot or dash markers');
assert(css.includes('[aria-expanded="true"]>svg.classic-chevron'), 'Chevron orientation must match open state');

assert(js.includes("if(typeof adminBeforeRouteChange==='function'&&!adminBeforeRouteChange(hash))return"));
assert(js.includes("if(typeof adminHandleHashChange==='function'&&!adminHandleHashChange(location.hash))return"));
assert(js.includes("if(typeof adminScopeSaved==='function')adminScopeSaved(scope)"));
const context={};vm.createContext(context);
const a=js.indexOf('const ADMIN_GROUPS='),b=js.indexOf('function adminGroupForRoute',a);
assert(a>=0&&b>a);vm.runInContext(js.slice(a,b),context);
const groups=vm.runInContext('ADMIN_GROUPS',context);
assert.equal(groups.hardware.routes.length,9);
assert(!groups.box.routes.some(r=>r.view==='hardware'));
assert(js.includes("return 'settings'"),'All former settings groups now share one parent');
assert(sidebar.includes("for(const id of ['content','settings'])"),'Desktop sidebar only shows Content and Settings');
assert(js.includes("const MOBILE_MENU_GROUPS=['content','settings']"),'Mobile follows the shared navigation');
assert(sidebar.includes("classic-app-standalone"),"MuPiBox App has its own menu row");
assert(sidebar.includes("navigateAdmin('settings',category.id)"),'Settings categories have a dedicated overview');
assert(html.includes('id="parental-parent-app-settings" data-unavailable="1" hidden'),'Parental app must start hidden');
const appStart=html.indexOf('id="app-pairing-settings"');
const parentStart=html.indexOf('id="parental-parent-app-settings"');
const parentalStart=html.indexOf('id="parental-view"');
assert(appStart<parentStart&&parentStart<parentalStart,'Parent app pairing belongs to app page, not parental control page');
assert(js.includes("const available=!!settings?.parental_control?.enabled"),'Parent app requires saved enabled parental control');
assert(js.includes("parentApp.dataset.unavailable=available?'0':'1'"));
assert(js.includes("$('parental-parent-pairing').disabled=!authState.protected||!settings?.parental_control?.enabled"));
assert(js.includes("{id:'app',label:'app_pairing_title'"));
assert(!js.includes("legends:['security','app_pairing_title','system_access_title']"));

for(const view of ['display','audio','power-setup','mupihat','controls','rfid','fan','bluetooth']){
 assert(groups.hardware.routes.some(r=>r.subview===view));
}
const keys=Object.fromEntries(['de','en','es','fr','it','nl','sv'].map(lang=>[lang,Object.keys(JSON.parse(fs.readFileSync(path.join(root,'locales',lang+'.json'))))]));
const de=keys.de.slice().sort().join(',');
for(const [lang,items] of Object.entries(keys))assert.equal(items.slice().sort().join(','),de,'locale parity '+lang);
for(const key of ['admin_dirty_title','admin_dirty_save','admin_dirty_leave','admin_page_outline'])
 assert(keys.de.includes(key),'missing translation '+key);
// Scope state is isolated: saving player must never clear pending audio.
const cutoff=sidebar.indexOf('adminSetupDirtyGuard();');
const ctx={location:{hash:'#box/player'},sessionStorage:{getItem:()=>null},document:{getElementById:()=>null,querySelectorAll:()=>[]},Element:class {},history:{replaceState(){}}};
vm.createContext(ctx);vm.runInContext(sidebar.slice(0,cutoff),ctx);
vm.runInContext('adminDirtyScopes.add("player");adminDirtyScopes.add("audio");adminScopeSaved("player")',ctx);
assert(vm.runInContext('adminDirtyScopes.has("audio")',ctx));
assert(!vm.runInContext('adminDirtyScopes.has("player")',ctx));
// Leaving a page through browser history must not bypass the guard.
let restored='';const dialog={open:false,querySelector:()=>null,showModal(){this.open=true}};
ctx.document.getElementById=id=>id==='admin-unsaved-dialog'?dialog:null;
ctx.history.replaceState=(_a,_b,hash)=>{restored=hash};
assert.equal(vm.runInContext('adminHandleHashChange("#hardware/fan")',ctx),false);
assert.equal(restored,'#box/player');assert(dialog.open);
assert.equal(vm.runInContext('adminPendingHash',ctx),'#hardware/fan');
console.log('Classic sidebar, hardware section, protected route changes, dirty scopes and locales OK');
