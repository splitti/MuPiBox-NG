'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const {test} = require('node:test');

const root = path.resolve(__dirname, '../static/admin');
const source = fs.readFileSync(path.join(root, 'donations.js'), 'utf8');
const legacyKey = 'mupibox-ng-admin-donation-last-shown-v1';
const november = Date.UTC(2026, 10, 15, 12);
const december = Date.UTC(2026, 11, 1, 12);
const tick = () => new Promise(resolve => setImmediate(resolve));

// The notice schedule is persisted by the API per box and per calendar month.
// The old browser-only seven-day schedule must not be reintroduced by tests.
function harness({state = {donation_popup_enabled: true, last_donation_month: ''},
                  storage = new Map(), now = november, failGet = false} = {}) {
 const handlers = {};
 const requests = [];
 const links = Array.from({length: 2}, () => ({addEventListener(name, fn){this[name] = fn;}}));
 const buttons = {};
 const dialog = {
  open: false, shows: 0,
  addEventListener(name, fn){this[name] = fn;},
  showModal(){this.open = true; this.shows++;},
  close(){this.open = false;}
 };
 for (const id of ['admin-donation-dismiss', 'admin-donation-close']) {
  buttons[id] = {addEventListener(name, fn){this[name] = fn;}};
 }
 const footer = {hidden: true};
 const main = {hidden: true};
 const document = {
  getElementById(id) {
   return ({
    'admin-donation-dialog': dialog,
    'admin-donation-footer': footer,
    'admin-main': main,
    ...buttons
   })[id] || null;
  },
  querySelectorAll(){return links;},
  querySelector(){return dialog.open ? dialog : null;},
  addEventListener(name, fn){handlers[name] = fn;}
 };
 const localStorage = {
  getItem(key){return storage.get(key) || null;},
  setItem(key, value){storage.set(key, value);}
 };
 class FakeDate extends Date {
  constructor(...args){super(...(args.length ? args : [now]));}
  static now(){return now;}
 }
 const month = () => new FakeDate().toISOString().slice(0, 7);
 const fetch = async (url, init) => {
  requests.push({url, method: init.method});
  if (url === '/api/admin/telemetry' && init.method === 'GET') {
   if (failGet) return {ok: false, status: 503};
   return {ok: true, json: async () => ({...state})};
  }
  if (url === '/api/admin/telemetry/donation-shown' && init.method === 'POST') {
   state.last_donation_month = month();
   return {ok: true, json: async () => ({last_donation_month: state.last_donation_month})};
  }
  throw new Error('unexpected request: ' + init.method + ' ' + url);
 };
 const module = {exports: {}};
 vm.runInNewContext(source, {
  document, localStorage, sessionStorage: localStorage, Date: FakeDate, fetch, module
 });
 return {state, dialog, footer, main, handlers, links, buttons, exports: module.exports, requests};
}

test('popup only after the authenticated Admin is visible; footer and dismissal remain functional', async () => {
 const ui = harness();
 ui.handlers['mupibox-admin-ready']();
 await tick();
 assert.equal(ui.dialog.shows, 0);
 assert.equal(ui.footer.hidden, false); // Footer can be used while popup is deferred.
 ui.main.hidden = false;
 ui.handlers['mupibox-admin-ready']();
 await tick();
 assert.equal(ui.dialog.shows, 1);
 assert.equal(ui.state.last_donation_month, '2026-11');
 assert.equal(ui.links[0].href, 'https://mupibox.de/spenden/');
 assert.equal(ui.links[0].rel, 'noopener noreferrer');
 ui.links[1].click();
 assert.equal(ui.dialog.open, false);
 ui.handlers['mupibox-admin-ready']();
 await tick();
 assert.equal(ui.dialog.shows, 1);
 ui.buttons['admin-donation-dismiss'].click();
 ui.handlers['mupibox-admin-logout']();
 assert.equal(ui.footer.hidden, true);
});

test('popup appears at most once per calendar month, even across browser reloads', async () => {
 const state = {donation_popup_enabled: true, last_donation_month: ''};
 const showAt = async now => {
  const ui = harness({state, now});
  ui.main.hidden = false;
  ui.handlers['mupibox-admin-ready']();
  await tick();
  return ui.dialog.shows;
 };
 assert.equal(await showAt(november), 1);
 assert.equal(await showAt(november + 14 * 24 * 3600000), 0);
 assert.equal(await showAt(december), 1);
 assert.equal(await showAt(december + 29 * 24 * 3600000), 0);
});

test('disabled popup stays off; an explicit settings change can enable it', async () => {
 const state = {donation_popup_enabled: false, last_donation_month: ''};
 const ui = harness({state});
 ui.main.hidden = false;
 ui.handlers['mupibox-admin-ready']();
 await tick();
 assert.equal(ui.dialog.shows, 0);
 state.donation_popup_enabled = true;
 ui.handlers['mupibox-notice-settings-changed']({detail: {donation_popup_enabled: true}});
 await tick();
 assert.equal(ui.dialog.shows, 1);
 ui.handlers['mupibox-notice-settings-changed']({detail: {donation_popup_enabled: false}});
 assert.equal(ui.dialog.open, false);
});

test('eligibility respects calendar months, valid format and explicit opt-out', () => {
 const {exports: {donationDue}} = harness();
 assert.equal(donationDue({donation_popup_enabled: true, last_donation_month: '2026-10'}, '2026-11'), true);
 assert.equal(donationDue({donation_popup_enabled: true, last_donation_month: '2026-11'}, '2026-11'), false);
 assert.equal(donationDue({donation_popup_enabled: false, last_donation_month: ''}, '2026-11'), false);
 assert.equal(donationDue({donation_popup_enabled: true, last_donation_month: ''}, 'invalid'), false);
 assert.equal(donationDue({donation_popup_enabled: true, last_donation_month: ''}, '2026-13'), false);
});

test('legacy browser marker from the current month avoids duplicate prompt', async () => {
 const storage = new Map([[legacyKey, String(november)]]);
 const state = {donation_popup_enabled: true, last_donation_month: ''};
 const ui = harness({state, storage});
 ui.main.hidden = false;
 ui.handlers['mupibox-admin-ready']();
 await tick();
 assert.equal(ui.dialog.shows, 0);
 assert.equal(state.last_donation_month, '2026-11');
 assert.ok(ui.requests.some(request => request.url.endsWith('/donation-shown')));
});

test('unavailable API must not show a donation popup', async () => {
 const ui = harness({failGet: true});
 ui.main.hidden = false;
 ui.handlers['mupibox-admin-ready']();
 await tick();
 assert.equal(ui.dialog.shows, 0);
 assert.equal(ui.footer.hidden, false);
});

test('all seven admin locales translate the footer and dialog', () => {
 const html = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
 assert.match(html, /id="admin-donation-dialog"/);
 assert.match(html, /id="admin-donation-footer"/);
 assert.match(html, /src="\/admin\/donations\.js"/);
 for (const lang of ['de','en','es','fr','it','nl','sv']) {
  const data = JSON.parse(fs.readFileSync(path.join(root, 'locales', lang+'.json'), 'utf8'));
  for (const key of ['donation_title','donation_message','donation_footer','donation_action',
                     'donation_later','donation_close','donation_frequency']) {
   assert.ok(data[key]?.trim(), lang + ': ' + key);
  }
 }
});
