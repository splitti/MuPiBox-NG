'use strict';
// Day/night rules for every theme, theme groups and the sources of pictures.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.join(__dirname,'../static/admin');
const source=fs.readFileSync(path.join(root,'theme-packs.js'),'utf8');
const part=(from,to)=>{const start=source.indexOf(from),end=source.indexOf(to,start);assert(start>=0&&end>start,from);return source.slice(start,end)};
const ctx={};vm.createContext(ctx);
vm.runInContext(part('  function themeChoiceGroups(','  function syncSelector(')+part('  const nightKey=','  const themeSelect=')+
  part('  function nightRule(','  let nightThemeID=')+'\nglobalThis.nightKey=nightKey;',ctx);
const plain=value=>JSON.parse(JSON.stringify(value));

const packs=[{id:'classic.farm',night:{from:'18:00',until:'07:00'}},{id:'community.dark',name:'Night world',tokens:{light:false}},{id:'community.forest',night:{from:'20:00',until:'06:00'}}];
const groups=ctx.themeChoiceGroups(packs);
assert.deepEqual(Array.from(groups.paired,p=>p.id),['classic.farm','community.forest']);
assert.deepEqual(Array.from(groups.community,p=>p.id),['community.dark']);
assert.equal(ctx.themeChoiceGroups([]).paired.length,0);

// Built-in themes get a dotted key, which older versions accept as well.
assert.equal(ctx.nightKey('modern-dark'),'builtin.modern-dark');
assert.equal(ctx.nightKey('community.dark'),'community.dark');
// A theme without a night variant changes nothing until a night theme is chosen.
assert.equal(ctx.nightRule('modern-dark',undefined,{}).changes,false);
assert.equal(ctx.nightRule('community.dark',packs[1],{'community.dark':{night_theme:'ocean',mode:'auto',from:'21:00',until:'06:30'}}).changes,true);
assert.equal(ctx.nightRule('modern-dark',undefined,{'builtin.modern-dark':{night_theme:'ocean',from:'21:00'}}).from,'21:00');
assert.equal(ctx.nightRule('classic.farm',packs[0],{}).from,'18:00');
assert.equal(ctx.nightRule('classic.farm',packs[0],{}).changes,true);
// "Same theme" on a theme without a night variant removes the rule.
const rule={mode:'auto',from:'19:00',until:'07:00',duringQuietTime:true,day_theme:'',night_theme:''};
assert.deepEqual(plain(ctx.rulesWith({'builtin.modern-dark':rule,'community.x':rule},'modern-dark',undefined,rule)),{'community.x':rule});
assert.deepEqual(plain(ctx.rulesWith({},'modern-dark',undefined,{...rule,night_theme:'ocean'})),{'builtin.modern-dark':{...rule,night_theme:'ocean'}});
assert.deepEqual(plain(ctx.rulesWith({},'classic.farm',packs[0],{...rule,mode:'day'})),{'classic.farm':{...rule,mode:'day'}});
assert.deepEqual(plain(ctx.rulesWith({'classic.farm':rule},'classic.farm',packs[0],null)),{});
// Which themes still need the one to be removed.
assert.deepEqual(plain(ctx.usersOf('community.dark',{'builtin.modern-dark':{night_theme:'community.dark'},'community.dark':{night_theme:'ocean'},'community.x':{day_theme:'community.dark'}})),['modern-dark','community.x']);

const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const panel=html.slice(html.indexOf('<div id="theme-night-settings"'),html.indexOf('<details id="theme-gallery"'));
assert.doesNotMatch(panel.slice(0,panel.indexOf('>')),/hidden/,'the panel is offered for every theme');
assert(panel.indexOf('id="theme-night-night-theme"')<panel.indexOf('id="theme-night-details"'),'the night theme is the first choice');
assert.match(panel,/<details id="theme-night-custom-combination"[\s\S]*?id="theme-night-day-theme"[\s\S]*?<\/details>/);

// Pictures: checked IDs only, installed package before the network.
const page={window:{},document:{}};vm.createContext(page);
vm.runInContext(fs.readFileSync(path.join(root,'theme-preview.js'),'utf8'),page);
const {sources}=page.window.mupiThemePreview;
assert.deepEqual(plain(sources('ocean','home')),['/admin/theme-previews/ocean-home.webp']);
assert.deepEqual(plain(sources('ocean','night')),[]);
assert.deepEqual(plain(sources('custom','player')),[]);
for(const id of ['../x','community/x','https://x.example','',null])assert.deepEqual(plain(sources(id,'player')),[]);
const installed=sources('community.dark','player',{preview:'assets/preview.jpg'});
assert.equal(installed[0],'/api/themes/community.dark/assets/assets/preview.jpg');
assert.deepEqual(plain(installed.slice(1)),['/api/admin/themes/catalog/community.dark/pictures/player']);
assert.deepEqual(plain(sources('community.dark','home')),['/api/admin/themes/catalog/community.dark/pictures/home'],'the box loads the picture, not the browser');
assert.equal(sources('community.mupi-tagundnacht','night')[0],'/admin/theme-previews/community.mupi-tagundnacht-night.webp');
// Every built-in theme of the list has its pictures in the package.
const options=[...html.slice(html.indexOf('<select name="theme">'),html.indexOf('</select>',html.indexOf('<select name="theme">'))).matchAll(/value="([^"]+)"/g)].map(m=>m[1]).filter(id=>id!=='custom');
assert(options.length>20);
for(const id of options)for(const view of ['home','player'])
  assert(fs.statSync(path.join(root,'theme-previews',`${id}-${view}.webp`)).size>1000,`${id} ${view}`);
// Pictures of apps come from the box only, by number and checksum.
const {appPictures}=page.window.mupiThemePreview;
assert.deepEqual(plain(appPictures({id:'community.game',previews:['0123456789abcdef','fedcba9876543210']})),
 ['/api/admin/community-plugin-catalog/community.game/pictures/1?v=0123456789abcdef','/api/admin/community-plugin-catalog/community.game/pictures/2?v=fedcba9876543210']);
for(const app of [{},{id:'community.game'},{id:'../x',previews:['0123456789abcdef']},{id:'community.game',previews:['https://example.com/x.webp']},{id:'community.game',previews:'0123456789abcdef'}])
 assert.deepEqual(plain(appPictures(app)),[],JSON.stringify(app));
assert(fs.existsSync(path.join(root,'theme-previews/community.mupi-tagundnacht-night.webp')));
console.log('Every theme can have a night theme; pictures and rules are checked.');
