'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

class FakeElement {
  constructor(tag = 'div') {
    this.tagName = tag;
    this.children = [];
    this.attributes = {};
    this.listeners = {};
    this.dataset = {};
    this.style = { setProperty(name, value) { this[name] = value; } };
    this.hidden = false;
    this.textContent = '';
    this.offsetHeight = 160;
  }
  setAttribute(name, value) { this.attributes[name] = String(value); }
  getAttribute(name) { return this.attributes[name]; }
  appendChild(child) { this.children.push(child); return child; }
  append(...children) { this.children.push(...children); }
  replaceChildren(...children) { this.children = [...children]; }
  addEventListener(name, fn) { (this.listeners[name] ||= []).push(fn); }
  click() { for (const fn of this.listeners.click || []) fn(); }
  focus() { this.focused = true; }
  contains(node) { return this === node || this.children.some(child => child.contains(node)); }
  getBoundingClientRect() { return { left: 20, right: 260, bottom: 46 }; }
  set innerHTML(value) {
    this._innerHTML = value;
    if (value.includes('mupi-indicator-value')) this.valueElement = new FakeElement('span');
  }
  get innerHTML() { return this._innerHTML; }
  querySelector(selector) { return selector === '.mupi-indicator-value' ? this.valueElement : null; }
}

const root = new FakeElement('div');
const body = new FakeElement('body');
const language = { value: 'de' };
const events = {};
const document = {
  body,
  hidden: false,
  getElementById(id) { return id === 'mupi-system-indicators' ? root : null; },
  querySelector() { return language; },
  createElement(tag) { return new FakeElement(tag); },
  addEventListener(name, handler) { (events[name] ||= []).push(handler); }
};
let payload = {
  wifi: { visible: true, connected: true, quality_percent: 78, signal_dbm: -57, ssid: 'DemoNet-006D', interface: 'wlan0' },
  battery: { visible: true, available: true, percent: 64, charging: true },
  fan: { visible: true, available: true, duty_percent: 35, measurement: 'pwm_duty', temperature_c: 48.5 }
};
let interval;
const context = {
  document,
  navigator: { language: 'de-DE' },
  window: { innerWidth: 375, innerHeight: 700, addEventListener() {} },
  fetch: async () => ({ ok: true, json: async () => payload }),
  setInterval(fn, delay) { assert.equal(delay, 10000); interval = fn; },
  console
};
vm.createContext(context);
const js = fs.readFileSync(path.join(__dirname, '../static/admin/system-indicators.js'), 'utf8');
vm.runInContext(js, context);
const flush = () => new Promise(resolve => setImmediate(resolve));

(async () => {
  await flush();
  // The WireGuard badge comes first and stays hidden without a VPN.
  const [vpn, wifi, battery, fan] = root.children;
  assert.equal(vpn.hidden, true);
  assert.equal(root.hidden, false);
  assert.equal(wifi.hidden, false);
  assert.equal(wifi.querySelector('.mupi-indicator-value').textContent, '78 %');
  assert.equal(battery.querySelector('.mupi-indicator-value').textContent, '64 %');
  assert.equal(fan.querySelector('.mupi-indicator-value').textContent, '35 %');
  assert.equal(wifi.dataset.level, '4');
  wifi.click();
  const popup = body.children[0];
  assert.equal(popup.hidden, false);
  assert.equal(popup.children.some(row => row.children?.some(c => c.textContent === 'DemoNet-006D')), true);
  for (const fn of events.keydown || []) fn({ key: 'Escape' });
  assert.equal(popup.hidden, true);
  assert.equal(wifi.focused, true);

  payload = {
    wifi: { visible: true, connected: false },
    battery: { visible: true, available: false },
    fan: { visible: false, available: false }
  };
  interval();
  await flush();
  assert.equal(wifi.dataset.tone, 'danger');
  assert.equal(battery.dataset.tone, 'warning');
  assert.equal(fan.hidden, true);
  assert.equal(wifi.querySelector('.mupi-indicator-value').textContent, '!');
  assert.equal(battery.querySelector('.mupi-indicator-value').textContent, '!');
  payload = { wifi: { visible: false }, battery: { visible: false }, fan: { visible: false } };
  interval();
  await flush();
  assert.equal(root.hidden, true);
  console.log('System indicators: polling, WiFi, battery, fan, popover, keyboard and hardware visibility OK.');
})().catch(error => { console.error(error); process.exitCode = 1; });
