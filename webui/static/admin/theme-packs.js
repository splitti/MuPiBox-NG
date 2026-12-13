/* Installable, data-only community themes. No HTML from a package is rendered. */
(function () {
  'use strict';
  const $ = id => document.getElementById(id);
  let installed = [];
  let catalog = [];
  let previewOverridden = false;
  let userChangedSelection = false;
  const previewVariables = ['--bg','--status','--status-accent','--panel','--panel2','--line','--text','--muted','--accent','--accent2','--accent-text','--focus','--r','--bw','--heading','--font','--status-alpha-pct','--status-bw'];
  const status = (message, bad = false) => {
    const el = $('community-themes-status');
    if (el) {el.textContent = message; el.classList.toggle('error', bad)}
  };
  const req = async (url, init = {}) => {
    const res = await fetch(url, {credentials:'same-origin',cache:'no-store',...init});
    if (res.status === 204) return {};
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || 'HTTP ' + res.status);
    return data;
  };
  const dom = (tag, text, css) => {
    const node = document.createElement(tag);
    if (text != null) node.textContent = String(text);
    if (css) node.className = css;
    return node;
  };
  function renderDecorations(preview, pack) {
    preview.querySelector('.ct-decoration-canvas')?.remove();
    preview.classList.toggle('ct-community-theme', !!pack);
    if (!pack?.decorations?.length) return;
    const canvas = dom('div', null, 'ct-decoration-canvas');
    for (const d of pack.decorations) {
      const layer = dom(d.type === 'image' ? 'img' : 'div');
      const st = layer.style;
      st.position = 'absolute';
      st.left = (d.x / 800 * 100)+'%';
      st.top = (d.y / 480 * 100)+'%';
      st.width = (d.width / 800 * 100)+'%';
      st.height = (d.height / 480 * 100)+'%';
      st.opacity = d.opacity ?? 0.25;
      st.transform = 'rotate('+Number(d.rotation || 0)+'deg)';
      if (d.type === 'image') {
        layer.src='/api/themes/'+encodeURIComponent(pack.id)+'/assets/'+d.asset;
        layer.alt='';
        layer.style.objectFit='contain';
      } else {
        st.backgroundColor=d.color;
        st.borderRadius=d.type === 'ellipse' ? '50%' : '0';
      }
      canvas.append(layer);
    }
    preview.prepend(canvas);
  }
  let nightThemeID='';
  function renderNightSettings(pack,force=false){
    const panel=$('theme-night-settings');
    if(!panel)return;
    panel.hidden=!pack?.night;
    if(!pack?.night){nightThemeID='';return}
    if(nightThemeID===pack.id&&!force)return;
    nightThemeID=pack.id;
    const saved=typeof settings!=='undefined'?settings?.theme_night_overrides?.[pack.id]:null;
    const rule=saved||pack.night;
    for(const [suffix,chosen] of [['day',rule.day_theme],['night',rule.night_theme]]){
      const select=$('theme-night-'+suffix+'-theme');
      select.replaceChildren(new Option(t('theme_night_original','Original theme variant'),''));
      for(const option of document.querySelectorAll('select[name="theme"] option')){
        if(option.value!==pack.id)select.append(new Option(option.textContent,option.value));
      }
      if(chosen&&!Array.from(select.options).some(o=>o.value===chosen))select.append(new Option(chosen,chosen));
      select.value=chosen||'';
    }
    $('theme-night-custom-combination').open=!!(rule.day_theme||rule.night_theme);
    $('theme-night-mode').value=rule.mode||'auto';
    $('theme-night-from').value=rule.from;
    $('theme-night-until').value=rule.until;
    $('theme-night-quiet').checked=!!rule.duringQuietTime;
    $('theme-night-status').textContent='';
    syncNightControls();
  }
  function syncNightControls(){
    const automatic=$('theme-night-mode').value==='auto';
    for(const id of ['from','until','quiet'])$('theme-night-'+id).disabled=!automatic;
  }
  async function saveNightSettings(reset=false){
    const id=nightThemeID,pack=installed.find(p=>p.id===id);
    if(!pack?.night)return;
    const rule={day_theme:$('theme-night-day-theme').value,night_theme:$('theme-night-night-theme').value,mode:$('theme-night-mode').value,from:$('theme-night-from').value,until:$('theme-night-until').value,duringQuietTime:$('theme-night-quiet').checked};
    if(!reset&&(!rule.from||!rule.until||rule.from===rule.until)){$('theme-night-status').textContent=t('theme_night_invalid','Start and end must differ.');return}
    const button=$(reset?'theme-night-reset':'theme-night-save');button.disabled=true;
    await queueSettingsMutation(async()=>{
      try{
        const next=await request('/api/admin/settings');
        const overrides=Object.assign(Object.create(null),next.theme_night_overrides||{});
        if(reset)delete overrides[id];else overrides[id]=rule;
        next.theme_night_overrides=overrides;
        const result=await request('/api/admin/settings',{method:'PUT',body:JSON.stringify(next)});
        settings=result.settings;
        if(nightThemeID===id){renderNightSettings(pack,true);$('theme-night-status').textContent=t('autosave_saved','Saved')}
      }catch(e){if(nightThemeID===id)$('theme-night-status').textContent=e.message;message(e.message,true)}
      finally{button.disabled=false}
    });
  }
  function stylePreview() {
    const selected = document.querySelector('select[name="theme"]')?.value;
    const preview = $('theme-preview');
    if (!preview) return;
    const pack = installed.find(p => p.id === selected);
    renderNightSettings(pack);
    if (!pack) {
      if (previewOverridden) {
        previewVariables.forEach(k => preview.style.removeProperty(k));
        previewOverridden = false;
      }
      preview.style.backgroundImage = '';
      renderDecorations(preview, null);
      return;
    }
    previewOverridden = true;
    // Keep the bundled base CSS (glow/radii) and override the shared palette
    // with exactly the validated host values. Does not alter Admin's own theme.
    preview.dataset.theme = pack.extends;
    const keys = {
      bg:'--bg',status:'--status',statusAccent:'--status-accent',
      panel:'--panel',card:'--panel2',line:'--line',
      text:'--text',muted:'--muted',accent:'--accent',
      accent2:'--accent2',accentText:'--accent-text',
      focus:'--focus',radius:'--r',cardBorder:'--bw',
      heading:'--heading',font:'--font'
    };
    previewVariables.forEach(k => preview.style.removeProperty(k));
    Object.entries(keys).forEach(([k,v]) => {
      if (pack.tokens && pack.tokens[k] != null)
        preview.style.setProperty(v, k === 'cardBorder' ? String(pack.tokens[k])+'px' : String(pack.tokens[k]));
    });
    if(pack.tokens?.statusShape) preview.dataset.statusShape = pack.tokens.statusShape;
    if(pack.tokens?.statusShadow) preview.dataset.statusShadow = pack.tokens.statusShadow;
    if(pack.tokens?.statusAlpha !== undefined) preview.style.setProperty('--status-alpha-pct', String(pack.tokens.statusAlpha * 100)+'%');
    if(pack.tokens?.statusBorderWidth !== undefined) preview.style.setProperty('--status-bw',String(pack.tokens.statusBorderWidth)+'px');
    if (pack.assets?.background)
      preview.style.backgroundImage = 'url("/api/themes/'+encodeURIComponent(pack.id)+'/assets/'+pack.assets.background+'")';
    else preview.style.backgroundImage = '';
    renderDecorations(preview, pack);
  }
  // Capability is advertised by the validated installed package, never inferred
  // from its name, a dark palette, or the user's manually combined themes.
  function themeChoiceGroups(packs) {
    return {paired:packs.filter(p=>!!p.night),community:packs.filter(p=>!p.night)};
  }
  function syncSelector() {
    const selector = document.querySelector('select[name="theme"]');
    if (!selector) return;
    const previous = selector.value;
    selector.querySelectorAll('optgroup[data-community-theme-group],option[data-community-theme]').forEach(x => x.remove());
    let standard=selector.querySelector('optgroup[data-standard-theme-group]');
    if(!standard){
      standard=dom('optgroup');standard.dataset.standardThemeGroup='true';
      for(const option of Array.from(selector.children).filter(x=>x.tagName==='OPTION'))standard.append(option);
      selector.append(standard);
    }
    standard.label=t('theme_group_standard','Standard themes');
    const groups=themeChoiceGroups(installed);
    for(const [key,packs] of Object.entries(groups)){
      if(!packs.length)continue;
      const group=dom('optgroup');group.dataset.communityThemeGroup=key;
      group.label=key==='paired'?t('theme_group_paired','Day/night themes'):t('theme_group_community','Community themes');
      for(const p of packs){
        const option=dom('option',p.name);
        option.value=p.id;
        option.dataset.communityTheme='true';
        group.append(option);
      }
      selector.append(group);
    }
    if(Array.from(selector.options).some(o=>o.value===previous))selector.value=previous;
    stylePreview();
  }
  function cardFor(pack, isCatalog) {
    const card = dom('article', null, 'plugin-app-card plugin-catalog-card');
    const info = dom('div',null,'plugin-app-details');
    info.append(dom('strong',pack.name));
    info.append(dom('small', 'v'+pack.version+' · '+(pack.author||'Community')));
    if(pack.night)info.append(dom('small',t('theme_group_paired','Day/night themes')));
    if (pack.description) info.append(dom('p',pack.description));
    if (pack.preview) {
      const img = dom('img');
      img.alt = '';
      img.loading = 'lazy';
      img.style.cssText = 'width:160px;max-width:100%;aspect-ratio:5/3;object-fit:cover;border-radius:8px';
      if (!isCatalog) img.src = '/api/themes/'+encodeURIComponent(pack.id)+'/assets/'+pack.preview;
      if (!isCatalog) info.prepend(img);
    }
    const controls = dom('div',null,'plugin-app-actions');
    if (isCatalog) {
      const local = installed.find(p => p.id === pack.id);
      const matching = local && local.version === pack.version;
      const action = dom('button',matching?t('theme_status_installed'):local?t('theme_action_update'):t('theme_action_install'));
      action.type = 'button'; action.disabled = !!matching;
      action.addEventListener('click',async () => {
        if (!confirm(t('theme_confirm_install'))) return;
        action.disabled = true;
        try {
          await req('/api/admin/themes/catalog/'+encodeURIComponent(pack.id)+'/install',{
            method:'POST',headers:{'Content-Type':'application/json'},
            body:JSON.stringify({version:pack.version,sha256:pack.sha256})
          });
          status(t('theme_status_install_done'));
          await refreshInstalled();
          await refreshCatalog();
        } catch (e) {status(e.message,true)} finally {action.disabled=false}
      });
      controls.append(action);
    } else {
      const choose = dom('button',t('theme_action_use'));
      choose.type='button';
      choose.addEventListener('click',() => {
        const select = document.querySelector('select[name="theme"]');
        if (!select) return;
        select.value=pack.id;
        select.dispatchEvent(new Event('change',{bubbles:true}));
        stylePreview();
        status(t('theme_status_selected'));
      });
      const remove = dom('button',t('theme_action_remove'));
      remove.type='button'; remove.className='danger';
      remove.addEventListener('click', async () => {
        if (!confirm(t('theme_confirm_remove'))) return;
        remove.disabled=true;
        try {
          await req('/api/admin/themes/'+encodeURIComponent(pack.id),{method:'DELETE'});
          status(t('theme_status_removed'));
          await refreshInstalled();
        } catch(e){status(e.message,true)} finally {remove.disabled=false}
      });
      controls.append(choose,remove);
    }
    card.append(info,controls);
    return card;
  }
  async function refreshInstalled() {
    const data=await req('/api/admin/themes');
    installed=Array.isArray(data.themes)?data.themes:[];
    const target=$('community-themes-installed');
    if(target){
      target.replaceChildren();
      installed.forEach(x=>target.append(cardFor(x,false)));
      if (!installed.length) target.append(dom('p',t('theme_empty_installed'),'hint'));
    }
    syncSelector();
    // Admin's settings may have arrived before the async option list.
    const settings = await req('/api/admin/settings').catch(()=>null);
    if(settings && installed.some(p=>p.id===settings.theme)){
      const select=document.querySelector('select[name="theme"]');
      if(select && !userChangedSelection && select.value!==settings.theme) {
        select.value=settings.theme;
        queueMicrotask(stylePreview);
      }
    }
    stylePreview();
  }
  async function refreshCatalog() {
    const target=$('community-themes-catalog');
    if (!target) return;
    target.replaceChildren(dom('p',t('theme_catalog_loading'),'hint'));
    try {
      const data=await req('/api/admin/themes/catalog');
      catalog=Array.isArray(data.themes)?data.themes:[];
      target.replaceChildren();
      catalog.forEach(p=>target.append(cardFor(p,true)));
      if(!catalog.length)target.append(dom('p',t('theme_catalog_empty'),'hint'));
    }catch(e){
      target.replaceChildren(dom('p',t('theme_catalog_unavailable'),'hint'));
    }
  }
  async function install() {
    const input=$('community-themes-upload'), file=input?.files?.[0];
    if(!file){status(t('theme_select_package'),true);return}
    if(!file.name.toLowerCase().endsWith('.mupitheme')){status(t('theme_invalid_extension'),true);return}
    const button=$('community-themes-install');button.disabled=true;
    try {
      const inspection=await req('/api/admin/themes/inspect',{method:'POST',body:await file.arrayBuffer()});
      if(!confirm(t('community_themes_install')+' "'+inspection.name+'" (v'+inspection.version+')?'))return;
      const form=new FormData();form.append('package',file);
      const result=await req('/api/admin/themes/install',{method:'POST',body:form});
      if(result.id!==inspection.id || result.version!==inspection.version)throw new Error(t('theme_package_mismatch'));
      status(t('theme_status_install_done'));
      input.value='';
      await refreshInstalled();
    }catch(e){status(e.message,true)}finally{button.disabled=false}
  }
  document.addEventListener('DOMContentLoaded',()=>{
    if(!$('community-themes-panel'))return;
    $('community-themes-refresh')?.addEventListener('click',()=>void refresh());
    $('community-themes-install')?.addEventListener('click',()=>void install());
    document.querySelector('select[name="theme"]')?.addEventListener('change',()=>{
      userChangedSelection = true;
      queueMicrotask(stylePreview);
    });
    $('theme-night-mode')?.addEventListener('change',syncNightControls);
    $('theme-night-save')?.addEventListener('click',()=>void saveNightSettings());
    $('theme-night-reset')?.addEventListener('click',()=>void saveNightSettings(true));
    document.addEventListener('mupibox-admin-ready',()=>{nightThemeID='';void refreshInstalled().catch(e=>status(e.message,true))});
    void refreshInstalled().catch(e=>status(e.message,true));
    window.addEventListener('hashchange',()=>{
      if(location.hash.includes('/plugins'))void refreshCatalog();
    });
    if(location.hash.includes('/plugins')) void refreshCatalog();
  });
  async function refresh(){
    try{await refreshInstalled();await refreshCatalog();status('')}catch(e){status(e.message,true)}
  }
})();
