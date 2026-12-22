// node --test ui/qtquick/tests/test_plugin_theme_background.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const qml = fs.readFileSync(path.join(__dirname, '../game/CommunityWebView.qml'), 'utf8');
const root = fs.readFileSync(path.join(__dirname, '../App.qml'), 'utf8');
const host = fs.readFileSync(path.join(__dirname, '../../../internal/server/plugin_apps_touch.go'), 'utf8');

test('system background does not paint an opaque rectangle over the theme', () => {
  assert.match(qml, /visible:\s*browser\.backgroundMode === "app"/);
  assert.doesNotMatch(qml, /color:\s*browser\.backgroundMode === "app"\s*\?\s*"#101e36"\s*:\s*browser\.hostBackgroundColor/);
  assert.match(qml, /backgroundColor:\s*browser\.backgroundMode === "system"\s*\?\s*"transparent"/);
});
test('root theme image and transparent touch wrapper remain in use', () => {
  assert.ok(root.includes('id: appBackgroundImage'));
  assert.ok(root.includes('item.backgroundMode = root.pluginSetting("background","system")'));
  // The runner page is rendered as a Go template since the escaping fix.
  assert.ok(host.includes('<html lang="de" data-background="{{.Background}}">'));
  assert.ok(host.includes('html[data-background="system"],body[data-background="system"]{background:transparent}'));
  assert.ok(host.includes('iframe{position:relative;width:100%;height:100%;border:0;background:transparent}'));
});

test('native Qt theme and library wallpaper are copied into trusted browser renderer', () => {
  const shell = fs.readFileSync(path.join(__dirname, '../game/CommunityWebView.qml'), 'utf8');
  const backgrounds = fs.readFileSync(path.join(__dirname, '../../../internal/server/splash_designer.go'), 'utf8');
  const runner = fs.readFileSync(path.join(__dirname, '../../../internal/server/plugin_apps.go'), 'utf8');
  assert.match(root,/function pluginWallpaperURL\(\)/);
  assert.match(root,/pluginWallpaperURL\(\)/);
  assert.match(shell,/property string wallpaperURL:/);
  assert.match(shell,/&wallpaper=/);
  assert.match(host,/#theme-wallpaper\{position:absolute/);
  assert.match(host,/img-src 'self'/);
  assert.match(backgrounds,/GET \/api\/background\/theme\/\{name\}/);
  assert.match(runner,/document\.body\.dataset\.background==="system"/);
  assert.match(runner,/backdrop\.style\.backgroundImage=/);
  assert.match(runner,/frame\.dataset\.systemWallpaper=/);
  assert.match(runner,/mupi_wallpaper=/);
  assert.match(runner,/frameAssetURL/);
  const source = runner.match(/const pluginAppRunnerScript = `([\s\S]*?)`\s*const pluginAppBridgeScript/);
  assert.ok(source, 'the browser runner must remain a self-contained valid script');
  assert.doesNotThrow(() => new vm.Script(source[1]));
});


test('the sandbox draws the allowlisted system background inside its own opaque Chromium canvas', () => {
  const assets=fs.readFileSync(path.join(__dirname, '../../../internal/server/plugin_apps.go'), 'utf8');
  assert.match(assets,/pluginWallpaperForFrame\(r\.URL\.Query\(\)\.Get\("mupi_wallpaper"\)\)/);
  assert.match(assets,/data-mupibox-system-wallpaper/);
  assert.match(assets,/html:root\{background-image:/);
  assert.match(assets,/imageSources \+= " " \+ wallpaperSource/);
  assert.match(assets,/touchRequestIsLocal\(r\)/);
  assert.match(assets,/app\.Settings\.Background == "system"/);
  assert.match(assets,/sandbox allow-scripts/);
});
