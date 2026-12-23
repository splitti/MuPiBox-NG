'use strict';
// Full-screen image uploads that the box rejects for memory reasons show a
// translated message with the numbers instead of the raw English error.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.resolve(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const a=js.indexOf('function t(key,'),b=js.indexOf('async function setLocale(',a);
assert(a>=0&&b>a,'t() and imageUploadErrorMessage() not found');
const de=JSON.parse(fs.readFileSync(path.join(root,'locales','de.json'),'utf8'));
const ctx={translations:de};vm.createContext(ctx);
vm.runInContext(js.slice(a,b),ctx);

const rejected=Object.assign(new Error('image is too large for this box'),{
 code:'image_too_large_for_memory',
 data:{width:7680,height:4320,needed_mb:507,available_mb:256},
});
const text=ctx.imageUploadErrorMessage(rejected);
assert.match(text,/7680×4320/);
assert.match(text,/507 MB/);
assert.match(text,/256 MB/);
assert.doesNotMatch(text,/\{[a-z]+\}/,'all placeholders replaced');
assert.equal(ctx.imageUploadErrorMessage(new Error('splash must be JPEG or PNG')),'splash must be JPEG or PNG');

// request() hands the response body to the handlers.
assert.match(js,/error\.code=data\.code\|\|'';error\.status=r\.status;error\.data=data;throw error/);
// Every full-screen upload uses it.
for(const fn of ['uploadSplash','uploadAppBackground','uploadSplashDesignerBackground']){
 const start=js.indexOf('async function '+fn+'(');
 const end=js.indexOf('\nasync function ',start+1);
 assert(start>=0&&end>start,fn+' not found');
 assert.match(js.slice(start,end),/message\(imageUploadErrorMessage\(error\),true\)/,fn+' must translate the memory rejection');
}
for(const lang of ['de','en','es','fr','it','nl','sv']){
 const t=JSON.parse(fs.readFileSync(path.join(root,'locales',lang+'.json'),'utf8'));
 for(const placeholder of ['{width}','{height}','{needed}','{available}'])
  assert(t.image_too_large_for_memory?.includes(placeholder),lang+' misses '+placeholder);
}
console.log('image upload memory rejection is translated');
