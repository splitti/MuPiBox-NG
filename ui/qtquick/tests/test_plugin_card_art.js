// node --test ui/qtquick/tests/test_plugin_card_art.js
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const qml = fs.readFileSync(path.join(__dirname, '../App.qml'), 'utf8');
const server = fs.readFileSync(path.join(__dirname, '../../../internal/server/plugin_apps_touch.go'), 'utf8');
const categories = ['creative', 'learning', 'tools', 'other'];
test('all community category covers are shipped as raster JPEG files', () => {
  for (const category of categories) {
    const basename = 'community-' + category + '-cover.jpg';
    const file = path.join(__dirname, '../../../webui/static', basename);
    assert.ok(fs.existsSync(file), 'missing artwork for '+category);
    const jpeg=fs.readFileSync(file);
    assert.ok(jpeg.length > 3000, 'tiny/corrupt cover for '+category);
    assert.equal(jpeg[0],0xff);
    assert.equal(jpeg[1],0xd8);
    assert.ok(qml.includes('/'+basename),'not configured for '+category);
  }
});
test('plugin cards prefer raster manifest cover, then raster icon', () => {
  assert.ok(qml.includes('app.cover || ""'));
  assert.ok(qml.includes('png|jpe?g|webp'));
  assert.ok(qml.includes('plugin_category:category'));
  assert.ok(qml.includes('mediaData.kind === "plugin-app"'));
  assert.ok(server.includes('"cover": app.Cover'));
});
test('admin explains CSS background vs touch tile cover', () => {
  const admin=fs.readFileSync(path.join(__dirname,'../../../webui/static/admin/plugin-apps.js'),'utf8');
  assert.ok(admin.includes('assets/background.jpg'));
  assert.ok(admin.includes('manifest.cover'));
});

test('games appear as individual theme-compatible cards, never text launch pills', () => {
  const menu=fs.readFileSync(path.join(__dirname, '../game/GamesMenu.qml'), 'utf8');
  const tile=fs.readFileSync(path.join(__dirname, '../game/CommunityGameTile.qml'), 'utf8');
  const webview=fs.readFileSync(path.join(__dirname, '../game/CommunityWebView.qml'), 'utf8');
  assert.ok(menu.includes('CommunityGameTile {'));
  assert.ok(menu.includes('ListView {'));
  assert.ok(menu.includes('GamesCoverflowModel.buildCards('));
  assert.ok(!menu.includes('community-games-direct-launch'));
  assert.ok(tile.includes('app.cover || ""'));
  assert.ok(tile.includes('/api/plugin-apps/assets/'));
  assert.ok(tile.includes('Image.PreserveAspectFit'));
  assert.ok(tile.includes('Image.PreserveAspectCrop')); // subtle background bleed
  assert.ok(qml.includes('root.pluginSetting("background", "system") === "system"'));
  assert.ok(qml.includes('? "transparent" : root.backgroundColor'));
  assert.ok(qml.includes('visible: statusBar.visible &&'));
  assert.ok(webview.includes('visible: browser.backgroundMode === "app"'));
  assert.ok(webview.includes('backgroundColor: browser.backgroundMode === "system" ? "transparent"'));
});
