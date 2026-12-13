'use strict';
// Audit E3: the updater's low-storage refusal is shown in the Admin language
// with the measured numbers; other errors pass through unchanged.
const assert=require('node:assert/strict');
const vm=require('node:vm');
const fs=require('node:fs');
const path=require('node:path');
const js=fs.readFileSync(path.resolve(__dirname,'../static/admin/admin.js'),'utf8');
const en=JSON.parse(fs.readFileSync(path.resolve(__dirname,'../static/admin/locales/en.json'),'utf8'));
const context={t:(key,fallback)=>en[key]||fallback};
vm.createContext(context);
const i=js.indexOf('function updateErrorText('),j=js.indexOf('function providerEnabledForContent(',i);
context.alphaUpdateStageLabel=stage=>'stage:'+stage;
assert(i>=0&&j>i);
vm.runInContext(js.slice(i,j),context);
const go='not enough free storage for the update: about 412 MB needed, 97 MB free on /opt/mupibox-release. Free up storage (for example media, recordings or old backups) and try again';
assert.equal(vm.runInContext('updateErrorText('+JSON.stringify(go)+')',context),
 'Not enough free storage for the update: about 412 MB needed, 97 MB free (/opt/mupibox-release). Free up storage (for example media, recordings or old backups) and try again.');
assert.equal(vm.runInContext('updateErrorText("checksum mismatch")',context),'checksum mismatch');
assert.equal(vm.runInContext('updateErrorText(undefined)',context),'');
// After an automatic rollback the Admin says that the previous version runs
// again and data is kept (seen on test-device with an intentionally broken RC).
const rolled=vm.runInContext('updateFailureText('+JSON.stringify({state:'failed',message:'rolled back to 1.0.0-rc.1',target_version:'1.0.0-rc.2',current_version:'1.0.0-rc.1',error:'Get "http://127.0.0.1:8090/api/health": connection refused'})+')',context);
assert.match(rolled,/^The update to 1\.0\.0-rc\.2 failed\. The box automatically switched back to 1\.0\.0-rc\.1; settings, media and RFID cards are kept\. Technical cause: Get /);
const boot=vm.runInContext('updateFailureText('+JSON.stringify({state:'failed',message:'candidate failed boot confirmation and was rolled back',target_version:'1.0.1',current_version:'1.0.0',error:'candidate failed boot confirmation; previous release restored'})+')',context);
assert.match(boot,/switched back to 1\.0\.0;/);
assert.equal(vm.runInContext('updateFailureText({state:"failed",message:"",error:"checksum mismatch"})',context),'Update failed: checksum mismatch');
console.log('ok - update storage and rollback messages localized');
