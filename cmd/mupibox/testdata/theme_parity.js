// Compares the built-in themes of the touch UI (ui/qtquick/ThemeDefs.js) with
// the Admin customizer presets (admin.js THEME_CUSTOM_PRESETS) and the Admin
// preview palettes (themes.css). Prints one "theme<TAB>field<TAB>detail" line
// per difference; the Go test decides which differences are intentional.
const fs = require('fs'), vm = require('vm');
const root = process.argv[2];
const ctx = {};
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(root + '/ui/qtquick/ThemeDefs.js', 'utf8').replace('.pragma library', '') +
  ';this.themes=themes;this.customFonts=customFonts;this.order=order', ctx);
const admin = fs.readFileSync(root + '/webui/static/admin/admin.js', 'utf8');
const m = admin.match(/const THEME_CUSTOM_PRESETS=(\{[\s\S]*?\n\});/);
if (!m) { console.log('*\tpresets\tTHEME_CUSTOM_PRESETS not found'); process.exit(0); }
const presets = vm.runInNewContext('(' + m[1] + ')');
const css = fs.readFileSync(root + '/webui/static/admin/themes.css', 'utf8');
const out = (t, f, d) => console.log(t + '\t' + f + '\t' + d);
const U = v => String(v === undefined ? '' : v).toUpperCase();
const fontId = f => (Object.entries(ctx.customFonts).find(([, v]) => v.font === f) || [])[0];
const colorMap = { background: 'bg', status: 'status', status_accent: 'statusAccent', status_shadow: 'statusShadow',
  panel: 'panel', card: 'card', text: 'text', muted: 'muted', heading: 'heading', accent: 'accent', accent2: 'accent2', line: 'line' };
const cssMap = { '--bg': 'bg', '--status': 'status', '--panel': 'panel', '--panel2': 'card', '--line': 'line',
  '--text': 'text', '--muted': 'muted', '--accent': 'accent', '--accent2': 'accent2' };
const customShapes = { storybook: 'icons', lcars: 'floating' }; // native chromes -> closest customizer shape
for (const id of Object.keys(ctx.themes)) if (!ctx.order.includes(id)) out(id, 'order', 'theme missing from order[]');
for (const id of ctx.order) {
  const t = ctx.themes[id], p = presets[id];
  if (!t) { out(id, 'theme', 'listed in order[] but not defined'); continue; }
  if (!p) { out(id, 'preset', 'no THEME_CUSTOM_PRESETS entry'); }
  else {
    for (const [pk, tk] of Object.entries(colorMap)) if (U(p[pk]) !== U(t[tk])) out(id, pk, p[pk] + ' (admin) vs ' + t[tk] + ' (qml)');
    const shape = t.statusShape || 'edge';
    if (p.status_shape !== (customShapes[shape] || shape)) out(id, 'status_shape', p.status_shape + ' (admin) vs ' + shape + ' (qml)');
    if (fontId(t.font) !== p.font) out(id, 'font', p.font + ' (admin) vs ' + fontId(t.font) + ' (qml ' + t.font + ')');
    if (Math.round(t.radius * 100) !== p.radius_percent) out(id, 'radius_percent', p.radius_percent + ' (admin) vs ' + Math.round(t.radius * 100) + ' (qml)');
    if (Math.round(t.statusAlpha * 100) !== p.status_opacity_pct) out(id, 'status_opacity_pct', p.status_opacity_pct + ' (admin) vs ' + Math.round(t.statusAlpha * 100) + ' (qml)');
    if ((t.statusBorderWidth === undefined ? 1 : t.statusBorderWidth) !== p.status_border_width) out(id, 'status_border_width', p.status_border_width + ' (admin) vs ' + t.statusBorderWidth + ' (qml)');
    if (t.cardBorder !== p.border_width) out(id, 'border_width', p.border_width + ' (admin) vs ' + t.cardBorder + ' (qml)');
  }
  if (id === 'modern-dark') continue; // :root defaults in admin.css
  const re = new RegExp('html\\[data-theme="' + id + '"\\],\\.theme-preview\\[data-theme="' + id + '"\\]\\{([^}]*)\\}');
  const b = css.match(re);
  if (!b) { out(id, 'css', 'no themes.css block'); continue; }
  const vars = {};
  b[1].replace(/(--[a-z0-9-]+):([^;]+)/g, (_, k, v) => { vars[k] = v.trim(); });
  for (const [ck, tk] of Object.entries(cssMap)) if (U(vars[ck]) !== U(t[tk])) out(id, 'css' + ck, vars[ck] + ' (css) vs ' + t[tk] + ' (qml)');
  if (Math.round(parseFloat(vars['--r']) * 100) !== Math.round(t.radius * 100)) out(id, 'css--r', vars['--r'] + ' (css) vs ' + t.radius + ' (qml)');
  if (/color-scheme:light/.test(b[0]) !== t.light) out(id, 'css-color-scheme', 'light=' + /color-scheme:light/.test(b[0]) + ' (css) vs ' + t.light + ' (qml)');
}
