'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const root=path.resolve(__dirname,'../..');
const read=file=>fs.readFileSync(path.join(root,file),'utf8');
const html=read('webui/static/admin/index.html');
const ui=read('webui/static/admin/gpio-inventory.js');
const sw=read('webui/static/admin/sw.js');
const scripts=read('webui/webui.go');
for(const id of ['gpio-inventory-section','gpio-pin-table-body','gpio-inventory-refresh','gpio-inventory-warning']){
 assert.ok(html.includes('id="'+id+'"'),id+' missing from Admin UI');
}
assert.match(html,/value="rc522-spi"/);
assert.match(html,/value="pn532-spi"/);
assert.match(html,/value="pn532-gpio-uart"/);
assert.match(ui,/\/api\/admin\/gpio\/inventory/);
assert.doesNotMatch(ui,/(method:\s*['"](?:POST|PUT|DELETE)['"]|\/api\/admin\/hardware\/onoffshim)/);
assert.match(sw,/\/admin\/gpio-inventory\.js/);
assert.match(sw,/\/admin\/gpio-inventory\.css/);
assert.match(scripts,/\/admin\/gpio-inventory\.js/);
assert.match(scripts,/\/admin\/gpio-inventory\.css/);
for(const lang of ['de','en','es','fr','it','nl','sv']){
 const locale=JSON.parse(read('webui/static/admin/locales/'+lang+'.json'));
 for(const key of ['gpio_title','gpio_refresh','gpio_note','rfid_reader_type_rc522','rfid_reader_type_rc522_hint','rfid_reader_type_rc522_short'])
  assert.ok(locale[key],lang+': missing '+key);
}
console.log('RC522 and read-only GPIO inventory Admin checks passed');
