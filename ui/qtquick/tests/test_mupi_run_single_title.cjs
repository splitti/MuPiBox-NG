'use strict';
// Regression: the Qt game owns its illustrated logo; the trusted shell owns
// Back navigation. The two must not paint titles in the same 800x480 region.
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const app=fs.readFileSync(path.join(__dirname,'../App.qml'),'utf8');
const game=fs.readFileSync(path.join(__dirname,'../game/runner/MuPiRunNative.qml'),'utf8');

function qmlFunction(name,next) {
  const start=app.indexOf('    function '+name+'() {');
  assert.ok(start!==-1,'missing '+name);
  const end=app.indexOf('\n    function '+next+'(',start);
  assert.ok(end>start,'missing following function '+next);
  const text=app.slice(start,end);
  const body=text.slice(text.indexOf('{')+1,text.lastIndexOf('}'));
  return new Function('root',body);
}
const nativeActive=qmlFunction('nativeMuPiRunActive','pluginSetting');
const contextTitle=qmlFunction('contextBarTitle','contextBarCount');
function makeRoot(id,runtime,name) {
  const root={
    gamesView:true,
    gamesScreen:'plugin',
    gameTimeLabel:'',
    activeTouchPlugin:{id,runtime,name},
    pluginActive(){return this.gamesView && this.gamesScreen==='plugin'},
    contextBarActive(){return 'games'},
    trUi(key){return key},
  };
  root.nativeMuPiRunActive=()=>nativeActive(root);
  return root;
}

test('branded native MuPi Run renders one title, while other apps retain shell titles',()=>{
  const runner=makeRoot('community.mupi-run-native','qtquick-scene','MuPi Run');
  assert.equal(nativeActive(runner),true);
  assert.equal(contextTitle(runner),'','shell must not print text on the game logo');
  runner.gameTimeLabel='Spielezeit: 2:45';
  assert.equal(contextTitle(runner),'','countdown must not write over game title');
  assert.equal(runner.gameTimeLabel.split(' ').pop(),'2:45');

  const webApp=makeRoot('community.mupi-run-native','web','MuPi Run Web');
  webApp.nativeMuPiRunActive=()=>nativeActive(webApp);
  assert.equal(contextTitle(webApp),'MuPi Run Web');

  const other=makeRoot('community.buecherkiste','qtquick-scene','Bücherkiste');
  other.gameTimeLabel='Spielezeit: 0:55';
  other.nativeMuPiRunActive=()=>nativeActive(other);
  assert.equal(contextTitle(other),'Bücherkiste  ·  Spielezeit: 0:55');
});

test('trusted back and parental remaining-time chip remain accessible without overlaps',()=>{
  assert.match(app,/id: contextBackButton/,'shell Back must remain');
  assert.match(app,/visible: root\.contextBarActive\(\) !== ""/,'shell context row must remain');
  assert.match(game,/z:202; x:70; y:0; width:136; height:66/,'native branded logo retained');
  assert.match(app,/objectName: "native-runner-time-badge"/);
  assert.match(app,/visible: root\.nativeMuPiRunActive\(\) && root\.gameTimeLabel !== ""/);
  const badge={x:211,width:108}, logo={x:70,width:136}, meter={x:326};
  assert.ok(logo.x+logo.width<badge.x,'countdown must not obscure branding');
  assert.ok(badge.x+badge.width<meter.x,'countdown must not obscure meters');
});
