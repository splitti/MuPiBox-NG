'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');

const browser=fs.readFileSync(path.resolve(__dirname,'../static/library/browser.js'),'utf8');
const css=fs.readFileSync(path.resolve(__dirname,'../static/library/browser.css'),'utf8');

assert.match(browser,/this\.manager=this\.admin\?this\.createManagerDialog\(\):null/,'manager only created in Admin');
assert.match(browser,/this\.admin&&provider==='local-library'/,'local folders only');
assert.match(browser,/mupi-library-more-options/,'ellipsis menu available');
assert.match(browser,/Library\.prototype\.renderManagedPath/,'folder navigation exists');
assert.match(browser,/\/api\/admin\/library\/local-files\?path=/,'all filesystem operations use authenticated Admin API');
assert.match(browser,/disabled=!!entry\.protected/,'NAS-synced entries cannot be deleted via UI');
assert.match(browser,/method:'DELETE'.*confirm:'DELETE'/s,'permanent delete requires explicit confirmation');
assert.match(css,/mupi-library-manager-dialog/,'responsive manager dialog styled');
assert.match(css,/@media\(max-width:560px\)/,'phone layout supported');
console.log('Local library manager: Admin-only menu, nested files, NAS safety and dialog OK');
