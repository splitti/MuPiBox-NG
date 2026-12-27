'use strict';
// A Classic backup is described first and only imported after confirmation.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const admin=path.resolve(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(admin,'admin.js'),'utf8');
const start=js.indexOf('function restoredAppsNotes(');
const source=js.slice(start,js.indexOf('\n}\n',js.indexOf('async function restoreBackup('))+2);
assert(start>=0);
async function run(accept,answer){
 const requests=[],questions=[],alerts=[];
 const field=id=>({files:[{name:'classic.zip'}],checked:true,value:id==='restore-scope'?'contents':''});
 const de=JSON.parse(fs.readFileSync(path.join(admin,'locales/de.json'),'utf8'));
 const context={$:field,t:(key,fallback)=>de[key]||fallback,FormData:class{append(){}},showLogin(){},message(){},loadAll(){},busy(){},String,
  // The first question is the general one of every restore.
  window:{confirm:text=>{questions.push(text);return /Classic-Box/.test(text)?accept:true;},alert:text=>alerts.push(text)},
  request:async url=>{requests.push(url);if(answer)return answer;return url.includes('classic_import=true')?{restored:true,contents_only:true}:{classic_preview:true,report:{entries:9,converted:7,skipped:2,categories:3,media_files:41}};}};
 context.confirm=context.window.confirm;
 vm.createContext(context);vm.runInContext(source,context);
 await context.restoreBackup();
 return {requests,alerts,question:questions.find(text=>/Classic-Box/.test(text))};
}
(async()=>{
 const refused=await run(false);
 assert.equal(refused.requests.length,1);
 assert.match(refused.question,/Einträge: 9\n.*: 7\n.*: 2\n.*: 3\n.*: 41\n/);
 assert(!/[{}]/.test(refused.question));
 const accepted=await run(true);
 assert.equal(accepted.requests.length,2);
 assert.match(accepted.requests[1],/classic_import=true$/);
 assert.equal(accepted.alerts.length,0);
 // Parents learn what a restore could not do for them.
 const none={installed:[{id:'a.b',name:'B'}],kept:[],skipped:[],off:[],themes:[{id:'x.y'}],problems:[],home_assistant_token_needed:false};
 assert.equal((await run(true,{restored:true,apps:none})).alerts.length,0);
 const left=(await run(true,{restored:true,apps:{...none,skipped:[{id:'a.n',name:'No$&ten',reason:'store'},{id:'a.f',name:'Neu',reason:'incompatible'}],off:[{id:'a.l',name:'Lampe'}],
  problems:[{id:'a.b',name:'B'},{id:'a.b',name:'B'}],themes:[{id:'x.y',reason:'invalid'}],home_assistant_token_needed:true}})).alerts;
 assert.equal(left.length,1);
 for(const text of [/Nicht installiert: No\$&ten\./,/neuere MuPiBox-Version: Neu\./,/eingerichtet ist: Lampe/,/übernommen: B, x\.y/,/Token neu eingeben/])assert.match(left[0],text);
 const locked=(await run(true,{restored:true,apps:{...none,skipped:[{id:'a.n',name:'N',reason:'password'}]}})).alerts;
 assert.equal(locked.length,1);assert.match(locked[0],/kein Admin-Passwort/);assert(!/installieren/.test(locked[0]));
 for(const name of fs.readdirSync(path.join(admin,'locales')).filter(name=>name.endsWith('.json'))){
  const text=JSON.parse(fs.readFileSync(path.join(admin,'locales',name),'utf8')).classic_restore_preview;
  const all=JSON.parse(fs.readFileSync(path.join(admin,'locales',name),'utf8'));
  for(const key of ['restore_apps_missing','restore_apps_incompatible','restore_apps_setup','restore_apps_partial'])assert(all[key].includes('{apps}'),name+' '+key);
  for(const value of ['entries','converted','skipped','categories','files'])assert(text.includes('{'+value+'}'),name+' '+value);
 }
 console.log('ok - Classic backups are previewed before the import');
})().catch(error=>{console.error(error);process.exit(1);});
