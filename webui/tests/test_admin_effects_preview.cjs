'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.resolve(__dirname,'../..');
const {resolve,boxDate,simulation}=require('../static/admin/effects-preview.js');
const qml=fs.readFileSync(path.join(root,'ui/qtquick/EffectCalendar.js'),'utf8').replace(/^\.pragma library/m,'');
const context=vm.createContext({Date,Math,isNaN});
vm.runInContext(qml,context);
for(let y=2025;y<=2032;y++)for(let m=0;m<12;m++)for(let d=1;d<=31;d++)for(const h of [0,5,6,12,18,19,23]){
 const date=new Date(y,m,d,h);
 for(const mode of ['off','auto','snow-december','snow','confetti','bubbles','fireflies','leaves','fireworks'])assert.equal(resolve(mode,date),context.resolve(mode,date));
}
assert.equal(resolve('auto',boxDate(new Date('2026-12-30T23:30:00Z'),'Europe/Berlin')),'fireworks');
assert.equal(resolve('auto',boxDate(new Date('2026-07-04T17:30:00Z'),'Europe/Berlin')),'fireflies');
const oct=new Date(2026,9,31,12),dec=new Date(2026,11,25,12),jan=new Date(2027,0,1,12);
for(const [mode,date,seasons,birthdays,want] of [
 ['auto',oct,['ghosts'],[],'ghosts'],['auto',oct,['halloween'],[],'halloween'],
 ['auto',dec,['ghosts','newyear'],[],'off'],['auto',jan,['newyear'],[],'fireworks'],
 ['auto',dec,['christmas','birthday'],['12-25'],'birthday'],['auto',dec,[],[],'off'],
 ['snow',oct,[],[],'snow'],['auto',oct,['ghosts','birthday'],['10-31'],'birthday'],
 ['auto',new Date(2028,1,29),['birthday'],['02-29'],'birthday']
]) {assert.equal(resolve(mode,date,seasons,birthdays),want);assert.equal(context.resolve(mode,date,seasons,birthdays),want)}
const sim=simulation();
for(const mode of ['halloween','ghosts','birthday'])for(const [level,n] of [['low',3],['normal',6],['high',9]]){
 sim.reset(mode,level);assert.equal(sim.particles.length,n);
 for(let i=0;i<500;i++)sim.step(.08);
 assert.equal(sim.particles.length,n);assert(sim.particles.every(p=>Number.isFinite(p.progress)));
}
for(const mode of ['snow','bubbles','leaves','fireflies']){
 for(const [level,n] of [['low',mode==='snow'?24:12],['normal',mode==='snow'?32:18],['high',mode==='snow'?40:24]]){
  sim.reset(mode,level);assert.equal(sim.particles.length,n);
  for(let i=0;i<500;i++)sim.step(.08);
  assert.equal(sim.particles.length,n);
  assert(sim.particles.every(p=>Number.isFinite(p.progress)));
 }
}
for(const mode of ['confetti','fireworks']){
 for(const [level,cap] of [['low',24],['normal',32],['high',40]]){
  sim.reset(mode,level);assert.equal(sim.particles.length,0);
  for(let i=0;i<10;i++)sim.interact(400,200);
  assert(sim.particles.length>0&&sim.particles.length<=cap);
  for(let i=0;i<40;i++)sim.step(.08,false);
  assert.equal(sim.particles.length,0);
 }
}
sim.reset('bubbles','low');sim.demo();assert(sim.particles.some(p=>p.pop>0));sim.step(.2);assert(!sim.particles.some(p=>p.pop>0));
sim.reset('confetti','high');sim.demo();sim.reset('snow','low');assert.equal(sim.particles.length,24);assert(!sim.particles.some(p=>p.age!==undefined));
sim.reset('off','low');assert.equal(sim.particles.length,0);
const src=fs.readFileSync(path.join(root,'webui/static/admin/effects-preview.js'),'utf8');
assert(!/\b(fetch|request)\s*\(/.test(src),'preview never calls API');
assert(src.includes('cancelAnimationFrame')&&src.includes('IntersectionObserver')&&src.includes('visibilitychange'));
console.log('Effects preview: calendar parity, timezone boundaries, all particle modes, caps, pop, exclusivity and no API calls OK');

const html=fs.readFileSync(path.join(root,'webui/static/admin/index.html'),'utf8');
const admin=fs.readFileSync(path.join(root,'webui/static/admin/admin.js'),'utf8');
assert(html.includes('id="effects-preview-mode"')&&!html.includes('<select name="effects_mode">'));
assert(html.includes('data-settings-scope="effects"')&&html.includes('name="effects_birthdays"'));
assert(!admin.slice(admin.indexOf('function fillEffects('),admin.indexOf("field('splash_mode').addEventListener",admin.indexOf('function fillEffects('))).includes('persistSettingsScope'));
for(const shape of ['bat','pumpkin','ghost','gift'])assert.equal(fs.readFileSync(path.join(root,'ui/qtquick/effect-art',shape+'.svg'),'utf8'),fs.readFileSync(path.join(root,'webui/static/admin/effect-art',shape+'.svg'),'utf8'));
