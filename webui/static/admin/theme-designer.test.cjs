'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const c=require('./theme-designer-core.js');

test('designer starts with a valid offline-first theme',()=>{
  const s=c.fresh();
  assert.equal(s.schema,1);
  assert.equal(s.id,'community.mein-theme');
  assert.ok(supportedToken('bg',s.tokens.bg));
  assert.equal(s.components['media.coverflow'].overlap,0.55);
  assert.equal(Object.keys(c.iconLabels).length,7);
  assert.equal(c.supportedBases.length,24);
  assert.equal(c.validateForExport(s),true);
});
function supportedToken(k,v){return /^#[0-9A-Fa-f]{6}$/.test(v)}

test('component geometry is bounded for every editor control',()=>{
  for(const [name,fields] of Object.entries(c.componentFields)) {
    for(const field of fields) {
      if(field.options)continue;
      let s=c.fresh();s.components[name][field.key]=field.min-.1;
      assert.throws(()=>c.prepareExport(s),/Ungültiger Wert/);
      s=c.fresh();s.components[name][field.key]=field.max+.1;
      assert.throws(()=>c.prepareExport(s),/Ungültiger Wert/);
    }
  }
});
test('coverflow geometry is symmetric and matches the QML defaults',()=>{
  const state=c.fresh();
  const l=c.geometryForCoverflow(state.components,-1);
  const r=c.geometryForCoverflow(state.components,1);
  assert.equal(l.rotate,60);
  assert.equal(r.rotate,-60);
  assert.equal(l.scale,.82);
  assert.equal(r.opacity,.7);
  assert.equal(c.geometryForCoverflow(state.components,0).scale,1);
});
test('importing tokens and components does not create alias conflicts',()=>{
  const raw=c.fresh();
  delete raw.components['status.bar'].opacity;
  raw.tokens.statusAlpha=.92;
  raw.tokens.statusShape='floating';
  raw.tokens.statusShadow='soft';
  raw.components['status.bar'].background='#091B33';
  raw.components['status.bar'].accent='#4DDFF2';
  raw.tokens.statusAccent='#ABABAB';
  const loaded=c.sanitizeState(raw);
  const out=c.prepareExport(loaded);
  assert.equal(out.components['status.bar'].opacity,.92);
  assert.equal(out.components['status.bar'].shape,'edge'); // raw explicit field wins
  assert.equal(out.components['status.bar'].background,'#091B33');
  assert.equal(out.components['status.bar'].accent,'#4DDFF2');
  assert.ok(!Object.hasOwn(out.tokens,'statusAlpha'));
  assert.ok(!Object.hasOwn(out.tokens,'statusAccent'));
  assert.ok(!Object.hasOwn(out.tokens,'statusShape'));
  assert.ok(!Object.hasOwn(out.tokens,'statusShadow'));
});
test('existing non-editor metadata remains for package editing',()=>{
  const raw=c.fresh();
  raw.extends='ark-storybook';
  raw.license='CC BY 4.0';
  raw.components['player.progress']={fill:'#00FF22',track:'#445566'};
  raw.tokens.queueCard='#111111';
  const loaded=c.sanitizeState(raw);
  const out=c.prepareExport(loaded);
  assert.equal(out.extends,'ark-storybook');
  assert.equal(out.license,'CC BY 4.0');
  assert.equal(out.components['player.progress'].fill,'#00FF22');
  assert.equal(out.components['player.queue'].background,'#111111');
  assert.ok(!Object.hasOwn(out.tokens,'queueCard'));
});
test('only the referenced raster assets are exported',()=>{
  const s=c.fresh();
  s.assets.background='assets/designer/background.png';
  s.icons['player.play']='assets/designer/play.png';
  s.files[s.assets.background]='iVBORw0KGgoAAAA=';
  s.files[s.icons['player.play']]='iVBORw0KGgoAAAA=';
  s.files['assets/designer/unused.png']='not-valid-but-unused';
  const out=c.prepareExport(s);
  assert.equal(Object.keys(out.files).length,2);
  assert.equal(Object.keys(out.icons).length,1);
});
test('missing referenced file fails before sending server request',()=>{
  const s=c.fresh();
  s.icons['player.pause']='assets/designer/missing.png';
  assert.throws(()=>c.prepareExport(s),/fehlt eine Bilddatei/);
});
test('unsafe ID, paths and theme type are rejected',()=>{
  const s=c.fresh();
  s.id='../../root';
  assert.throws(()=>c.prepareExport(s),/Theme-ID/);
  assert.ok(!c.safePath('../../root.png'));
  assert.ok(!c.safePath('https://attacker.test/file.png'));
  assert.ok(!c.safePath('assets/theme.qml'));
  assert.ok(c.safePath('assets/designer/icon.png'));
  assert.ok(!c.safePath('assets/evil.svg'));
  assert.equal(c.sanitizeState({schema:1,extends:'https://bad',icons:{'system.battery':'assets/evil.png'}}).extends,'modern-dark');
});
test('decorations are capped and must be data-only',()=>{
  const s=c.fresh();
  s.decorations=Array.from({length:33},(_,i)=>({type:'rect',x:0,y:0,width:30,height:30,opacity:.3,rotation:0,color:'#FFEEDD'}));
  assert.throws(()=>c.prepareExport(s),/32/);
  const malicious=c.sanitizeState({decorations:[{type:'script',source:'alert(1)',x:0,y:0,width:10,height:10}]});
  assert.equal(malicious.decorations.length,0);
});
test('sanitizer keeps valid layers but drops traversal images',()=>{
  const s=c.sanitizeState({schema:1,decorations:[
    {type:'image',x:100,y:100,width:70,height:70,asset:'../../evil.png',opacity:.5,rotation:0},
    {type:'ellipse',x:50,y:20,width:80,height:80,color:'#ABCDAB',opacity:.4,rotation:10}
  ]});
  assert.equal(s.decorations.length,1);
  assert.equal(s.decorations[0].type,'ellipse');
});

test('new style overrides round corners independently without affecting another component',()=>{
  const s=c.fresh();
  s.visuals['home.card']={opacity:0.35,topLeft:0,topRight:30,bottomRight:0,bottomLeft:12,
    borderWidth:2,borderColor:'#DDAABB'};
  s.visuals['player.cover']={opacity:0.9,topLeft:20,topRight:0,bottomRight:0,bottomLeft:20};
  const exportData=c.prepareExport(s);
  assert.equal(exportData.visuals['home.card'].topLeft,0);
  assert.equal(exportData.visuals['home.card'].topRight,30);
  assert.equal(exportData.visuals['home.card'].borderWidth,2);
  assert.equal(exportData.visuals['player.cover'].topRight,0);
  const reloaded=c.sanitizeState({...exportData,schema:1});
  assert.deepEqual(reloaded.visuals,exportData.visuals);
});
test('all previewable element types expose independent alpha overrides',()=>{
  for(const target of c.visualTargets){
    const s=c.fresh();
    s.visuals[target]={opacity:0.22};
    assert.equal(c.prepareExport(s).visuals[target].opacity,0.22,target);
  }
});
test('no script, overrange corner or unsafe style can be packaged',()=>{
  const s=c.fresh();
  s.visuals['media.list']={topLeft:90};
  assert.throws(()=>c.prepareExport(s),/Eckrundung/);
  s.visuals['media.list']={opacity:-1};
  assert.throws(()=>c.prepareExport(s),/Deckkraft/);
  s.visuals['media.list']={borderColor:'url(javascript:alert(1))'};
  assert.throws(()=>c.prepareExport(s),/Rahmenfarbe/);
  s.visuals={'system.battery':{opacity:0}};
  assert.throws(()=>c.prepareExport(s),/Darstellungsbereich/);
  s.visuals={'icons':{topLeft:12}};
  assert.throws(()=>c.prepareExport(s),/Unbekannte/);
});
test('independent alpha is stored for all validated color tokens',()=>{
  const s=c.fresh();
  for(const key of c.allColorTokens)s.colorAlphas[key]=0.25;
  assert.equal(Object.keys(c.prepareExport(s).colorAlphas).length,c.allColorTokens.length);
  s.colorAlphas.text=0;s.colorAlphas.card=1;
  const reloaded=c.sanitizeState({...s,schema:1});
  assert.equal(reloaded.colorAlphas.text,0);
  assert.equal(reloaded.colorAlphas.card,1);
  assert.throws(()=>c.prepareExport({...s,colorAlphas:{font:0.3}}),/Farbtransparenz/);
  assert.throws(()=>c.prepareExport({...s,colorAlphas:{card:1.2}}),/Farbtransparenz/);
});
test('border-alpha and decoration fill-alpha survive a complete export roundtrip',()=>{
  const s=c.fresh();
  s.visuals['home.card']={borderColor:'#AABBCC',borderOpacity:0.6,opacity:0.8};
  s.decorations=[{type:'ellipse',x:0,y:0,width:120,height:120,opacity:1,rotation:0,color:'#FFCCAA',colorOpacity:0.32}];
  const exported=c.prepareExport(s);
  const loaded=c.sanitizeState({...exported,schema:1});
  assert.equal(loaded.visuals['home.card'].borderOpacity,0.6);
  assert.equal(loaded.decorations[0].colorOpacity,0.32);
  assert.equal(loaded.decorations[0].opacity,1);
  assert.throws(()=>c.prepareExport({...s,visuals:{'home.card':{borderOpacity:2}}}),/Deckkraft/);
  assert.throws(()=>c.prepareExport({...s,decorations:[{...s.decorations[0],colorOpacity:-0.1}]}),/Füllfarben/);
});
test('home tile covers have safe editable crop, inset and frame-clipping settings',()=>{
  const base=c.fresh();
  assert.equal(base.components['home.card'].coverFit,'crop');
  assert.equal(base.components['home.card'].clipCover,true);
  assert.equal(base.components['home.card'].coverInset,0);
  const alternatives=c.sanitizeState({components:{'home.card':{
    spacing:14,coverInset:10,coverFit:'contain',clipCover:false
  }}});
  const exported=c.prepareExport(alternatives);
  assert.equal(exported.components['home.card'].clipCover,false);
  assert.equal(exported.components['home.card'].coverFit,'contain');
  assert.equal(exported.components['home.card'].coverInset,10);
  assert.equal(c.sanitizeState({...exported,schema:1}).components['home.card'].clipCover,false);
  const fields=c.componentFields['home.card'];
  assert.deepEqual(fields.map(f=>f.key),['spacing','coverInset','coverFit','clipCover']);
  for(const [key,value] of [['coverInset',17],['coverInset',-1],['coverFit','stretch'],['clipCover','false']]){
    const other=c.fresh();other.components['home.card'][key]=value;
    assert.throws(()=>c.prepareExport(other),/Ungültiger Wert/,key);
  }
});

test('designer round trip preserves the night rule, palette, and all referenced pictures',()=>{
  const draft=c.fresh();
  draft.assets.coverPlaceholder='assets/day.png';
  draft.night={from:'18:00',until:'07:00',duringQuietTime:true,tokens:{bg:'#102030'},
    assets:{background:'assets/night.png',mascotSleeping:'assets/asleep.png'}};
  for(const name of [draft.assets.coverPlaceholder,...Object.values(draft.night.assets)])
    draft.files[name]='iVBORw0KGgoAAAA=';
  const exported=c.prepareExport(c.sanitizeState(draft));
  assert.deepEqual(exported.night,draft.night);
  assert.deepEqual(exported.assets,draft.assets);
  assert.deepEqual(exported.files,draft.files);
});
