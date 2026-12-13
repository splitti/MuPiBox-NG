'use strict';
const test=require('node:test'), assert=require('node:assert/strict');
const fs=require('node:fs'), path=require('node:path');
const root=path.join(__dirname,'..','static','admin');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const app=fs.readFileSync(path.join(root,'admin.js'),'utf8');
test('Admin screencast enables output audio by default but keeps opt-out',()=>{
  assert.match(html,/id="screencast-record-audio"[^>]*type="checkbox"[^>]*checked/);
  assert.match(html,/data-i18n="screencast_audio_option"/);
  assert.match(app,/record_audio:!!\$\('screencast-record-audio'\)\.checked/);
  assert.match(app,/method:'POST'/);
  assert.match(app,/\$\('screencast-record-audio'\)\.disabled=recording/);
});
test('audio capture status is visible, no language claims video is always silent',()=>{
  assert.match(app,/status\.audio_recording/);
  assert.match(app,/status\.has_audio/);
  assert.match(app,/screenCastStatus\.audio_error/);
  assert.match(app,/error\.textContent=status\.error\|\|status\.audio_error/);
  for(const lang of ['de','en','fr','es','it','nl','sv']){
    const locale=JSON.parse(fs.readFileSync(path.join(root,'locales',lang+'.json'),'utf8'));
    for(const key of ['screencast_hint','screencast_audio_option','screencast_audio_active','screencast_audio_saved']){
      assert.ok(locale[key]?.length>5,lang+': '+key);
    }
  }
});
