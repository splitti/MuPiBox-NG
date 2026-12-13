'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const sidebar=fs.readFileSync(path.join(root,'classic-navigation.js'),'utf8');
const settings=fs.readFileSync(path.join(root,'settings-navigation.js'),'utf8');
for(const name of ['rotary_press_pin','rotary_press_action','rotary_press_pull_mode','rotary_press_debounce_ms']){
 assert(html.includes('name="'+name+'"'),name+' missing from Admin');
 assert(js.includes("field('"+name+"')"),name+' missing from settings round trip');
}
for(const action of ['standby','poweroff','play_pause','next','forward']){
 assert(html.includes('value="'+action+'"'),'rotary action '+action+' missing');
}
assert(sidebar.includes('classic-settings-tts-toggle'),'TTS must have an expandable parent');
assert(sidebar.includes('classic-settings-tts-subtree'),'TTS children must be nested');
assert(settings.includes("group.className='admin-settings-tts-group'"),'settings landing must group TTS too');
assert(!html.includes('dietpi-dashboard-panel'),'DietPi Dashboard panel must be removed');
assert(!js.includes('loadDietPiDashboard'),'DietPi Dashboard code must not remain');
console.log('Rotary SW options, nested TTS, no DietPi Dashboard UI OK');
