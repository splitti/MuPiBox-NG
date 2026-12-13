'use strict';
const fs = require('node:fs');
const assert = require('node:assert/strict');

const photos = fs.readFileSync(__dirname + '/../KenBurnsPhoto.qml', 'utf8');
const app = fs.readFileSync(__dirname + '/../App.qml', 'utf8');

// Guard the image components themselves, not arbitrary unrelated Image items.
function blockFrom(source, marker) {
  const at = source.indexOf(marker);
  assert(at >= 0, 'missing: ' + marker);
  const imageAt = source.lastIndexOf('Image {', at);
  assert(imageAt >= 0, 'missing Image containing ' + marker);
  let depth = 0;
  for (let i = source.indexOf('{', imageAt); i < source.length; i++) {
    if (source[i] === '{') depth++;
    if (source[i] === '}' && --depth === 0) return source.slice(imageAt, i + 1);
  }
  throw Error('unbalanced Image containing ' + marker);
}
const fullscreen = blockFrom(photos, 'source: slide.imageSource');
const album = blockFrom(app, 'source: root.coverUrl(modelData.cover || "")');

// Mobile photos: image bytes stay untouched, display honors EXIF orientation.
assert.match(fullscreen, /\bautoTransform:\s*true\b/, 'fullscreen must honor EXIF rotation');
assert.match(album, /\bautoTransform:\s*true\b/, 'album tile must honor EXIF rotation');
// Fit in fullscreen. Cropped, theme-matching album tiles are intentional.
assert.match(fullscreen, /\bfillMode:\s*Image\.PreserveAspectFit\b/, 'fullscreen must not crop at base size');
assert.match(album, /\bfillMode:\s*Image\.PreserveAspectCrop\b/, 'album tile should still fill its card');

// Preserve the established buffering and animation behavior, and the option
// to disable the additional portrait zoom completely.
assert.match(photos, /property real initialScale:[^\n]*portraitZoom === "off"\)\s*\?\s*1\.0/);
assert.match(photos, /to:\s*slide\.initialScale\s*\*\s*1\.14/);
assert.match(photos, /onStatusChanged:[\s\S]*?slide\.restartMotion\(\)/);
assert.match(app, /id:\s*galleryScreensaverImage[\s\S]*?portraitZoom:\s*root\.galleryPortraitZoom/);
assert.match(app, /id:\s*galleryImage[\s\S]*?portraitZoom:\s*root\.galleryPortraitZoom/);

console.log('Gallery EXIF orientation, fullscreen fit, album crop and Ken Burns: OK');
