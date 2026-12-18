const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

const root = path.join(__dirname, '..');
const read = file => fs.readFileSync(path.join(root,file),'utf8');
const context = vm.createContext({});
vm.runInContext(read('CoverflowMotion.js').replace(/^\s*\.pragma library\s*$/m,''),context);
test('custom coverflow perspective stays symmetric and varies continuously', () => {
  assert.equal(context.tilt(-1,48),48);
  assert.equal(context.tilt(1,48),-48);
  assert.equal(context.tilt(0.5,48),-24);
  assert.equal(Math.abs(context.tilt(0,48)),0);
  assert.equal(context.cardScale(1,0.88),0.88);
  assert.equal(context.cardScale(0.5,0.88),0.94);
  assert.equal(context.cardOpacity(-1,0.82),0.82);
  assert.ok(Math.abs(context.cardOpacity(-0.5,0.82)-0.91)<1e-9);
  assert.equal(context.cardScale(0,0.7),1);
  assert.equal(context.cardOpacity(0,0.55),1);
});
test('both virtualized native coverflow variants use the same theme controls', () => {
  const app=read('App.qml');
  const shared = [
    'spacing: -(height * root.coverflowCardRatio) * root.coverflowOverlap',
    'preferredHighlightBegin: width / 2 - (height * root.coverflowCardRatio) / 2',
    'preferredHighlightEnd: width / 2 + (height * root.coverflowCardRatio) / 2',
    'width: cardH * root.coverflowCardRatio',
    'scale: CoverflowMotion.cardScale(flowDistance, root.coverflowSideScale)',
    'opacity: CoverflowMotion.cardOpacity(flowDistance, root.coverflowSideOpacity)'
  ];
  for (const name of shared) {
    const count = app.split(name).length - 1;
    assert.equal(count,2,name+' must be in category and Spotify browse');
  }
  // Fast scrolling skips the snap animation; otherwise the theme value applies.
  assert.equal((app.match(/highlightMoveDuration: \w+FastScroll\.pressed \? 0 : root\.coverflowSnapMs/g) || []).length, 2,
    'theme snap duration must be in category and Spotify browse');
  assert.ok(app.includes('angle: CoverflowMotion.tilt(coverflowCard.flowDistance, root.coverflowTiltDegrees)'));
  assert.ok(app.includes('angle: CoverflowMotion.tilt(browseCoverflowCard.flowDistance, root.coverflowTiltDegrees)'));
});
test('non-coverflow layout is not changed by coverflow tokens',()=>{
  const app=read('App.qml');
  assert.equal(app.split('width: cardH * 0.8').length-1,2,'normal horizontal layouts must keep their own widths');
  assert.ok(app.includes('spacing: root.largeUI ? root.uiLarge(root.homeCardSpacing + 4) : root.homeCardSpacing'));
  assert.ok(app.includes('radius: root.playerCoverRadiusFactor * root.playerSize(18)'));
});
test('decorations only run behind host-owned touch controls',()=>{
  const app=read('App.qml');
  const decor=read('CommunityThemeDecor.qml');
  assert.ok(app.indexOf('CommunityThemeDecor {') < app.indexOf('id: canvas'));
  assert.ok(decor.includes('enabled: false'));
  assert.ok(decor.includes('model: root.decorations'));
  assert.ok(decor.includes('asynchronous: true'));
});


test('navigation and vertical media lists use host-validated layout tokens',()=>{
  const app=read('App.qml');
  const checks=[
    'spacing: root.navigationBarGap',
    'font.pixelSize: root.navigationTitleSize',
    'radius: root.themeDef.navigationBackRadius !== undefined',
    'spacing: root.mediaListSpacing',
    'height: root.largeUI ? root.uiLarge(root.mediaListRowHeight + 18) : root.mediaListRowHeight',
    'height: root.mediaListRowHeight - 10',
    'font.pixelSize: root.mediaListTitleSize'
  ];
  for (const value of checks) assert.ok(app.includes(value), 'missing '+value);
  assert.equal(app.split('spacing: root.mediaListSpacing').length -1,2);
  assert.ok(app.includes('root.themeIconURL("navigation.back")'));
});

test('transport action icons use one Qt fallback component and approved icon URL',()=>{
  const app=read('App.qml'), icon=read('ThemeActionIcon.qml');
  // Current player layout uses centered +/- text glyphs instead of icons.
  // Keep the 13 themed action icons and avoid overlaying the volume controls.
  assert.equal(app.split('ThemeActionIcon {').length -1,13);
  assert.equal(app.split('customSource: root.themeIconURL("player." + iconKind)').length -1,13);
  assert.equal(app.split('onFallbackRequested: function(ctx,w,h,k,c)').length -1,13);
  assert.ok(app.includes('id: volumeDownTouch') && app.includes('id: volumeUpTouch'));
  assert.ok(app.includes('text: "−"') && app.includes('text: "+"'));
  assert.ok(icon.includes('packagedImage.status === Image.Ready'));
  assert.ok(icon.includes('visible: !packagedImage.visible'));
  assert.ok(icon.includes('enabled: false'));
});

test('bundled fonts work in portable editor-exported themes',()=>{
  const themeDefs=read('ThemeDefs.js');
  assert.ok(themeDefs.includes('customFonts[fontID].font === overrides.font'));
  assert.ok(themeDefs.includes('result.fontFile = customFonts[fontID].file'));
});

test('native visual styles include separate corners, alpha and transport buttons',()=>{
  const qml=read('App.qml');
  assert.ok(qml.includes('root.communityThemeVisuals = data.visuals || ({})'));
  for(const name of ['status.bar','navigation.back','home.card','media.list','media.coverflow','player.cover','player.transport','dialog']){
    assert.ok(qml.includes('root.visualCorner("'+name+'", "topLeft",'),name+' missing top-left');
    assert.ok(qml.includes('root.visualCorner("'+name+'", "bottomRight",'),name+' missing bottom-right');
  }
  assert.equal(qml.split('root.visualFill((transport').length-1,5,'all 5 main transport control fills must be themeable');
  assert.equal(qml.split('root.visualFill((queue').length-1,5,'all 5 queue controls must be themeable');
  assert.ok(qml.includes('root.visualValue("icons", "opacity", 1)'));
});
test('home cards mask real album artwork to asymmetric frame corners',()=>{
  const qml=read('App.qml');
  assert.ok(qml.includes('id: homeCoverAlphaMask'));
  assert.ok(qml.includes('topLeftRadius: homeCard.topLeftRadius'));
  assert.ok(qml.includes('topRightRadius: homeCard.topRightRadius'));
  assert.ok(qml.includes('active: root.homeCardCoverClip && root.storybookCoverMaskAvailable'));
  assert.ok(qml.includes('homeCard.topLeftRadius > 0 || homeCard.topRightRadius > 0'));
  assert.ok(qml.includes('homeCard.bottomRightRadius > homeCard.height - homeCoverBackground.height'));
  assert.ok(qml.includes('height: homeCard.height'));
  assert.ok(qml.includes('root.homeCardCoverFit === "contain"'));
  assert.ok(qml.includes('anchors.margins: root.homeCardCoverInset'));
  assert.ok(qml.includes('bottomRightRadius: parent.bottomRightRadius; bottomLeftRadius: parent.bottomLeftRadius'));
});
