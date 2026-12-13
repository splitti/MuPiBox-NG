'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(root,'terminal-legacy.js'),'utf8');
const css=fs.readFileSync(path.join(root,'terminal.css'),'utf8');
const sw=fs.readFileSync(path.join(root,'sw.js'),'utf8');
for(const name of ['NotoSansMono-Regular.ttf','IBMPlexMono-Regular.ttf']){
 const data=fs.readFileSync(path.join(root,'fonts',name));
 assert(data.length>50000);
 assert(data.subarray(0,4).equals(Buffer.from([0,1,0,0])));
 assert(css.includes(name));
 assert(sw.includes(name));
}
assert(js.includes('fontFamily:selectedFont.family'));
assert(js.includes('document.fonts.load('));
assert(js.includes('document.fonts.check('));
assert(js.includes('ngTerminalAppliedFont=chosen.choice'));
assert(css.includes('font-family:"MuPi Terminal Classic"'));
assert(Number(sw.match(/mupibox-admin-v(\d+)/)?.[1])>=36);
console.log('Bundled shell font selection and PWA cache OK');