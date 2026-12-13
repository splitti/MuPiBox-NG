// Ensure redundant edition-identification prompts stay out of the admin UI.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');

const root = path.resolve(__dirname, '../static/admin');
const load = (name) => fs.readFileSync(path.join(root, name), 'utf8');

test('redundant NG identification prompts are absent from start, sidebar and about pages', () => {
  const html = load('index.html');
  const sidebar = load('classic-navigation.js');
  assert.doesNotMatch(html, /class="admin-generation-notice"/);
  assert.doesNotMatch(html, /class="admin-generation-about"/);
  assert.doesNotMatch(html, /generation_identify_|classic-vs-ng/);
  assert.match(sidebar, /classic-version-link/);
  assert.match(html, /id="about-product">MuPiBox NG/);
  assert.doesNotMatch(sidebar, /classic-generation-help/);
  assert.doesNotMatch(sidebar, /https:\/\/mupibox\.de\/classic-vs-ng\//);
  assert.doesNotMatch(html, /https:\/\/mupibox\.de\/classic-vs-ng\//);
});

test('obsolete generation-help labels are absent in every admin language', () => {
  for (const language of ['de', 'en', 'es', 'fr', 'it', 'nl', 'sv']) {
    const strings = JSON.parse(load('locales/' + language + '.json'));
    for (const key of [
      'generation_identify_title',
      'generation_identify_hint',
      'generation_identify_link',
      'generation_identify_details',
    ]) {
      assert.equal(Object.hasOwn(strings, key), false, 'Obsolete ' + key + ' in ' + language);
    }
  }
});
