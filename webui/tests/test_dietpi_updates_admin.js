'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const base=path.resolve(__dirname,'../static/admin');
const html=fs.readFileSync(path.join(base,'index.html'),'utf8');
const js=fs.readFileSync(path.join(base,'admin.js'),'utf8');
for(const id of ['dietpi-update-heading','dietpi-update-badge','dietpi-update-check','dietpi-update-install','dietpi-update-state','dietpi-update-details','dietpi-update-log']){
 assert(html.includes('id="'+id+'"'),id+' must be present');
}
assert(html.indexOf('dietpi-version-panel')>html.indexOf('os-package-identities'),'DietPi controls should follow version cards');
assert(html.indexOf('dietpi-version-panel')<html.indexOf('os-package-summary'),'DietPi controls should precede Debian-only APT summary');
assert(js.includes("request('/api/admin/system/dietpi')"),'DietPi status must be independent from APT');
assert(js.includes("request('/api/admin/system/dietpi/start'"),'DietPi updates must use an explicit privileged action');
assert(js.includes('window.confirm(prompt)'),'DietPi installation requires confirmation');
assert(js.includes('dietPiJobBusy'),'APT and DietPi updates must avoid overlapping');
assert(js.includes("setMupiLoading('dietpi',busy&&osPackageVisible()"),'DietPi status polling must drive the branded loading overlay');
assert(js.includes("setMupiLoading('dietpi',osPackageVisible()"),'Clicking DietPi update must show loading immediately');
assert(js.includes("setMupiLoading('dietpi',false)"),'DietPi overlay must be cleared on completion/error and navigation');
assert(js.includes('(active||dietPiJobBusy)?950:6000'),'Poll frequently while DietPi is running');
assert(js.includes("job.step||''"),'Display real worker phase labels');
const updateQML=fs.readFileSync(path.resolve(base,'../../../ui/qtquick/Update.qml'),'utf8');
assert(updateQML.includes('root.mode === "dietpi"'),'Qt maintenance display must have a DietPi mode');
assert(updateQML.includes('file:///var/lib/mupibox-dietpi-updates/status.json'),'Qt maintenance display must follow DietPi worker status');
assert(updateQML.includes('root.progress < 0 && root.state === "running"'),'Use indeterminate progress when DietPi has no trustworthy percentage');
console.log('DietPi Admin update UI and safety wiring checks passed');
