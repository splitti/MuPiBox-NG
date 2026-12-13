'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const web=path.join(__dirname,'../static/admin');
test('Community Security is a navigable independent control, never a settings dirty scope',()=>{
 const html=fs.readFileSync(path.join(web,'index.html'),'utf8');
 const admin=fs.readFileSync(path.join(web,'admin.js'),'utf8');
 const app=fs.readFileSync(path.join(web,'app-security.js'),'utf8');
 assert.match(html,/id="community-security-settings" data-admin-no-dirty/);
 assert.match(html,/src="\/admin\/app-security\.js"/);
 assert.match(admin,/legends:\['security','system_access_title','community_security_title'\]/);
 assert.match(app,/\/api\/admin\/plugin-apps\/security/);
 assert.match(app,/\/api\/admin\/plugin-apps\/qt-consent/);
 assert.match(app,/urlFor\(app\.id,'permissions'\)/);
 assert.doesNotMatch(app, /\.innerHTML\s*=/);
});
test('community security locale keys are shipped in all supported languages',()=>{
 for(const locale of ['de','en','es','fr','it','nl','sv']){
  const config=JSON.parse(fs.readFileSync(path.join(web,'locales',locale+'.json'),'utf8'));
  for(const key of ['community_security_title','community_security_hint','community_security_refresh'])
   assert.ok(config[key],locale+': '+key);
 }
});
