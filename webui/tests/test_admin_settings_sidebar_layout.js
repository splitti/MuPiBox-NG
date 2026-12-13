'use strict';
// Regression: earlier Settings categories rendered title and chevron as TWO
// vertically stacked buttons, making each row enormously tall.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const root=path.resolve(__dirname,'../static/admin');
const sidebar=fs.readFileSync(path.join(root,'classic-navigation.js'),'utf8');
const css=fs.readFileSync(path.join(root,'classic-navigation.css'),'utf8');
const block=sidebar.slice(sidebar.indexOf("if(id==='settings'){",sidebar.indexOf('function renderClassicSidebar(')),
  sidebar.indexOf("}else{",sidebar.indexOf('function renderClassicSidebar(')));
assert(block.includes("categoryButton.append(text,classicChevron())"),'Category name and chevron share one row without icons');
assert(block.includes("categoryButton.setAttribute('aria-expanded',String(expanded))"),'Whole category row must expose expanded state');
assert(block.includes("categoryButton.setAttribute('aria-controls',subtree.id)"),'Category button must control its subtree');
assert(block.includes("categoryButton.onclick=()=>"),'Entire category row must be clickable');
assert(block.includes("block.append(categoryButton)"),'Category row must be one control');
assert(!block.includes("heading.append(toggle)"),'Detached separate chevron button must not return');
assert(css.includes('#admin-nav .classic-sidebar .classic-settings-category{'),'Compact category CSS must be present');
assert(css.includes('display:flex;align-items:center;justify-content:flex-start;gap:10px;'),'Label and chevron must share one horizontal flex line');
assert(css.includes('.classic-settings-section .classic-sidebar-entry::after'),'Large tree connector lines must be suppressed');
assert(css.includes('.classic-settings-section .classic-sidebar-child.active'),'Active child must be identifiable');
assert(css.includes('html[data-admin-appearance="light"] #admin-nav .classic-sidebar .classic-settings-category.active'),'Light mode must remain legible');
assert(css.includes('.classic-settings-group > .classic-sidebar-children > .classic-settings-section::before'),'Category-level tree trunk must be visible');
assert(css.includes('.classic-settings-group > .classic-sidebar-children > .classic-settings-section::after'),'Category rows must connect to the first-level trunk');
assert(css.includes('.classic-settings-section:last-child::before'),'First-level trunk must end at the last category');
assert(css.includes('.classic-settings-subtree > .classic-sidebar-entry > :is(.classic-sidebar-child,.classic-settings-tts-toggle)::before'),'Nested page links and TTS section must connect to their parent');
assert(css.includes('--settings-rail:#718ead'),'Category and child rails share a solid opaque color to avoid joint seams');
assert(css.includes('margin-left:33px;padding-left:15px'),'Settings pages are visibly indented');
assert(css.includes('.classic-settings-tts-group:last-child::after{\n  display:none!important;'),'Last TTS group must not carry a rail halfway down its nested list');
assert(css.includes('.classic-settings-tts-toggle::after{'),'Nested TTS heading ends the parent rail at its own midpoint');
assert(css.includes('margin-left:16px;padding-left:12px'),'TTS pages sit further in than their parent');
console.log('Settings sidebar: nested insets, continuous branch joints, clean group endings and light mode OK');
assert(css.includes('Settings use the same typography, row heights and line weight'),'Settings style matches Content');
assert(css.includes('font-size:13px;\n  font-weight:500;'),'Category, TTS and child typography is identical to Content');
assert(css.includes('--settings-rail:#53647d;'),'Rails are consistently opaque');
assert(css.includes('gap:0;border:0;background:transparent;'),'Subtrees render without large cards');
console.log('Settings typography and tree rails now match Contents');
