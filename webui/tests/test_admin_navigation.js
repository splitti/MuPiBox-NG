'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const dir=path.join(__dirname,'../static/admin/');
const js=fs.readFileSync(dir+'admin.js','utf8');
const html=fs.readFileSync(dir+'index.html','utf8');
const css=fs.readFileSync(dir+'admin.css','utf8');
const ctx={};vm.createContext(ctx);
for(const [start,end] of [
 ['const ADMIN_GROUPS=','function adminGroupForRoute'],
 ['const ADMIN_SUBVIEWS=','let adminNavigationReady=']
]){
 const a=js.indexOf(start),b=js.indexOf(end,a);
 assert(a>=0&&b>a,start+' source missing');
 vm.runInContext(js.slice(a,b),ctx);
}
const groups=vm.runInContext('ADMIN_GROUPS',ctx);
const tabs=vm.runInContext('ADMIN_SUBVIEWS',ctx);
const categories=vm.runInContext('ADMIN_SETTINGS_CATEGORIES',ctx);
assert.equal(groups.content.routes.map(r=>r.view).join(','),'navigation,library-browser,rfid-cards,providers');
assert.equal(tabs.network.tabs[0].label,'netstatus_tab');
assert(tabs.network.tabs.slice(1).every(tab=>tab.inOverview===false),'the status page has no navigation cards');
assert.equal(tabs.system.tabs[0].id,'status');
assert.equal(tabs.maintenance.tabs[0].id,'ui');
assert(categories[0].id==='appearance'&&categories[0].routes[0].join('/')==='box/theme');
assert(categories.every(cat=>cat.routes.every(([view])=>view!=='providers')),'Providers stay in Content');
assert(js.includes("if(view==='box'&&parts[1]==='display')parts[1]='theme'"));
assert(js.includes("if(groupID==='content')"));
assert(js.includes("else if(groupID==='settings')"));
assert(js.includes("function adminSettingsCategoryForRoute"));
const navSource=js.slice(js.indexOf('function renderAdminGroupNav('),js.indexOf('// Every admin page links to its page'));
assert(!navSource.includes("document.createElement('select')"),'No dropdown in navigation');
assert(html.includes('id="boot-analysis-details"'),'Collapsible boot analysis missing');
assert(html.includes('<summary data-i18n="boot_analysis">'),'Boot time must be collapsible');
assert(html.includes('id="system-summary"'),'Detected system settings must remain available');
assert(html.indexOf('id="boot-analysis-details"')>html.indexOf('data-i18n="system_tuning"'));
assert(!html.includes('<fieldset><legend data-i18n="boot_analysis">'),'No extra boot tab');
assert(css.includes('flex-wrap:wrap;justify-content:center'));
assert(css.includes('.admin-subnav{display:none!important}'));
console.log('Admin navigation: Dashboard, Content and Settings routes with categorized subpages OK');
const family=categories.find(c=>c.id==='family');
assert(family.routes.some(([v,tab])=>v==='profiles'&&tab===''),'User profiles must have their own route');
assert(family.routes.some(([v,tab])=>v==='parental'&&tab===''),'Global parental rules remain available');
const profileSection=html.split('<section id="profiles-view"')[1].split('</section>')[0];
assert(profileSection.includes('id="parent-profile-create"'));
assert(profileSection.includes('id="parent-profile-save"'));
assert(profileSection.includes('id="parent-profile-settings" data-admin-no-dirty disabled'));
assert(!profileSection.includes('id="parent-profile-id"'),'No manual technical profile ID');
assert(js.includes("action:'create',id:newLocalProfileID(),name"));
assert(js.includes("action:'rename',id,name"));
assert(js.includes("selected.id===parentProfileData?.active"));
assert(js.includes("if(name==='profiles'){syncProfileAccess();void loadParentProfiles();}"));
