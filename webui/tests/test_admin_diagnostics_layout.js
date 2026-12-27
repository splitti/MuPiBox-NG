'use strict';
// The report entry on the dashboard stands out without blinking and keeps its
// distance; the controls of the diagnostics page share height and baseline.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const css=fs.readFileSync(path.join(root,'admin.css'),'utf8');
const html=fs.readFileSync(path.join(root,'index.html'),'utf8');
const rule=selector=>{
 const at=css.indexOf('\n'+selector+'{');
 assert(at>=0,'missing rule '+selector);
 return css.slice(css.indexOf('{',at)+1,css.indexOf('}',at));
};

const glow=rule('#quick-diagnostics');
assert.match(glow,/box-shadow:0 0 \d+px color-mix\(in srgb,var\(--err,/,'glow uses the error colour token');
assert(!/animation/.test(glow),'no permanently animated warning');
assert.match(glow,/min-height:4[4-9]px/,'large enough to touch');
const strong=rule('#quick-diagnostics:is(:hover,:active,:focus-visible)');
const share=text=>Number(/box-shadow:.*?\) (\d+)%/.exec(text)[1]);
assert(share(strong)>share(glow),'pointer, touch and focus make it stronger');
assert(!/outline/.test(glow+strong),'the focus outline stays');
assert.match(rule('.quick-diagnostics-entry'),/margin-bottom:1[2-9]px/,'distance to the cards below');
assert(css.includes('@media(prefers-reduced-motion:reduce){#quick-diagnostics{transition:none}}'));

const start=html.lastIndexOf('<div',html.indexOf('id="diagnostics-minutes"'));
const row=html.slice(start,html.indexOf('</div>',start));
assert(row.startsWith('<div class="toolbar toolbar-fields">'));
for(const part of ['id="diagnostics-minutes"','id="diagnostics-export"','class="button-link"','id="diagnostics-debug"'])assert(row.includes(part),part+' belongs to the row');
assert.match(rule('.toolbar.toolbar-fields'),/align-items:flex-end/);
const controls=rule('.toolbar.toolbar-fields :where(button,select,.button-link)');
for(const property of ['min-height:46px','font-size:16px','border-radius:10px','padding:','margin:0'])assert(controls.includes(property),'shared '+property);
assert(css.includes('.toolbar-fields>*{flex:1 1 100%;min-width:0}'),'phones stack the controls');
console.log('Diagnostics: report entry and control row OK');
