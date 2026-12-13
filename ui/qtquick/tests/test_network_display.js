'use strict';
// Display network status and admin QR on both LAN and WLAN installations.
// Run with: node ui/qtquick/tests/test_network_display.js
const assert = require('node:assert/strict');
const fs = require('node:fs');
const src = fs.readFileSync(__dirname + '/../App.qml', 'utf8');
const stringsSource=fs.readFileSync(__dirname + '/../UiStrings.js','utf8');
const translations=JSON.parse(stringsSource.match(/var strings = (\{[\s\S]*?\});\nfunction text\(/)[1]);


function extract(name) {
    const at = src.indexOf('function ' + name + '(');
    assert(at >= 0, name + ' missing');
    const start = src.indexOf('{', at);
    let depth = 0;
    for (let i = start; i < src.length; ++i) {
        if (src[i] === '{') ++depth;
        if (src[i] === '}' && --depth === 0) return src.slice(at, i + 1);
    }
    throw new Error('Unbalanced function ' + name);
}

function screen(network, wifi, language='de') {
    const root = {
        apiBase: 'http://127.0.0.1:8090',
        boxLanguage: language,
        trUi: key=>translations[key][language]||translations[key].en,
        networkStatus: network || {},
        wifiStatus: wifi || {}
    };
    for (const name of ['activeNetworkIPv4', 'networkConnectionDescription',
                        'adminPageUrl', 'adminQRCodeUrl', 'wifiStatusSpeechText']) {
        root[name] = new Function('root', 'return (' + extract(name) + ')')(root);
    }
    return root;
}

const lan = screen(
    { connected: true, type: 'ethernet', interface: 'eth0', ipv4: '192.168.249.85' },
    { connected: false, ipv4: '' });
assert.equal(lan.activeNetworkIPv4(), '192.168.249.85');
assert.equal(lan.networkConnectionDescription(), 'LAN verbunden (eth0) · IP: 192.168.249.85');
assert.equal(lan.adminPageUrl(), 'http://192.168.249.85:8090/');
assert.equal(lan.adminQRCodeUrl(), 'http://127.0.0.1:8090/api/admin-link-qr?host=192.168.249.85');
assert.equal(lan.wifiStatusSpeechText(), 'LAN verbunden.');

const wifi = screen(
    { connected: true, type: 'wifi', interface: 'wlan0', ipv4: '192.168.249.86' },
    { connected: true, interface: 'wlan0', ipv4: '192.168.249.86', quality_percent: 70 });
assert.equal(wifi.networkConnectionDescription(), 'WLAN verbunden (wlan0) · IP: 192.168.249.86');
assert.equal(wifi.wifiStatusSpeechText(), 'WLAN verbunden, Signalstärke etwa 70 Prozent.');
const wifiEN = screen(
    { connected: true, type: 'wifi', interface: 'wlan0', ipv4: '192.168.249.86' },
    { connected: true, interface: 'wlan0', ipv4: '192.168.249.86', quality_percent: 70 }, 'en');
assert.equal(wifiEN.networkConnectionDescription(), 'WLAN connected (wlan0) · IP: 192.168.249.86');
assert.equal(wifiEN.wifiStatusSpeechText(), 'Wi-Fi connected, signal strength approx. 70 percent.');


const olderBackend = screen(null,
    { connected: true, interface: 'wlan0', ipv4: '192.168.249.87', quality_percent: 40 });
assert.equal(olderBackend.adminPageUrl(), 'http://192.168.249.87:8090/');
assert.equal(olderBackend.networkConnectionDescription(), 'WLAN verbunden (wlan0) · IP: 192.168.249.87');

const offline = screen(null, null);
assert.equal(offline.networkConnectionDescription(), 'Keine aktive Netzwerkverbindung');
assert.equal(offline.adminPageUrl(), '');
assert.equal(offline.adminQRCodeUrl(), '');

assert.match(src, /text: root\.networkConnectionDescription\(\)/);
assert.match(src, /readonly property bool lanActive: root\.networkStatus\.connected/);
assert.match(src, /if \(!root\.samePollPayload\(nextNetworkStatus, networkStatus\)\) networkStatus = nextNetworkStatus/);
console.log('LAN/WLAN network display and QR: OK');

const live = {wifiLiveKnown:false, wifiLiveSSID:"", wifiScannedInterface:"wlan0"};
live.wifiNetworkConnected = new Function("root","return ("+extract("wifiNetworkConnected")+")")(live);
const oldNet={ssid:"Home",interface:"wlan0",connected:true};
const hotspot={ssid:"Demo1 net Wörter",interface:"wlan0",connected:false};
assert.equal(live.wifiNetworkConnected(oldNet),true);
live.wifiLiveKnown=true;
live.wifiLiveSSID=hotspot.ssid;
assert.equal(live.wifiNetworkConnected(oldNet),false);
assert.equal(live.wifiNetworkConnected(hotspot),true);
assert.equal(live.wifiNetworkConnected({...hotspot,interface:"wlan1"}),false);
live.wifiLiveSSID="";
assert.equal(live.wifiNetworkConnected(hotspot),false);
assert.match(src, /wifi\/status\?interface=/);
assert.match(src, /running: root\.wifiPanelVisible\s+onTriggered: root\.refreshWifiAssociation/);
console.log("Live Wi-Fi association: OK");
