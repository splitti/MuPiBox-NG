'use strict';
// The certificate page: order of the steps, no secret kept or shown, and
// every code of the box has a translation.
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.join(__dirname, '../..');
const read = name => fs.readFileSync(path.join(root, name), 'utf8');
const script = read('webui/static/admin/certificate.js');

function page(protocol) {
  const nodes = {}, listeners = {}, calls = [];
  const element = id => ({ id, value: '', textContent: '', children: [], dataset: {}, events: {},
    append(...n) { this.children.push(...n); }, replaceChildren(...n) { this.children = n; },
    addEventListener(name, fn) { this.events[name] = fn; } });
  const node = id => nodes[id] || (nodes[id] = element(id));
  const labels = ['username', 'password', 'totp_secret', 'token'].map(credential => ({ dataset: { credential } }));
  node('certificate-panel').querySelectorAll = () => labels;
  const answer = { available: true, configured: false };
  vm.runInNewContext(script, {
    document: { hidden: false, createElement: element, getElementById: node, querySelector: () => ({ hidden: true }), addEventListener: (name, fn) => { listeners[name] = fn; } },
    window: { addEventListener() {} }, location: { protocol, hostname: 'mupibox.local', href: protocol + '//mupibox.local/admin/#network/certificate' },
    URL, confirm: () => true, setInterval: () => 1, clearInterval() {}, t: (_, fallback) => fallback,
    request: async (url, options) => { calls.push([options?.method || 'GET', url, options?.body]); return { ...answer }; },
  });
  return { $: id => node('certificate-' + id), labels, answer, calls,
    route: subview => listeners['mupibox-admin-route']({ detail: { view: 'network', subview } }) };
}
const tick = () => new Promise(resolve => setImmediate(resolve));

(async () => {
  const plain = page('http:');
  plain.route('certificate');
  await tick();
  assert.strictEqual(plain.$('secure-hint').hidden, false);
  assert.ok(plain.$('https-link').href.startsWith('https://mupibox.local:8444/admin/'));
  for (const id of ['save', 'test', 'enable', 'remove', 'token']) assert.strictEqual(plain.$(id).disabled, true, id);

  const { $, labels, answer, calls, route } = page('https:');
  route('certificate');
  await tick();
  assert.strictEqual($('save').disabled, false);
  assert.strictEqual($('test').disabled, true, 'nothing saved yet');
  assert.strictEqual($('enable').disabled, true);
  const visible = () => labels.filter(l => !l.hidden).map(l => l.dataset.credential).join(' ');
  assert.strictEqual(visible(), 'token');
  $('provider').value = 'inwx';
  $('provider').events.input();
  assert.strictEqual(visible(), 'username password totp_secret');
  assert.strictEqual($('delegate').hidden, true);

  $('fqdn').value = 'mupibox.example.org'; $('username').value = 'box'; $('password').value = 'geheim'; $('terms').checked = true;
  $('delegate-zone').value = 'left.over.example';
  Object.assign(answer, { configured: true, fqdn: 'mupibox.example.org', provider: 'inwx', terms_accepted: true, stored_credentials: ['password', 'username'] });
  await $('save').onclick();
  assert.deepStrictEqual(JSON.parse(calls.at(-1)[2]), { fqdn: 'mupibox.example.org', provider: 'inwx', delegate_zone: '', terms_accepted: true, credentials: { username: 'box', password: 'geheim' } });
  assert.strictEqual($('password').value, '', 'the secret stays in the page');
  assert.ok($('password').placeholder);
  assert.strictEqual($('totp_secret').placeholder, '');
  assert.strictEqual($('test').disabled, false);
  assert.strictEqual($('enable').disabled, true, 'enabled without a test');

  // A change that is not saved must not be tested or put to use, and the
  // regular refresh must not overwrite it.
  answer.tested = true;
  await $('refresh').onclick();
  assert.strictEqual($('enable').disabled, false);
  $('fqdn').value = 'other.example.org'; $('fqdn').events.input();
  assert.strictEqual($('test').disabled && $('enable').disabled, true);
  await $('refresh').onclick();
  assert.strictEqual($('fqdn').value, 'other.example.org');
  await $('save').onclick();

  await $('enable').onclick();
  assert.deepStrictEqual(calls.at(-1), ['POST', '/api/admin/system/certificate/enabled', '{"enabled":true}']);
  Object.assign(answer, { enabled: true, tested: false, live: { fqdn: 'mupibox.example.org', not_after: 1800000000, issuer: 'Test' }, issue: { ok: false, at: 1700000000, code: 'provider' } });
  await $('refresh').onclick();
  assert.strictEqual($('open-link').href, 'https://mupibox.example.org:8444/admin/');
  assert.strictEqual($('enable').disabled, false, 'switching off must always be possible');
  await $('enable').onclick();
  assert.strictEqual(calls.at(-1)[2], '{"enabled":false}');
  answer.running = true;
  await $('refresh').onclick();
  for (const id of ['save', 'test', 'enable', 'remove', 'fqdn']) assert.strictEqual($(id).disabled, true, id);
  $('password').value = 'typed';
  route('wifi');
  assert.strictEqual($('password').value, '', 'secret kept after leaving');

  const de = JSON.parse(read('webui/static/admin/locales/de.json'));
  const need = new Set();
  for (const m of read('cmd/mupibox-acme/provider.go').matchAll(/code[A-Z]\w*\s*= "(\w+)"/g)) need.add('code_' + m[1]);
  for (const name of ['settings.go', 'controller.go']) for (const m of read('internal/certificate/' + name).matchAll(/fault\("(\w+)"\)/g)) need.add('error_' + m[1]);
  for (const m of script.matchAll(/return '(\w+)'|\?'(\w+)':'(\w+)'/g)) for (const s of m.slice(1)) if (s) need.add('state_' + s);
  for (const m of script.matchAll(/tr\('(\w+)'/g)) if (!m[1].endsWith('_')) need.add(m[1]);
  for (const m of read('internal/certificate/settings.go').matchAll(/\{ID: "(\w+)", Required: \[\]string\{([^}]*)\}(?:, Optional: \[\]string\{([^}]*)\})?/g)) {
    need.add('provider_' + m[1]);
    const names = [m[2], m[3]].filter(Boolean).join(', ').replaceAll('"', "'").replaceAll(' ', '');
    assert.ok(script.includes(`${m[1]}:[${names}]`), 'fields of ' + m[1]);
    assert.ok(read('webui/static/admin/index.html').includes(`<option value="${m[1]}">`), m[1]);
  }
  assert.ok(need.size > 45, String(need.size));
  for (const key of need) assert.ok(de['certificate_' + key], 'missing text: ' + key);
  console.log('admin certificate: ok');
})().catch(error => { console.error(error); process.exit(1); });
