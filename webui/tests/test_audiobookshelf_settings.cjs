const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const element = () => {
  const e = {value: '', checked: false, children: [], placeholder: '',
    append(...c) { this.children.push(...c); }, replaceChildren(...c) { this.children = c; },
    addEventListener() {},
    querySelectorAll() { return this.children.map(l => l.children[0]).filter(i => i.checked); }};
  return e;
};

test('saving keeps the token field empty and sends only chosen libraries', async () => {
  const nodes = {};
  const sent = [];
  const context = {
    $: id => (nodes[id] ||= element()),
    t: (_, fallback) => fallback,
    document: {createElement: element},
    request: async (url, options) => {
      if (url.endsWith('/libraries')) return {libraries: [{id: 'a', name: 'Books'}, {id: 'b', name: 'Other'}]};
      if (url.endsWith('/profiles')) return {profiles: [{id: 'p1', name: 'Kid'}]};
      if (options) sent.push(JSON.parse(options.body));
      return {token_configured: true, config: {server_url: 'https://abs.example', libraries: ['a'], sync: true, sync_profile: 'p1'}};
    },
  };
  vm.createContext(context);
  vm.runInContext(fs.readFileSync(path.join(__dirname, '../static/admin/audiobookshelf-settings.js'), 'utf8'), context);
  await context.loadAbsStream();
  assert.equal(nodes['abs-stream-token'].value, '');
  assert.match(nodes['abs-stream-token'].placeholder, /behalten/);
  assert.equal(nodes['abs-stream-libraries'].children.length, 2);
  await context.saveAbsStream();
  assert.deepEqual(sent[0].libraries, ['a']);
  assert.equal(sent[0].token, '');
  assert.equal(sent[0].sync_profile, 'p1');
});
