'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

function element(tag) {
  const e = {tag, children: [], value: '', textContent: '', checked: false, hidden: false, open: false,
    append(...c) { e.children.push(...c) },
    replaceChildren(...c) { e.children = c },
    addEventListener() {}};
  return e;
}
const ids = {}, sent = [];
const context = {
  crypto: require('node:crypto').webcrypto,
  $: id => ids[id] ||= element('div'),
  t: (key, fallback) => fallback || key,
  document: {createElement: element},
  request: async (url, options = {}) => {
    sent.push([url, options.body]);
    if (url.endsWith('/probe')) return {address: '192.168.1.9:80', status: {name: '<b>', mac: 'ab:cd'}};
    return {devices: JSON.parse(options.body || '{"devices":[]}').devices || []};
  },
};
vm.createContext(context);
vm.runInContext(fs.readFileSync(__dirname + '/../static/admin/wled-settings.js', 'utf8'), context);
const all = (e, tag) => e.children.flatMap(c => [...(c.tag === tag ? [c] : []), ...(c.children ? all(c, tag) : [])]);

(async () => {
  context.$('wled-address').value = ' 192.168.1.9 ';
  await context.$('wled-add').onclick();
  const box = context.$('wled-devices');
  assert.equal(all(box, 'legend')[0].textContent, '<b>', 'names are text, never markup');
  const [play] = [all(box, 'select')[2]];
  play.value = 'preset';
  play.onchange();
  await context.$('wled-save').onclick();
  const saved = JSON.parse(sent.at(-1)[1]).devices[0];
  assert.match(saved.id, /^[0-9a-f]{16}$/, 'the ID does not carry the MAC');
  delete saved.id;
  assert.deepEqual(saved, { name: '<b>', address: '192.168.1.9:80', child: false, events: {play: {type: 'preset', preset: 1}}});
  console.log('WLED settings page: OK');
})().catch(e => { console.error(e); process.exit(1) });
