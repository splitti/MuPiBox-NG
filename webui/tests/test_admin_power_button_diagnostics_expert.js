'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const dir=path.join(__dirname,'../static/admin');
const html=fs.readFileSync(path.join(dir,'index.html'),'utf8');
const css=fs.readFileSync(path.join(dir,'admin.css'),'utf8');
const js=fs.readFileSync(path.join(dir,'admin.js'),'utf8');
for(const id of ['standby-diagnostics','onoff-shim-open-diagnostics']){
 const tag=html.match(new RegExp('<(?:details|button)\\b[^>]*\\bid="'+id+'"[^>]*>'));
 assert(tag, 'Missing diagnostics control '+id);
 assert(tag[0].includes('data-admin-expert-only="true"'), id+' must be expert-only');
}
assert(css.includes('html:not([data-admin-expert="1"]) [data-admin-expert-only="true"]{display:none!important}'),
  'Expert-only controls must be hidden without JavaScript and not keyboard-accessible');
assert(js.includes("document.documentElement.dataset.adminExpert='1'"), 'Expert mode must mark the root element');
assert(js.includes('delete document.documentElement.dataset.adminExpert'), 'Normal mode must remove the expert state');
assert(js.includes("$('standby-diag-run').onclick=runStandbyDiagnostics"), 'Taster diagnosis must remain usable in expert mode');
console.log('Power-button diagnostics hidden in normal mode, available in expert mode');
