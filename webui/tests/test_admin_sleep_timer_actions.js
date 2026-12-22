'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.resolve(__dirname,'../static/admin');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
function part(from,to){const a=js.indexOf(from),b=js.indexOf(to,a);assert(a>=0&&b>a,from);return js.slice(a,b)}

// One power-off is shown once, two different timers both, the earliest first.
const ctx=vm.createContext({});
vm.runInContext(part('function runningSleepTimers(','function renderParentalStatus('),ctx);
const timers=(sleep,action,off)=>JSON.stringify(ctx.runningSleepTimers({sleep_timer_remaining_seconds:sleep,sleep_timer_action:action,poweroff_timer_remaining_seconds:off}));
assert.equal(timers(0,'',0),'[]');
assert.equal(timers(1800,undefined,0),'[{"action":"stop","seconds":1800}]');
assert.equal(timers(1800,'poweroff',1801),'[{"action":"poweroff","seconds":1800}]');
assert.equal(timers(3600,'stop',600),'[{"action":"poweroff","seconds":600},{"action":"stop","seconds":3600}]');

// The form offers only what the box supports and sends every setting.
const select=(...values)=>({value:values[0],options:values.map(value=>({value})),get selectedOptions(){return this.options.filter(o=>o.value===this.value)}});
const controls={
 'touch-sleep-enabled':{},'touch-sleep-remember':{},'touch-sleep-fade':{},'touch-sleep-status':{},'touch-sleep-clear':{},'touch-sleep-pin':{value:''},
 'touch-sleep-save':{addEventListener(_,run){this.run=run}},
 'touch-sleep-default-action':select('stop','standby','poweroff'),'parental-sleep-action':select('stop','standby','poweroff'),
};
for(const id of Object.keys(controls))assert(html.includes('id="'+id+'"'),id);
const sent=[];
let state={enabled:true,pin_required:true,default_action:'standby',remember_action:true,fade_out:false,actions:['stop','poweroff']};
const form=vm.createContext({$:id=>controls[id],authState:{protected:true,authenticated:true},t:(_,text)=>text,request:async(url,options)=>{if(options)sent.push(JSON.parse(options.body));return state}});
vm.runInContext(part('async function loadTouchSleepSettings(','async function loadParentalStatus('),form);
(async()=>{
 controls['parental-sleep-action'].value='standby';
 await form.loadTouchSleepSettings();
 const offered=id=>controls[id].options.filter(o=>!o.disabled).map(o=>o.value).join();
 assert.equal(offered('parental-sleep-action'),'stop,poweroff');
 assert.equal(controls['parental-sleep-action'].value,'stop');
 assert.equal(offered('touch-sleep-default-action'),'stop,standby,poweroff'); // the saved default stays visible
 assert.equal(controls['touch-sleep-fade'].checked,false);
 controls['touch-sleep-default-action'].value='poweroff';controls['touch-sleep-fade'].checked=true;
 await controls['touch-sleep-save'].run();
 assert.deepEqual(sent,[{enabled:true,default_action:'poweroff',remember_action:true,fade_out:true}]);
 assert.match(js,/runParentalAction\('sleep_timer',[^\n]*sleep_action:\$\('parental-sleep-action'\)\.value/);
 console.log('Sleep timer actions in Admin OK');
})().catch(error=>{console.error(error);process.exitCode=1});
