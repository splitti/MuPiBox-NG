const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const themeFile = path.join(__dirname,'../ThemeDefs.js');
const script = fs.readFileSync(themeFile,'utf8').replace(/^\s*\.pragma library\s*$/m,'');
const context = vm.createContext({});
vm.runInContext(script,context);
test('community theme tokens inherit bundled theme and override player fields',() => {
  const base = context.resolve('modern-dark',{});
  const theme = context.resolveCommunity('modern-dark',
    {bg:'#123456',accent:'#00CCFF',progressFill:'#112233',statusShape:'floating'},
    {background:'http://127.0.0.1:8090/api/themes/community.test-theme/assets/assets/home.webp'}
  );
  assert.equal(theme.bg,'#123456');
  assert.equal(theme.status,base.status);
  assert.equal(theme.statusShape,'floating');
  assert.equal(theme.backgroundImage.includes('/api/themes/'),true);
  const player = context.playerStyle(theme);
  assert.equal(player.progressFill,'#112233');
  assert.equal(base.bg,'#0B0D11','bundled preset must remain unmodified');
});
test('theme geometry overrides are inherited without mutating built-in themes',() => {
  const base=context.resolve('pulse',{});
  const custom=context.resolveCommunity('pulse',{
    coverflowTiltDegrees:48,
    coverflowSideScale:0.88,
    homeCardSpacing:19,
    playerCoverRadius:1.8
  },{});
  assert.equal(custom.coverflowTiltDegrees,48);
  assert.equal(custom.coverflowSideScale,0.88);
  assert.equal(custom.homeCardSpacing,19);
  assert.equal(custom.playerCoverRadius,1.8);
  assert.equal(base.coverflowTiltDegrees,undefined);
});
test('invalid or unavailable base is safe',() => {
  assert.equal(context.resolveCommunity('does-not-exist',{},{}).bg,context.resolve('modern-dark',{}).bg);
});
test('per-color alpha uses Qt #AARRGGBB order and preserves inherited palette',()=>{
  const theme=context.resolveCommunity('modern-dark',
    {card:'#102030',font:'Sniglet'},
    {},{card:0.5,accent:0,text:1,bg:0.25,doesNotExist:0.4});
  assert.equal(theme.card,'#80102030');
  assert.equal(theme.accent,'#00F59ACA');
  assert.equal(theme.text,'#FFF7F7FA');
  assert.equal(theme.bg,'#400B0D11');
  assert.equal(theme.fontFile,'assets/fonts/Sniglet-Regular.ttf');
  assert.equal(theme.doesNotExist,undefined);
  assert.equal(context.resolve('modern-dark',{}).card,'#141820');
});
test('malformed alpha values cannot affect the native theme resolver',()=>{
  const theme=context.resolveCommunity('modern-dark',
    {card:'#334455'}, {}, {card:2,bg:-1,accent:NaN,text:'0.5'});
  assert.equal(theme.card,'#334455');
  assert.equal(theme.bg,'#0B0D11');
  assert.equal(theme.accent,'#F59ACA');
});
test('MuPi Kids opts into shape-aware home cover clipping',()=>{
  const kids=context.resolve('mupi-kids',{});
  assert.equal(kids.statusShape,'floating');
  assert.ok(kids.radius>0);
  assert.equal(kids.homeCardCoverClip,true);
  assert.equal(context.resolve('modern-dark',{}).homeCardCoverClip,undefined);
});
test('community home covers default to correct shape masking and carry valid controls',()=>{
  const theme=context.resolveCommunity('modern-dark',{bg:'#000000'},{});
  assert.equal(theme.homeCardCoverClip,true);
  assert.equal(theme.homeCardCoverFit,undefined);
  const imported=context.resolveCommunity('modern-dark',{
    homeCardCoverClip:false,homeCardCoverFit:'contain',homeCardCoverInset:12
  },{});
  assert.equal(imported.homeCardCoverClip,false);
  assert.equal(imported.homeCardCoverFit,'contain');
  assert.equal(imported.homeCardCoverInset,12);
  assert.equal(context.resolve('modern-dark',{}).homeCardCoverClip,undefined);
});
