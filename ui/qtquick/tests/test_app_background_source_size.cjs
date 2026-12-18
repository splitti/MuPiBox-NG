// The app background may be an uploaded picture of up to 7680x4320 pixels.
// Decoded at full size it takes about 127 MiB in the UI process; it must be
// decoded at the size it is shown, like the cover images.
// This source-level check runs on CI hosts without QtQuick installed.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const app = fs.readFileSync(path.join(__dirname, '..', 'App.qml'), 'utf8');

function block(text, marker) {
  const i = text.indexOf(marker);
  assert.notEqual(i, -1, `missing marker: ${marker}`);
  const start = text.lastIndexOf('Image {', i);
  let depth = 0;
  for (let j = start; j < text.length; j++) {
    if (text[j] === '{') depth++;
    if (text[j] === '}' && --depth === 0) return text.slice(start, j + 1);
  }
  assert.fail(`unterminated block: ${marker}`);
}

test('app background is decoded at its displayed size', () => {
  const image = block(app, 'id: appBackgroundImage');
  assert.match(image, /sourceSize\.width:\s*width\b/);
  assert.match(image, /sourceSize\.height:\s*height\b/);
  // Cropping keeps the aspect ratio when sourceSize limits the decode.
  assert.match(image, /fillMode:\s*Image\.PreserveAspectCrop/);
  assert.match(image, /anchors\.fill:\s*parent/);
});
