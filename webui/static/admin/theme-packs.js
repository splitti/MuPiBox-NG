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
  // Every theme can have a day/night rule, not only those that bring their own
  // night variant. Built-in themes have no dot in their ID; the prefix keeps
  // the stored settings valid for versions before 1.2.1-test.9.
  const nightKey=id=>id.includes('.')?id:'builtin.'+id;
  const nightDefaults={mode:'auto',from:'19:00',until:'07:00',duringQuietTime:true};
  const themeSelect=()=>document.querySelector('select[name="theme"]');
  const storedRules=()=>(typeof settings!=='undefined'&&settings?.theme_night_overrides)||{};
  const packOf=id=>installed.find(p=>p.id===id);
  const nameOf=id=>[...(themeSelect()?.options||[])].find(o=>o.value===id)?.textContent||packOf(id)?.name||id;
  // The rule that applies, and whether the box changes its look at all.
  function nightRule(id,pack,rules){
    const rule={...nightDefaults,day_theme:'',night_theme:'',...(pack?.night||{}),...(rules[nightKey(id)]||{})};
    return {...rule,changes:!!(pack?.night||rule.day_theme||rule.night_theme)};
  }
  // Without a night variant, "the same theme" is no rule at all.
  function rulesWith(rules,id,pack,rule){
    const next=Object.assign(Object.create(null),rules);
    if(!rule||(!pack?.night&&!rule.day_theme&&!rule.night_theme))delete next[nightKey(id)];
    else next[nightKey(id)]=rule;
    return next;
  }
  function usersOf(id,rules){
    return Object.entries(rules).filter(([key,rule])=>key!==id&&(rule.day_theme===id||rule.night_theme===id))
      .map(([key])=>key.replace(/^builtin\./,''));
  }
  let nightThemeID='',nightTimer=null;
  function fillThemeOptions(select,own,first,chosen){
    select.replaceChildren(new Option(first,''));
    for(const group of themeSelect().querySelectorAll('optgroup')){
      const copy=dom('optgroup');copy.label=group.label;
      for(const option of group.querySelectorAll('option'))if(option.value!==own)copy.append(new Option(option.textContent,option.value));
      if(copy.children.length)select.append(copy);
    }
    if(chosen&&![...select.options].some(o=>o.value===chosen))select.append(new Option(chosen,chosen));
    select.value=chosen||'';
  }
  function renderNightSettings(){
    const panel=$('theme-night-settings'),id=themeSelect()?.value;
    if(!panel||!id||nightTimer)return;
    nightThemeID=id;
    const pack=packOf(id),rule=nightRule(id,pack,storedRules());
    fillThemeOptions($('theme-night-night-theme'),id,pack?.night
      ?t('theme_night_own','This theme’s own night view'):t('theme_night_same','Same theme as during the day'),rule.night_theme);
    fillThemeOptions($('theme-night-day-theme'),id,t('theme_night_original','The chosen theme'),rule.day_theme);
    $('theme-night-custom-combination').open=!!rule.day_theme||rule.mode!=='auto';
    $('theme-night-mode').value=rule.mode||'auto';
    $('theme-night-from').value=rule.from;
    $('theme-night-until').value=rule.until;
    $('theme-night-quiet').checked=!!rule.duringQuietTime;
    $('theme-night-reset').hidden=!storedRules()[nightKey(id)];
    syncNightControls();
  }
  function readNightRule(){
    return {day_theme:$('theme-night-day-theme').value,night_theme:$('theme-night-night-theme').value,mode:$('theme-night-mode').value,
      from:$('theme-night-from').value,until:$('theme-night-until').value,duringQuietTime:$('theme-night-quiet').checked};
  }
  function syncNightControls(){
    const pack=packOf(nightThemeID),rule=readNightRule();
    const changes=!!(pack?.night||rule.day_theme||rule.night_theme);
    $('theme-night-details').hidden=!changes;
    for(const name of ['from','until','quiet'])$('theme-night-'+name).disabled=rule.mode!=='auto';
    renderPictures(rule,changes);
  }
  // Day and night side by side, as the box will show them.
  function renderPictures(rule,changes){
    const host=$('theme-pictures');if(!host)return;
    const figure=(id,label,night)=>{
      const pack=packOf(id),name=nameOf(id),box=dom('figure');
      if(window.mupiThemePreview&&id!=='custom')
        box.append(window.mupiThemePreview.thumb({id,name,pack,description:pack?.description},night&&pack?.night?'night':'player'));
      const caption=dom('figcaption');caption.append(dom('small',label),dom('strong',name));box.append(caption);
      return box;
    };
    const day=rule.day_theme||nightThemeID,night=rule.night_theme||nightThemeID;
    if(!changes){host.replaceChildren(figure(day,t('theme_picture_always','Day and night'),false));return}
    const times=rule.mode==='auto'?' · '+rule.from+'–'+rule.until:'';
    const pictures=[];
    if(rule.mode!=='night')pictures.push(figure(day,t('theme_picture_day','During the day'),false));
    if(rule.mode!=='day')pictures.push(figure(night,t('theme_picture_night','At night')+times,true));
    host.replaceChildren(...pictures);
  }
  function scheduleNightSave(delay){
    clearTimeout(nightTimer);
    const id=nightThemeID;
    nightTimer=setTimeout(()=>{nightTimer=null;void saveNightSettings(id,readNightRule())},delay);
  }
  // rule null restores what the theme brings along.
  async function saveNightSettings(id,rule){
    const pack=packOf(id),line=$('theme-night-status');
    if(rule&&(!rule.from||!rule.until||rule.from===rule.until)){line.textContent=t('theme_night_invalid','Start and end must differ.');return false}
    line.textContent=t('autosave_pending','Saving …');
    let saved=false;
    await queueSettingsMutation(async()=>{
      try{
        const next=await request('/api/admin/settings');
        next.theme_night_overrides=rulesWith(next.theme_night_overrides||{},id,pack,rule);
        const result=await request('/api/admin/settings',{method:'PUT',body:JSON.stringify(next)});
        settings=result.settings;saved=true;
        line.textContent=t('autosave_saved','Saved');
      }catch(e){line.textContent=e.message;message(e.message,true)}
    });
    // A later choice may already be waiting; its own save draws the page.
    if(saved)stylePreview();
    return saved;
  }
  function flushNightSave(){
    if(!nightTimer)return;
    clearTimeout(nightTimer);nightTimer=null;
    void saveNightSettings(nightThemeID,readNightRule());
  }
  // Used by the store, the pop-up and the cards: select and save the theme.
  function choose(id){
    const select=themeSelect();
    if(!select||![...select.options].some(o=>o.value===id))return false;
    flushNightSave();
    if(select.value!==id){select.value=id;select.dispatchEvent(new Event('change',{bubbles:true}))}
    status(t('theme_status_selected'));
    return true;
  }
  function chooseNight(id){
    const target=$('theme-night-night-theme');if(!target||id===nightThemeID)return;
    target.value=id;syncNightControls();scheduleNightSave(0);
    $('theme-night-settings').scrollIntoView({block:'nearest'});
  }
  function themeActions(id){
    const current=themeSelect()?.value;
    if(id===current)return [];
    const actions=[{label:t('theme_action_use'),primary:true,run:()=>{choose(id);$('theme-settings')?.scrollIntoView({block:'start'})}}];
    if(current)actions.push({label:t('theme_action_use_night','Use at night'),run:()=>chooseNight(id)});
    return actions;
  }
  function renderGallery(){
    const details=$('theme-gallery'),host=$('theme-gallery-grid');
    if(!details?.open||!host||!window.mupiThemePreview)return;
    const current=themeSelect().value;
    host.replaceChildren();
    for(const option of themeSelect().options){
      const id=option.value;if(id==='custom')continue;
      const pack=packOf(id),box=dom('figure');
      box.append(window.mupiThemePreview.thumb({id,name:option.textContent,pack,description:pack?.description},'player',()=>themeActions(id)));
      const caption=dom('figcaption');caption.append(dom('strong',option.textContent));
      if(id===current)caption.append(dom('small',t('theme_gallery_active','Selected')));
      box.append(caption);host.append(box);
    }
  }
  function stylePreview() {
    const selected = document.querySelector('select[name="theme"]')?.value;
    const preview = $('theme-preview');
    if (!preview) return;
    const pack = installed.find(p => p.id === selected);
    renderNightSettings();
    renderGallery();
    const mockup=$('theme-mockup');
    if(mockup){
      // The drawn preview is needed for the editable theme only.
      if(selected==='custom'&&mockup.dataset.custom!=='true')mockup.open=true;
      if(selected!=='custom'&&mockup.dataset.custom==='true')mockup.open=false;
      mockup.dataset.custom=String(selected==='custom');
    }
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
      group.label=key==='paired'?t('theme_group_paired','With its own night view'):t('theme_group_community','Community themes');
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
  function cardFor(pack) {
    const card = dom('article', null, 'plugin-app-card plugin-catalog-card');
    const info = dom('div',null,'plugin-app-details');
    info.append(dom('strong',pack.name));
    info.append(dom('small', 'v'+pack.version+' · '+(pack.author||'Community')));
    if(pack.night)info.append(dom('small',t('theme_group_paired','With its own night view')));
    if (pack.description) info.append(dom('p',pack.description));
    if(window.mupiThemePreview)card.append(window.mupiThemePreview.thumb({id:pack.id,name:pack.name,pack,description:pack.description},'player',()=>themeActions(pack.id)));
    const controls = dom('div',null,'plugin-app-actions');
    {
      const use = dom('button',t('theme_action_use'));
      use.type='button';
      use.addEventListener('click',()=>{choose(pack.id);$('theme-settings')?.scrollIntoView({block:'start'})});
      const remove = dom('button',t('theme_action_remove'));
      remove.type='button'; remove.className='danger';
      remove.addEventListener('click', async () => {
        if(themeSelect()?.value===pack.id){status(t('theme_remove_active','This theme is in use. Choose another one first.'),true);return}
        const users=usersOf(pack.id,storedRules());
        if(users.length){status(t('theme_remove_night','Still used for day or night by: {name}. Choose another theme there first.').replace('{name}',()=>users.map(nameOf).join(', ')),true);return}
        if (!confirm(t('theme_confirm_remove'))) return;
        remove.disabled=true;
        try {
          await req('/api/admin/themes/'+encodeURIComponent(pack.id),{method:'DELETE'});
          // The server drops the rule of this theme; do not send it again.
          if(typeof settings!=='undefined'&&settings?.theme_night_overrides)delete settings.theme_night_overrides[pack.id];
          status(t('theme_status_removed'));
          await refreshInstalled();
        } catch(e){status(e.message,true)} finally {remove.disabled=false}
      });
      controls.append(use,remove);
    }
    card.append(info,controls);
    return card;
  }
  function renderInstalled(){
    const target=$('community-themes-installed');if(!target)return;
    target.replaceChildren(...installed.map(cardFor));
    if (!installed.length) target.append(dom('p',t('theme_empty_installed'),'hint'));
  }
  async function refreshInstalled() {
    const data=await req('/api/admin/themes');
    installed=Array.isArray(data.themes)?data.themes:[];
    renderInstalled();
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
  // The community store offers the themes of the official catalog.
  window.mupiThemes={
    choose,
    async load(){
      await refreshInstalled();
      const data=await req('/api/admin/themes/catalog');
      catalog=Array.isArray(data.themes)?data.themes:[];
      return {catalog,installed};
    },
    async install(pack){
      if(!confirm(t('theme_confirm_install')))return;
      await req('/api/admin/themes/catalog/'+encodeURIComponent(pack.id)+'/install',{
        method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({version:pack.version,sha256:pack.sha256})
      });
      status(t('theme_status_install_done'));
      await refreshInstalled();
    }
  };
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
      // A time just typed still belongs to the theme shown before.
      flushNightSave();
      queueMicrotask(stylePreview);
    });
    for(const name of ['night-theme','day-theme','mode','quiet','from','until'])
      $('theme-night-'+name)?.addEventListener('change',()=>{syncNightControls();scheduleNightSave(name==='from'||name==='until'?700:0)});
    $('theme-night-reset')?.addEventListener('click',()=>void saveNightSettings(nightThemeID,null));
    $('theme-gallery')?.addEventListener('toggle',renderGallery);
    $('theme-mockup')?.addEventListener('toggle',event=>{if(event.target.open)stylePreview()});
    $('theme-open-store')?.addEventListener('click',()=>{window.mupiStoreView?.('themes');navigateAdmin('providers','plugins')});
    document.addEventListener('mupibox-admin-locale',()=>queueMicrotask(()=>{renderInstalled();syncSelector()}));
    document.addEventListener('mupibox-admin-ready',()=>{void refreshInstalled().catch(e=>{syncSelector();status(e.message,true)})});
    void refreshInstalled().catch(e=>{syncSelector();status(e.message,true)});
  });
  async function refresh(){
    try{await refreshInstalled();status('')}catch(e){status(e.message,true)}
  }
})();
