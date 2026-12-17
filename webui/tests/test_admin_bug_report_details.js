'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const {test}=require('node:test');
const vm=require('node:vm');

const admin=path.join(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(admin,'admin.js'),'utf8');
const html=fs.readFileSync(path.join(admin,'index.html'),'utf8');
const start=js.indexOf('function bugReportHardware(');
const end=js.indexOf('// Guided bug reports:',start);
assert(start>=0&&end>start,'Missing bug report details code');
const readerLabel=js.match(/function rfidReaderTypeLabel\(type\)\{[\s\S]*?^\}/m)?.[0];
assert(readerLabel,'Missing RFID type labels');
const feature=readerLabel+'\n'+js.slice(start,end);

function fixture({getStatus=async()=>({}),secure=false,writeText,copy=()=>false}={}){
 const fields={};
 const context=vm.createContext({
  $:id=>fields[id]??={
   value:'',disabled:true,textContent:'',
   focus(){this.focused=true},select(){this.selected=true},
   addEventListener(event,handler){assert.equal(event,'click');this.click=handler}
  },
  t:(key,fallback)=>fallback,
  request:async url=>{
   assert.equal(url,'/api/admin/system/update/status');
   return getStatus();
  },
  authState:{authenticated:true},
  systemStatus:{model:'Raspberry Pi 5 Model B Rev 1.0\0',hostname:'private-box',interfaces:['192.0.2.1']},
  settings:{
   mupihat:{enabled:false,audio_enabled:true,revision:'3.2',selected_battery:'private-label'},
   rfid:{enabled:true,selected_reader_type:'pn532-spi',selected_reader_id:'private-id',selected_reader_name:'private-reader'},
   wifi:{ssid:'private-network'},audio:{device:'private-output'}
  },
  window:{isSecureContext:secure},
  navigator:{clipboard:writeText&&{writeText}},
  document:{execCommand(command){assert.equal(command,'copy');return copy()}}
 });
 vm.runInContext(feature,context);
 return {context,fields};
}

test('diagnostics presents only the two copyable bug report fields',async()=>{
 const panel=html.match(/<fieldset id="diagnostics-fieldset"[\s\S]*?<\/fieldset>/)?.[0];
 for(const type of ['version','hardware']){
  assert.match(panel,new RegExp('<textarea id="diagnostics-report-'+type+'"[^>]* readonly'));
  assert.match(panel,new RegExp('<button id="diagnostics-copy-'+type+'" type="button"'));
 }
 const {context,fields}=fixture({getStatus:async()=>({
  current_version:'1.1.2-test.2',channel:'auto',manifest_source:'https://example.invalid/private-source'
 })});
 await context.loadBugReportDetails();
 assert.equal(fields['diagnostics-report-version'].value,'1.1.2-test.2 · Update-Kanal: auto');
 assert.equal(fields['diagnostics-report-hardware'].value,'Raspberry Pi 5 Model B Rev 1.0, MuPiHAT V3.2, RFID PN532 SPI');
 assert.equal(fields['diagnostics-copy-version'].disabled,false);
 assert.equal(fields['diagnostics-copy-hardware'].disabled,false);
});

test('missing version does not block hardware and unknown settings do not leak',async()=>{
 const {context,fields}=fixture({getStatus:async()=>{throw new Error('unavailable')}});
 context.systemStatus=null;
 context.settings.rfid.selected_reader_type='private-value';
 context.settings.mupihat.revision='private-revision';
 await context.loadBugReportDetails();
 assert.equal(fields['diagnostics-report-hardware'].value,'MuPiHAT, RFID');
 assert.equal(fields['diagnostics-report-version'].value,'');
 assert.equal(fields['diagnostics-copy-version'].disabled,true);
});

test('clipboard supports HTTPS, local HTTP and manual selection on failure',async()=>{
 const inputID='diagnostics-report-hardware',stateID='diagnostics-copy-state';
 const recorded=[];
 const secure=fixture({secure:true,writeText:async text=>recorded.push(text)});
 await secure.context.loadBugReportDetails();
 await secure.context.copyBugReportField(secure.fields[inputID]);
 assert.deepEqual(recorded,[secure.fields[inputID].value]);
 assert.equal(secure.fields[inputID].selected,undefined);

 const http=fixture({copy:()=>true});
 await http.context.loadBugReportDetails();
 await http.context.copyBugReportField(http.fields[inputID]);
 assert.equal(http.fields[inputID].selected,true);
 assert.equal(http.fields[stateID].textContent,'In die Zwischenablage kopiert.');

 const denied=fixture({secure:true,writeText:async()=>{throw new Error('blocked')}});
 await denied.context.loadBugReportDetails();
 await denied.context.copyBugReportField(denied.fields[inputID]);
 assert.equal(denied.fields[inputID].selected,true);
 assert.match(denied.fields[stateID].textContent,/manuell kopiert/);
});
