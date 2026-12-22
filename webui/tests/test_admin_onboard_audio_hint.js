const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const test=require('node:test');

const root=path.join(__dirname,'..','static','admin');
const source=fs.readFileSync(path.join(root,'admin.js'),'utf8');

test('a switched-off headphone jack is explained, a usable one is not mentioned',()=>{
 const code=source.match(/function onboardAudioItems\(status\)\{[\s\S]*?\n\}/)[0];
 const items=vm.runInNewContext(code+';onboardAudioItems',{t:key=>key,statusItem:(title,value)=>title+'='+value});
 assert.equal(items({onboard_audio_off:true}).join(),'onboard_audio_off_title=onboard_audio_off');
 assert.equal(items({onboard_audio_off:false}).length,0);
 assert.equal(items({}).length,0,'older backends do not send the field');
 assert.match(source,/\.\.\.onboardAudioItems\(audioStatus\)/);
});

test('every locale explains it',()=>{
 for(const file of fs.readdirSync(path.join(root,'locales')).filter(name=>name.endsWith('.json'))){
  const texts=JSON.parse(fs.readFileSync(path.join(root,'locales',file),'utf8'));
  for(const key of ['onboard_audio_off_title','onboard_audio_off'])assert.ok(texts[key],file+' '+key);
 }
});
