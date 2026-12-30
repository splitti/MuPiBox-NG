'use strict';
// Names sent with uploaded photos must be ones the box accepts.
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../static/admin/gallery-upload.js'), 'utf8');
const context = {};
const from = source.indexOf('function galleryUploadPath(');
const to = source.indexOf('async function galleryUploadDecode(');
vm.runInNewContext(source.slice(from, to) + ';this.name=galleryUploadCleanName;this.path=galleryUploadPath;', context);
assert.strictEqual(context.name('IMG_1234.HEIC'), 'IMG_1234');
assert.strictEqual(context.name('Am Meer.foto.jpeg'), 'Am Meer.foto');
assert.strictEqual(context.name('../../etc/passwd'), 'etc passwd');
assert.strictEqual(context.name('.versteckt.png'), 'versteckt');
assert.strictEqual(context.name('  \u0000\n .jpg'), 'Foto');
assert.strictEqual(context.name(''), 'Foto');
assert.strictEqual(context.name('x'.repeat(200) + '.jpg').length, 80);
assert.strictEqual(context.path('Oma & Opa'), '/api/admin/gallery/photos/Oma%20%26%20Opa');
assert.strictEqual(context.path('a/b', 'c?.jpg'), '/api/admin/gallery/photos/a%2Fb/c%3F.jpg');
// The page may not weaken its rule against blob: pictures.
assert.ok(!source.includes('createObjectURL'));
console.log('gallery upload: ok');
