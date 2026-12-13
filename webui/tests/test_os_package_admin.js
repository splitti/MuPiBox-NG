'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const save=fs.readFileSync(path.join(root,'persistent-save.js'),'utf8');
const qml=fs.readFileSync(path.resolve(root,'../../../ui/qtquick/Update.qml'),'utf8');
for(const id of ['os-package-panel','os-package-result','os-package-result-title','os-package-count','os-package-full-count','os-package-check','os-package-upgrade','os-package-full-upgrade','os-package-log','os-package-progress']){
 assert(html.includes('id="'+id+'"'),id+' is missing from the Admin page');
}
assert(html.indexOf('maintenance-release-panel')<html.indexOf('os-package-panel'),'MuPiBox release card should precede OS card');
assert(js.includes("setMupiLoading('os-package'"),'OS APT operations need branded Admin loading feedback');
assert(js.includes("osPackageResult(job,plan,valid)"),'OS package result must persist in the Admin screen');
assert(js.includes("os_package_result_current"),'A zero-update check needs a visible success state');
assert(save.includes("route==='maintenance'&&section.dataset.activeSubview==='updates'"),'Updates should not show the unrelated save dock');
assert(qml.includes('root.mode === "os"'),'touch maintenance screen must support package jobs');
assert(qml.includes('file:///var/lib/mupibox-os-updates/status.json'),'touch screen must read OS-specific status');
console.log('MuPiBox OS update UI layout, progress and end-state checks OK');
