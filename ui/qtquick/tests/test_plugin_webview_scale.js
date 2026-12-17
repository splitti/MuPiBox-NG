'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const app = fs.readFileSync(path.join(__dirname, '../App.qml'), 'utf8');
const qml = fs.readFileSync(path.join(__dirname, '../game/CommunityWebView.qml'), 'utf8');
const page = qml.split('WebEngineView {')[1];
const binding = app.match(/item\.renderScale = Qt\.binding\(function\(\) \{ return ([^\n]+) \}\)/);

assert.ok(binding, 'WebEngine needs a live binding to the canvas scale');

function geometry(uiScale, chromeInset, width = 800, height = 480) {
  const renderScale = vm.runInNewContext(binding[1], { root: { uiScale } });
  const browser = { width, height, chromeInset, renderScale };
  const read = name => {
    const property = page.match(new RegExp('^ +'+ name + ': (.+)$', 'm'));
    assert.ok(property, 'missing WebEngine geometry property ' + name);
    return vm.runInNewContext(property[1], { browser });
  };
  return { y: read('y'), width: read('width'), height: read('height'), scale: read('scale'), zoom: read('zoomFactor') };
}

test('HDMI upscaling increases the raster size while preserving app bounds and CSS viewport', () => {
  const view = geometry(1.25, 72);
  assert.match(page, /transformOrigin: Item\.TopLeft/);
  assert.deepEqual(view, { y: 72, width: 1000, height: 510, scale: 0.8, zoom: 1.25 });
  assert.equal(view.width * view.scale, 800);
  assert.equal(view.height / view.zoom, 408);
});

test('native and smaller surfaces retain the existing rendering path', () => {
  const expected = { y: 72, width: 800, height: 408, scale: 1, zoom: 1 };
  assert.deepEqual(geometry(1, 72), expected);
  assert.deepEqual(geometry(0.75, 72), expected);
});

test('fullscreen portrait uses the whole logical viewport and zoom is bounded', () => {
  assert.deepEqual(geometry(2, 0, 600, 1000), { y: 0, width: 1200, height: 2000, scale: 0.5, zoom: 2 });
  assert.equal(geometry(6, 480).zoom, 5);
  assert.equal(geometry(6, 600).height, 0);
});

test('embedded WebEngine uses an in-scene touch handle and consumes native menus', () => {
  assert.match(page, /touchHandleDelegate:\s*Component\s*\{\s*Rectangle\s*\{/);
  for (const signal of ['onContextMenuRequested', 'onTouchSelectionMenuRequested']) {
    const handler = page.match(new RegExp(signal + ': function\\(request\\) \\{([^}]+)\\}'));
    assert.ok(handler, signal + ' must be handled synchronously');
    const request = { accepted: false };
    vm.runInNewContext(handler[1], { request });
    assert.equal(request.accepted, true);
  }
  assert.match(page, /settings\.localContentCanAccessRemoteUrls: false/);
  assert.match(page, /settings\.fullScreenSupportEnabled: false/);
});
