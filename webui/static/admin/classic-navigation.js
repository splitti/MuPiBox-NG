'use strict';
// Desktop sidebar and unsaved-settings navigation guard. This file changes
// presentation and routing only; existing settings endpoints stay authoritative.
const CLASSIC_ICONS={
 start:'<path d="m3 10 9-7 9 7v10a1 1 0 0 1-1 1h-6v-7h-4v7H4a1 1 0 0 1-1-1z"/>',
 box:'<rect x="3" y="3" width="18" height="18" rx="4"/><path d="M3 9h18M9 3v18"/>',
 content:'<path d="M4 14v-3a8 8 0 0 1 16 0v3"/><rect x="3" y="13" width="4" height="8" rx="2"/><rect x="17" y="13" width="4" height="8" rx="2"/>',
 settings:'<path d="M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1.08 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1.08-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82A1.65 1.65 0 0 0 3.17 14H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1.08 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33A1.65 1.65 0 0 0 10 3.17V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1.08 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82A1.65 1.65 0 0 0 20.83 10H21a2 2 0 1 1 0 4h-.09A1.65 1.65 0 0 0 19.4 15Z"/>',
 appearance:'<circle cx="12" cy="12" r="4"/><path d="M12 2v2m0 16v2M4.93 4.93l1.42 1.42m11.3 11.3 1.42 1.42M2 12h2m16 0h2M4.93 19.07l1.42-1.42m11.3-11.3 1.42-1.42"/>',
 network:'<circle cx="5" cy="6" r="2"/><circle cx="19" cy="6" r="2"/><circle cx="12" cy="19" r="2"/><path d="m7 7 4 10m6-10-4 10M7 6h10"/>',
 family:'<path d="M12 22s9-4.5 9-12V5l-9-3-9 3v5c0 7.5 9 12 9 12Z"/><path d="m9 12 2 2 4-4"/>',
 apps:'<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/>',
 hardware:'<rect x="5" y="5" width="14" height="14" rx="2"/><path d="M9 2v3m6-3v3M9 19v3m6-3v3M2 9h3m-3 6h3m14-6h3m-3 6h3"/><rect x="9" y="9" width="6" height="6" rx="1"/>',
 system:'<rect x="3" y="3" width="18" height="14" rx="2"/><path d="M8 21h8m-4-4v4"/>',
 app:'<rect x="6" y="2" width="12" height="20" rx="2"/><path d="M11 18h2"/>',
 chevron:'<path d="m9 18 6-6-6-6"/>',
 favorite:'<path d="m12 2 3.1 6.3 7 1-5.05 4.93 1.2 6.97L12 17.9l-6.25 3.3 1.2-6.97L1.9 9.3l7-1z"/>'
};
function classicIcon(name){
 const svg=document.createElementNS('http://www.w3.org/2000/svg','svg');
 svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('fill','none');svg.setAttribute('stroke','currentColor');svg.setAttribute('stroke-width','1.8');svg.setAttribute('stroke-linecap','round');svg.setAttribute('stroke-linejoin','round');svg.setAttribute('aria-hidden','true');
 svg.innerHTML=CLASSIC_ICONS[name]||'';
 return svg;
}
let classicOpenedSettingsCategory='';
try{classicOpenedSettingsCategory=sessionStorage.getItem('mupibox-admin-settings-category')||''}catch(_e){}
let classicExpandedGroup='';
try{classicExpandedGroup=sessionStorage.getItem('mupibox-admin-open-group')||''}catch(_e){}
if(classicExpandedGroup&&!['content','settings'].includes(classicExpandedGroup))classicExpandedGroup='settings';
// Favorites expand independently of the Content/Settings accordion.
let classicFavoritesExpanded=false;
try{classicFavoritesExpanded=sessionStorage.getItem('mupibox-admin-favorites-expanded')==='1'}catch(_e){}
// Explicitly collapsed nested sections persist across reloads; new sections
// start expanded so their existing direct links do not disappear on upgrade.
let classicCollapsedSubgroups=[];
try{
 const saved=JSON.parse(sessionStorage.getItem('mupibox-admin-collapsed-subgroups')||'[]');
 if(Array.isArray(saved))classicCollapsedSubgroups=saved.filter(key=>typeof key==='string');
}catch(_e){}
function classicGroupRoutes(id){
 const groups=ADMIN_GROUPS;
 if(id==='box')return [...groups.box.routes.filter(item=>item.view==='box'),{view:'tts',subview:'config',label:'nav_tts',fallback:'Text-to-Speech',icon:'A'},...ADMIN_SUBVIEWS.tts.tabs.filter(item=>!['overview','config'].includes(item.id)).map(item=>({view:'tts',subview:item.id,label:item.label,fallback:item.fallback,nested:true}))];
 if(id==='content')return [...groups.content.routes,...ADMIN_SUBVIEWS.providers.tabs.filter(item=>item.id!=='overview').sort((a,b)=>t(a.label,a.fallback).localeCompare(t(b.label,b.fallback),locale,{sensitivity:'base'})).map(item=>({view:'providers',subview:item.id,label:item.label,fallback:item.fallback,icon:item.icon||'•',nested:true}))];
 if(id==='settings')return ADMIN_SETTINGS_CATEGORIES.flatMap(cat=>[
  {categoryHeader:true,label:cat.label,fallback:cat.fallback,view:'settings',subview:cat.id},
  ...cat.routes.map(([view,subview])=>({view,subview,label:ADMIN_SUBVIEWS[view]?.tabs.find(tab=>tab.id===subview)?.label||
    (view==='parental'?'parental_control':view==='smart-home'?'nav_smart_home':view==='mqtt'?'smart_home_mqtt':view==='telegram'?'nav_telegram':'nav_about'),
    fallback:adminSettingRouteLabel(view,subview),nested:false}))
 ]);
 if(id==='hardware')return groups.hardware.routes;
 if(id==='system')return [...ADMIN_SUBVIEWS.system.tabs.map(item=>({view:'system',subview:item.id,label:item.label,fallback:item.fallback})),...ADMIN_SUBVIEWS.maintenance.tabs.map(item=>({view:'maintenance',subview:item.id,label:item.label,fallback:item.fallback})),...groups.system.routes.filter(item=>item.view==='about')];
 return [];
}
function classicChevron(){
 const svg=classicIcon('chevron');
 svg.classList.add('classic-chevron');
 return svg;
}
function classicSidebarLink(route,view,subview){
 const link=document.createElement('button');link.type='button';
 link.className='classic-sidebar-child'+(route.nested?' nested':'');
 const active=route.view===view&&(route.subview===subview||(!route.subview&&!subview));
 if(active){link.classList.add('active');link.setAttribute('aria-current','page')}
 const lbl=document.createElement('span');lbl.className='classic-sidebar-label';
 lbl.textContent=route.name||t(route.label,route.fallback);link.append(lbl);
 link.onclick=()=>navigateAdmin(route.view,route.subview||adminDefaultSubview(route.view));
 return link;
}
// The installed NG version comes from the running backend, not from a
// hard-coded UI build number or an available update's version.
let classicInstalledVersion='';
let classicVersionPromise=null;
function classicVersionParts(version){
 const match=/^(.*)\.(\d{12,14})$/.exec(version);
 return match?{release:match[1],build:match[2]}:{release:version,build:''};
}
function renderClassicVersion(link){
 const version=classicInstalledVersion;
 const parts=classicVersionParts(version);
 const value=link.querySelector('.classic-version-value');
 const build=link.querySelector('.classic-version-build');
 if(value)value.textContent=version?'v'+parts.release:'…';
 const state=typeof quickUpdateState==='string'?quickUpdateState:'unknown';
 const statuses={checking:['admin_version_checking','Prüfe …'],current:['admin_version_current','Aktuell'],available:['admin_version_available','Neue Version'],error:['admin_version_error','Prüfung fehlgeschlagen'],running:['admin_version_running','Update läuft'],unknown:['admin_version_unknown','Nicht geprüft']};
 const [key,fallback]=statuses[state]||statuses.unknown;
 const label=t(key,fallback);
 if(build){build.textContent=label;build.hidden=false}
 link.dataset.updateState=state;
 const caption='MuPiBox NG · '+t('version','Version')+' '+(version||'…')+' · '+label;
 link.title=caption+(state==='available'&&quickUpdateAvailable?.version?' ('+quickUpdateAvailable.version+')':'');
 link.setAttribute('aria-label',caption+' · '+t('nav_updates','Updates'));
}
async function loadClassicVersion(){
 if(classicInstalledVersion)return;
 if(classicVersionPromise)return classicVersionPromise;
 classicVersionPromise=(async()=>{
  try{
   const response=await fetch('/api/health',{cache:'no-store'});
   if(!response.ok)return;
   const data=await response.json();
   if(typeof data.version!=='string'||!data.version.trim())return;
   classicInstalledVersion=data.version.trim();
   const link=document.querySelector('.classic-version-link');
   if(link)renderClassicVersion(link);
  }catch(_error){/* Offline: retain a usable Updates link. */}
 })().finally(()=>{classicVersionPromise=null});
 return classicVersionPromise;
}
// The sidebar is a second view of the same server-side favorites as Start.
// Validate each route against the visible admin taxonomy (including expert mode).
function classicFavoriteRoutes(){
 if(typeof adminDashboardFavorites==='undefined'||!Array.isArray(adminDashboardFavorites))return [];
 const seen=new Set(),visible=[];
 for(const key of adminDashboardFavorites){
  if(typeof key!=='string'||!/^[-a-z0-9]+(?:\/[-a-z0-9]+)?$/i.test(key)||seen.has(key))continue;
  seen.add(key);
  const [view,subview='']=key.split('/');
  if(!adminSettingsRouteAvailable(view,subview)||!adminRouteShown({view,subview}))continue;
  if(view==='tts'&&subview==='voices'&&typeof ttsMode==='function'&&ttsMode()==='online')continue;
  visible.push({view,subview,name:adminSettingsRouteLabel(view,subview)});
 }
 return visible;
}
function renderClassicFavorites(root,view,subview){
 const routes=classicFavoriteRoutes();
 const section=document.createElement('section');section.className='classic-sidebar-group classic-favorites-group';
 const heading=document.createElement('button');heading.type='button';heading.className='classic-sidebar-heading classic-favorites-heading';
 heading.setAttribute('aria-expanded',String(classicFavoritesExpanded));
 heading.setAttribute('aria-controls','classic-favorites-list');
 heading.append(classicIcon('favorite'));
 const label=document.createElement('span');label.className='classic-sidebar-label';label.textContent=t('admin_sidebar_favorites','Favoriten');heading.append(label);
 const count=document.createElement('span');count.className='classic-favorites-count';count.textContent=String(routes.length);count.setAttribute('aria-hidden','true');heading.append(count,classicChevron());
 heading.onclick=()=>{
  classicFavoritesExpanded=!classicFavoritesExpanded;
  try{sessionStorage.setItem('mupibox-admin-favorites-expanded',classicFavoritesExpanded?'1':'0')}catch(_e){}
  renderClassicSidebar(view,subview);
  root.querySelector('.classic-favorites-heading')?.focus();
 };
 section.append(heading);
 const list=document.createElement('div');list.id='classic-favorites-list';list.className='classic-sidebar-children classic-favorites-list';list.hidden=!classicFavoritesExpanded;
 list.setAttribute('role','region');list.setAttribute('aria-label',t('admin_sidebar_favorites','Favoriten'));
 if(routes.length>5)list.tabIndex=0;
 for(const route of routes){
  const entry=document.createElement('div');entry.className='classic-sidebar-entry';
  const link=classicSidebarLink(route,view,subview);link.title=route.name;
  entry.append(link);list.append(entry);
 }
 if(!routes.length){
  const empty=document.createElement('p');empty.className='classic-favorites-empty';
  empty.textContent=t('admin_sidebar_favorites_empty','Noch keine Favoriten. Einstellungen über den Stern markieren.');
  list.append(empty)
 }
 const add=document.createElement('button');add.type='button';add.className='classic-favorites-add';
 add.textContent='+ '+t('admin_sidebar_favorites_add','Auf Start hinzufügen');
 add.onclick=()=>navigateAdmin('quick','');
 list.append(add);section.append(list);root.append(section)
}
function renderClassicSidebar(view,subview=''){
 const host=document.getElementById('admin-nav');if(!host)return;
 let root=host.querySelector('.classic-sidebar');
 if(!root){root=document.createElement('div');root.className='classic-sidebar';host.prepend(root)}
 root.replaceChildren();
 const brand=document.createElement('div');brand.className='classic-sidebar-brand';
 const logo=document.createElement('img');logo.src='/admin/assets/mupi-loading-wordmark.png';logo.alt='MuPiBox';logo.width=1009;logo.height=175;brand.append(logo);
 const versionLink=document.createElement('button');versionLink.type='button';versionLink.className='classic-version-link';
 const versionTag=document.createElement('span');versionTag.className='classic-version-tag';versionTag.textContent='NG';
 const versionText=document.createElement('span');versionText.className='classic-version-text';
 const versionValue=document.createElement('span');versionValue.className='classic-version-value';
 const versionBuild=document.createElement('span');versionBuild.className='classic-version-build';
 versionText.append(versionValue,versionBuild);
 const versionArrow=document.createElement('span');versionArrow.className='classic-version-arrow';versionArrow.textContent='↗';versionArrow.setAttribute('aria-hidden','true');
 versionLink.append(versionTag,versionText,versionArrow);
 versionLink.onclick=()=>navigateAdmin('maintenance','updates');
 renderClassicVersion(versionLink);
 brand.append(versionLink);
 root.append(brand);
 void loadClassicVersion();
 const currentGroup=view==='quick'?'':adminGroupForRoute(view,subview);
 if(!classicExpandedGroup&&currentGroup)classicExpandedGroup=currentGroup;
 const start=document.createElement('button');start.type='button';
 start.className='classic-start'+(view==='quick'?' active':'');
 start.append(classicIcon('start'),document.createTextNode(t('admin_sidebar_start','Start')));
 start.onclick=()=>navigateAdmin('quick','');root.append(start);
 renderClassicFavorites(root,view,subview);
 for(const id of ['content','settings']){
  const group=ADMIN_GROUPS[id];const expanded=classicExpandedGroup===id;
  const item=document.createElement('section');item.className='classic-sidebar-group'+(id==='settings'?' classic-settings-group':'');
  const button=document.createElement('button');button.type='button';button.className='classic-sidebar-heading'+(currentGroup===id?' selected':'');button.dataset.group=id;button.setAttribute('aria-expanded',String(expanded));
  button.append(classicIcon(id));
  const label=document.createElement('span');label.className='classic-sidebar-label';label.textContent=t(group.label,group.fallback);button.append(label);
  button.append(classicChevron());
  button.onclick=()=>{
   classicExpandedGroup=expanded?'':id;
   if(id==='settings'&&!expanded){navigateAdmin('settings','')}
   try{sessionStorage.setItem('mupibox-admin-open-group',classicExpandedGroup)}catch(_e){}
   renderClassicSidebar(view,subview);
  };
  item.append(button);
  if(expanded){
   const children=document.createElement('div');children.className='classic-sidebar-children';
   const routes=classicGroupRoutes(id).filter(route=>!(route.view==='tts'&&route.subview==='voices'&&typeof ttsMode==='function'&&ttsMode()==='online')&&adminRouteShown(route,view,subview));
   if(id==='settings'){
    const activeCategory=adminSettingsCategoryForRoute(view,subview)?.id||
       (view==='settings'?subview:'');
    const expandedCategory=classicOpenedSettingsCategory||activeCategory;
    for(const category of ADMIN_SETTINGS_CATEGORIES){
     const block=document.createElement('div');
     block.className='classic-settings-section';
     const expanded=expandedCategory===category.id;
     const selected=category.id===activeCategory;
     const subtree=document.createElement('div');
     subtree.className='classic-sidebar-subtree classic-settings-subtree';
     subtree.id='classic-settings-subtree-'+category.id;
     subtree.hidden=!expanded;

     // Make the entire category row a single compact, keyboard-accessible
     // target. The chevron belongs to the label instead of appearing as a
     // disconnected second button below it.
     const categoryButton=document.createElement('button');
     categoryButton.type='button';
     categoryButton.className='classic-settings-category'+(selected?' active':'');
     categoryButton.setAttribute('aria-expanded',String(expanded));
     categoryButton.setAttribute('aria-controls',subtree.id);
     categoryButton.setAttribute('aria-label',t(category.label,category.fallback));
     if(view==='settings'&&subview===category.id)categoryButton.setAttribute('aria-current','page');
     const text=document.createElement('span');
     text.className='classic-settings-category-label';
     text.textContent=t(category.label,category.fallback);
     categoryButton.append(text,classicChevron());
     categoryButton.onclick=()=>{
      classicOpenedSettingsCategory=expanded?'none':category.id;
      try{sessionStorage.setItem('mupibox-admin-settings-category',classicOpenedSettingsCategory)}catch(_e){}
      if(!expanded)navigateAdmin('settings',category.id);
      else renderClassicSidebar(view,subview);
     };
     block.append(categoryButton);
     for(const [childView,childSubview] of category.routes){
      // TTS is a fourth-level grouping under Box & Bedienung. Keep every
      // existing #tts/* route; only the presentation is hierarchical.
      if(childView==='tts'){
       if(childSubview!=='config')continue;
       const ttsSubgroup=adminSettingsSubgroupForRoute(childView,childSubview);
       const groupRow=document.createElement('div');
       groupRow.className='classic-sidebar-entry classic-settings-tts-group';
       const groupButton=document.createElement('button');
       groupButton.type='button';groupButton.className='classic-settings-tts-toggle';
       const ttsChildren=category.routes.filter(([v,tab])=>v==='tts'&&
        !(tab==='voices'&&typeof ttsMode==='function'&&ttsMode()==='online'));
       const anyActive=childView===view;
       const groupOpen=anyActive||!classicCollapsedSubgroups.includes('settings/tts');
       const ttsSubtree=document.createElement('div');
       ttsSubtree.className='classic-settings-tts-subtree';
       ttsSubtree.id='classic-settings-tts-subtree';
       ttsSubtree.hidden=!groupOpen;
       groupButton.setAttribute('aria-expanded',String(groupOpen));
       groupButton.setAttribute('aria-controls',ttsSubtree.id);
       const title=document.createElement('span');title.className='classic-sidebar-label';
       title.textContent=t(ttsSubgroup.label,ttsSubgroup.fallback);
       groupButton.append(title,classicChevron());
       groupButton.onclick=()=>{
        const key='settings/tts';
        classicCollapsedSubgroups=groupOpen
         ?[...classicCollapsedSubgroups.filter(entry=>entry!==key),key]
         :classicCollapsedSubgroups.filter(entry=>entry!==key);
        try{sessionStorage.setItem('mupibox-admin-collapsed-subgroups',JSON.stringify(classicCollapsedSubgroups))}catch(_e){}
        renderClassicSidebar(view,subview);
       };
       groupRow.append(groupButton);
       for(const [v,tab] of ttsChildren){
        const route={view:v,subview:tab};
        if(!adminRouteShown(route,view,subview))continue;
        route.label=ADMIN_SUBVIEWS[v]?.tabs.find(item=>item.id===tab)?.label;
        route.fallback=adminSettingRouteLabel(v,tab);
        const subEntry=document.createElement('div');
        subEntry.className='classic-sidebar-entry';
        subEntry.append(classicSidebarLink(route,view,subview));
        ttsSubtree.append(subEntry);
       }
       groupRow.append(ttsSubtree);subtree.append(groupRow);
       continue;
      }
      const route={view:childView,subview:childSubview};
      if(childView==='system'&&childSubview==='terminal'&&!adminExpertMode())continue;
      if(!adminRouteShown(route,view,subview))continue;
      const child=document.createElement('div');child.className='classic-sidebar-entry';
      route.label=ADMIN_SUBVIEWS[childView]?.tabs.find(tab=>tab.id===childSubview)?.label||
        (childView==='parental'?'parental_control':childView==='smart-home'?'nav_smart_home':childView==='mqtt'?'smart_home_mqtt':childView==='telegram'?'nav_telegram':'nav_about');
      route.fallback=adminSettingRouteLabel(childView,childSubview);
      child.append(classicSidebarLink(route,view,subview));subtree.append(child);
     }
     block.append(subtree);children.append(block)
    }
   }else{
   for(let i=0;i<routes.length;i++){
    const route=routes[i];
    if(route.categoryHeader){
     const category=document.createElement('button');category.type='button';
     const activeCategory=(view==='settings'&&subview===route.subview)||
       adminSettingsCategoryForRoute(view,subview)?.id===route.subview;
     category.className='classic-settings-category'+(activeCategory?' active':'');
     category.textContent=t(route.label,route.fallback);
     category.onclick=()=>navigateAdmin('settings',route.subview);
     const heading=document.createElement('div');heading.className='classic-settings-category-head';heading.append(category);
     children.append(heading);continue
    }

    const hasNested=!route.nested&&routes[i+1]?.nested;
    const entry=document.createElement('div');entry.className='classic-sidebar-entry';
    const link=classicSidebarLink(route,view,subview);
    if(!hasNested){entry.append(link);children.append(entry);continue}
    // A page with children stays independently navigable. Its chevron only
    // toggles visibility and never changes routes or submits settings.
    const key=id+'/'+route.view;
    const open=!classicCollapsedSubgroups.includes(key);
    const heading=document.createElement('div');heading.className='classic-sidebar-parent';
    const subtree=document.createElement('div');subtree.className='classic-sidebar-subtree';
    subtree.id='classic-subtree-'+id+'-'+route.view;
    subtree.hidden=!open;
    const toggle=document.createElement('button');toggle.type='button';toggle.className='classic-nested-toggle';
    toggle.setAttribute('aria-expanded',String(open));toggle.setAttribute('aria-controls',subtree.id);
    const toggleText={de:'Unterpunkte ein- oder ausklappen: ',en:'Toggle subpages: ',es:'Mostrar u ocultar subpáginas: ',fr:'Afficher ou masquer les sous-pages : ',it:'Mostra o nascondi sottopagine: ',nl:'Subpagina’s in- of uitklappen: ',sv:'Visa eller dölj undersidor: '};
    toggle.setAttribute('aria-label',(toggleText[locale]||toggleText.en)+t(route.label,route.fallback));
    toggle.append(classicChevron());
    toggle.onclick=()=>{
     classicCollapsedSubgroups=open?[...classicCollapsedSubgroups,key]:classicCollapsedSubgroups.filter(value=>value!==key);
     try{sessionStorage.setItem('mupibox-admin-collapsed-subgroups',JSON.stringify(classicCollapsedSubgroups))}catch(_e){}
     renderClassicSidebar(view,subview);
     root.querySelector('[aria-controls="'+subtree.id+'"]')?.focus();
    };
    heading.append(link,toggle);entry.append(heading);
    while(routes[i+1]?.nested){
     const nested=document.createElement('div');nested.className='classic-sidebar-entry';
     nested.append(classicSidebarLink(routes[++i],view,subview));subtree.append(nested);
    }
    entry.append(subtree);children.append(entry);
   }
   }
   item.append(children);
  }
  root.append(item);
 }
 const app=document.createElement('button');app.type='button';
 app.className='classic-app-standalone'+(view==='box'&&subview==='app'?' active':'');
 app.append(classicIcon('app'));
 const appTitle=document.createElement('span');appTitle.textContent=t('app_pairing_title','MuPiBox App');
 app.append(appTitle);
 app.onclick=()=>navigateAdmin('box','app');
 root.append(app);
 root.append(adminExpertToggle());
}

// Scope-based dirtiness: the saved server settings remain untouched until an
// explicit scope save succeeds. In particular, never submit all form fields.
const adminDirtyScopes=new Set();
const adminScopeBaselines=new Map();
const adminImmediateFields=new Set([
 'admin_language','ui_size','content_display_mode','rfid_enabled','bluetooth_enabled',
 'gallery_enabled','gallery_slideshow_interval_seconds','gallery_slideshow_motion','gallery_portrait_zoom',
 'screensaver_style','screensaver_gallery_album','screensaver_color_mode','screensaver_background',
 'screensaver_color','screensaver_pixel_size','screensaver_length','screensaver_speed_ms',
 'screensaver_turbo_enabled','screensaver_turbo_chance',
 // Status-strip visibility is an immediate save via the status-icons scope.
 'status_icon_volume','status_icon_wifi','status_icon_bluetooth','status_icon_battery','status_icon_clock'
]);
// Fields with a save button of their own do not belong to the section around
// them: each button is a unit of its own, so saving it clears its warning and
// "save and switch" really saves what was typed there.
const adminOwnSaves={
 'spotify-save-client-id':{fields:['spotify-client-id'],save:()=>queueSettingsMutation(saveSpotifyClientID)},
 'spotify-save-client-secret':{fields:['spotify-client-secret'],save:()=>saveSpotifyClientSecret()},
 'spotify-save-soloist-key':{fields:['spotify-soloist-api-key'],save:()=>saveSpotifySoloistKey()},
 'spotify-sync-save':{fields:['spotify-sync-enabled','spotify-sync-prefix','spotify-sync-row','spotify-sync-audiobook-row','spotify-sync-albums','spotify-sync-explicit-ids','spotify-sync-pinned-albums','spotify-sync-artist-subscriptions','spotify-sync-interval'],save:()=>saveSpotifySmartSync()},
 'jellyfin-save-token':{fields:['jellyfin-token'],save:()=>saveExternalProviderToken('jellyfin')},
 'jellyfin-login':{fields:['jellyfin-login-name','jellyfin-login-password'],save:()=>loginJellyfin()},
 'music-assistant-save-token':{fields:['music-assistant-token'],save:()=>saveExternalProviderToken('music-assistant')},
 'gallery-immich-save-key':{fields:['gallery-immich-key'],save:()=>saveGalleryImmichKey()},
 'touch-sleep-save':{fields:['touch-sleep-enabled','touch-sleep-pin','touch-sleep-clear','touch-sleep-default-action','touch-sleep-remember','touch-sleep-fade'],save:()=>saveTouchSleepSettings()}
};
// Searches, pickers for an action button, pasted callback addresses and chosen
// upload files are not settings: nothing to save, nothing to warn about.
const adminViewFields=new Set([
 'spotify-auth-paste','audible-auth-paste','spotify-subs-query','ma-album-search',
 'listening-history-profile','listening-history-filter','listening-history-item',
 'local-album-search','local-album-only-overrides','theme-preview-orientation',
 'custom-theme-export-name','custom-theme-export-id','app-background-file',
 'system-sound-upload-name','system-sound-upload-event','system-sound-upload-file','system-sound-custom-list',
 'battery-sound-upload-name','battery-sound-upload-file','battery-sound-custom-list',
 'battery-history-range','battery-history-metric','rfid-candidates','rfid-reader-type',
 'gallery-local-root','gallery-nas-root','parental-sleep-minutes','parental-sleep-action'
]);
function adminOwnScope(element){
 const id=element?.id;if(!id)return '';
 const button=Object.keys(adminOwnSaves).find(key=>adminOwnSaves[key].fields.includes(id));
 return button?'own:'+button:'';
}
let adminAcceptedHash=location.hash||'#quick';
let adminPendingHash='';
let adminDialogBusy=false;
function adminScopeButtons(scope){
 if(scope.startsWith('own:'))return [document.getElementById(scope.slice(4))].filter(Boolean);
 if(scope==='samba')return [...document.querySelectorAll('#save-samba')];
 return [...document.querySelectorAll('.scoped-settings-save')].filter(b=>b.dataset.settingsScope===scope);
}
function adminControlScope(element){
 if(!(element instanceof Element))return '';
 const own=adminOwnScope(element);if(own)return own;
 // A page whose one save button covers several sections.
 const page=element.closest('[data-admin-scope]');if(page)return page.dataset.adminScope;
 const fieldset=element.closest('fieldset');
 if(!fieldset||!element.closest('#settings-form'))return '';
 let node=fieldset;
 while(node){
  if(node.querySelector(':scope .scoped-settings-save')){
   const button=node.querySelector('.scoped-settings-save');
   if(button)return button.dataset.settingsScope||'';
  }
  if(node.querySelector(':scope #save-samba'))return 'samba';
  node=node.parentElement?.closest('fieldset')||null;
 }
 return '';
}
function adminIsImmediateControl(element){
 // View-only controls (e.g. sorting/filtering the plugin catalog) must never
 // become part of a settings snapshot or trigger the unsaved-changes dialog.
 return !!element&&(adminImmediateFields.has(element.name||element.id)||
  adminViewFields.has(element.id)||
  element.matches?.('[data-status-icon]')||!!element.closest?.('[data-admin-no-dirty]'));
}
function adminScopeSnapshot(scope){
 const fields=[];
 if(scope.startsWith('own:')){
  for(const id of adminOwnSaves[scope.slice(4)].fields){
   const input=document.getElementById(id);
   if(input)fields.push([id,input.type==='checkbox'?input.checked:input.value]);
  }
  return JSON.stringify(fields);
 }
 for(const button of adminScopeButtons(scope)){
  const root=button.closest('[data-admin-scope]')||button.closest('fieldset')||button.parentElement;
  if(!root)continue;
  for(const input of root.querySelectorAll('input,select,textarea')){
   if(input.type==='button'||input.type==='submit'||input.type==='hidden'||adminIsImmediateControl(input)||adminOwnScope(input))continue;
   const name=input.name||input.id||String(fields.length);
   // DOM values rather than server objects preserve unsaved UI changes without
   // copying credentials into storage or comparing against secrets on disk.
   fields.push([name,input.type==='checkbox'||input.type==='radio'?input.checked:input.value]);
  }
 }
 return JSON.stringify(fields);
}
function adminResetDirtyBaselines(){
 if(!document.getElementById('settings-form'))return;
 adminScopeBaselines.clear();adminDirtyScopes.clear();
 const scopes=new Set([...document.querySelectorAll('.scoped-settings-save')].map(b=>b.dataset.settingsScope));
 scopes.add('network-adapter');scopes.add('samba');
 for(const button of Object.keys(adminOwnSaves))scopes.add('own:'+button);
 for(const scope of scopes)adminScopeBaselines.set(scope,adminScopeSnapshot(scope));
 adminUpdateDirtyBar();
}
function adminScopeSaved(scope){
 // Saving one scope must not clear a separate dirty scope.
 adminScopeBaselines.set(scope,adminScopeSnapshot(scope));
 adminDirtyScopes.delete(scope);
 adminUpdateDirtyBar();
}
function adminMarkScope(scope){
 if(!scope)return;
 if(!adminScopeBaselines.has(scope))adminScopeBaselines.set(scope,adminScopeSnapshot(scope));
 if(adminScopeSnapshot(scope)!==adminScopeBaselines.get(scope))adminDirtyScopes.add(scope);
 else adminDirtyScopes.delete(scope);
 adminUpdateDirtyBar();
}
function adminUpdateDirtyBar(){
 const bar=document.getElementById('admin-save-bar');if(!bar)return;
 bar.hidden=adminDirtyScopes.size===0;
 const caption=document.getElementById('admin-dirty-section');
 if(caption){
  caption.textContent=[...new Set([...adminDirtyScopes].map(scope=>{
   const button=adminScopeButtons(scope)[0];return (button?.closest('fieldset')?.querySelector(':scope>legend')||button?.closest('[data-admin-scope]')?.querySelector('h1'))?.textContent?.trim()||scope;
  }))].join(' · ');
 }
 if(typeof renderAdminPersistentSave==='function')renderAdminPersistentSave();
}
function adminHasUnsavedSettings(){return adminDirtyScopes.size>0;}
function adminBeforeRouteChange(hash){
 if(hash===location.hash||!adminHasUnsavedSettings())return true;
 adminOpenUnsavedDialog(hash);return false;
}
function adminHandleHashChange(hash){
 if(!adminHasUnsavedSettings()||hash===adminAcceptedHash)return true;
 // Browser back/forward already updated the URL: restore the current URL
 // without creating another history entry until the user decides.
 history.replaceState(null,'',adminAcceptedHash);
 adminOpenUnsavedDialog(hash);return false;
}
function adminConfirmActiveRoute(hash){adminAcceptedHash=hash||'#quick';}
function adminOpenUnsavedDialog(hash){
 const dialog=document.getElementById('admin-unsaved-dialog');if(!dialog)return;
 adminPendingHash=hash;
 const description=dialog.querySelector('p');if(description)description.textContent=t('admin_dirty_message','Du hast Einstellungen geändert. Möchtest du diese vor dem Seitenwechsel speichern?');
 if(!dialog.open)dialog.showModal();
}
async function adminSaveDirtyScopes(){
 for(const scope of [...adminDirtyScopes]){
  if(scope.startsWith('own:')){
   if(await adminOwnSaves[scope.slice(4)].save()!==true){
    // The reason is shown behind this dialog: say where to look.
    const dialog=document.getElementById('admin-unsaved-dialog');
    if(dialog?.open)dialog.querySelector('p').textContent=t('admin_dirty_manual','Bitte diese Änderung zuerst mit der Schaltfläche im Bereich speichern.');
    return false;
   }
   continue;
  }
  if(!adminScopeButtons(scope).some(b=>b.classList.contains('scoped-settings-save'))){
   // Separate Wi-Fi/Samba APIs need their own explicit apply flow; never
   // pretend that these unsafe operations have succeeded.
   const button=adminScopeButtons(scope)[0];
   const text=t('admin_dirty_manual','Bitte diese Änderung zuerst mit der Schaltfläche im Bereich speichern.');
   const dialog=document.getElementById('admin-unsaved-dialog');
   if(dialog?.open)dialog.querySelector('p').textContent=text;
   else{button?.focus();message(text,true)}
   return false;
  }
  const button=adminScopeButtons(scope).find(b=>b.classList.contains('scoped-settings-save'));
  const ok=await persistSettingsScope(scope,button,false);
  if(ok!==true)return false;
 }
 return !adminHasUnsavedSettings();
}
function adminDiscardAndNavigate(target){
 adminDirtyScopes.clear();adminScopeBaselines.clear();
 // A full reload is intentional: complex theme/parental/idle editors keep JS
 // state outside form controls. Rehydrating from SQLite avoids partial resets.
 if(target)history.replaceState(null,'',target);
 location.reload();
}
function adminSetupDirtyGuard(){
 const form=document.getElementById('settings-form'),dialog=document.getElementById('admin-unsaved-dialog');
 if(!form||!dialog)return;
 // Values also arrive later from the box. Until the user changes something,
 // what is shown right before the next interaction is what is saved.
 function baselineFromEvent(event){
  const scope=adminControlScope(event.target.closest?.('label')?.control||event.target);
  if(scope&&!adminDirtyScopes.has(scope))adminScopeBaselines.set(scope,adminScopeSnapshot(scope));
 }
 form.addEventListener('focusin',baselineFromEvent);
 form.addEventListener('pointerdown',baselineFromEvent);
 form.addEventListener('input',event=>{
  if(!event.isTrusted||adminIsImmediateControl(event.target))return;
  adminMarkScope(adminControlScope(event.target));
 });
 form.addEventListener('change',event=>{
  if(!event.isTrusted||adminIsImmediateControl(event.target))return;
  adminMarkScope(adminControlScope(event.target));
 });
 form.addEventListener('click',event=>{
  if(!event.isTrusted||!event.target.closest('button,[data-player-mode-choice],[data-content-display-choice],[data-mini-player-size]'))return;
  // A click on an instant-saved checkbox must not create a second dirty scope.
  if(adminIsImmediateControl(event.target)||event.target.closest('[data-status-icon]'))return;
  // A "remove" button is already gone with its row when this runs.
  const scope=adminControlScope(event.composedPath().find(node=>node instanceof Element&&node.isConnected));
  if(scope)queueMicrotask(()=>adminMarkScope(scope));
 });
 document.getElementById('admin-dirty-save')?.addEventListener('click',()=>void adminSaveDirtyScopes());
 document.getElementById('admin-dirty-discard')?.addEventListener('click',()=>adminDiscardAndNavigate(''));
 document.getElementById('admin-unsaved-stay')?.addEventListener('click',()=>{adminPendingHash='';dialog.close()});
 document.getElementById('admin-unsaved-discard')?.addEventListener('click',()=>{
  const target=adminPendingHash;adminPendingHash='';dialog.close();adminDiscardAndNavigate(target);
 });
 document.getElementById('admin-unsaved-save')?.addEventListener('click',async()=>{
  if(adminDialogBusy)return;adminDialogBusy=true;
  const button=document.getElementById('admin-unsaved-save');button.disabled=true;
  try{
   if(await adminSaveDirtyScopes()){
    const target=adminPendingHash;adminPendingHash='';dialog.close();
    if(target)location.hash=target;
   }
  }finally{adminDialogBusy=false;button.disabled=false}
 });
 window.addEventListener('beforeunload',event=>{
  if(!adminHasUnsavedSettings())return;
  event.preventDefault();event.returnValue='';
 });
}
adminSetupDirtyGuard();

// Optional wide-desktop page outline. It navigates within the active page,
// never touches configuration or changes the admin route.
function renderClassicPageOutline(view,subview){
 const main=document.getElementById('admin-main');if(!main)return;
 let aside=document.getElementById('admin-page-outline');
 if(!aside){aside=document.createElement('aside');aside.id='admin-page-outline';aside.className='admin-page-outline';aside.setAttribute('aria-label',t('admin_page_outline','Auf dieser Seite'));main.append(aside)}
 aside.replaceChildren();
 if(view==='quick'||view==='navigation'){aside.hidden=true;return}
 const active=document.querySelector('[data-admin-view="'+view+'"]');
 const fields=[...(active?.querySelectorAll(':scope > fieldset:not([hidden])')||[])].filter(item=>!item.hidden&&(item.dataset.adminSubview===subview));
 if(fields.length<2){aside.hidden=true;return}
 aside.hidden=false;
 const title=document.createElement('strong');title.textContent=t('admin_page_outline','Auf dieser Seite');aside.append(title);
 for(const target of fields){
  const legend=target.querySelector(':scope > legend');if(!legend)continue;
  const link=document.createElement('button');link.type='button';link.textContent=legend.textContent.trim();
  link.onclick=()=>target.scrollIntoView({behavior:'smooth',block:'start'});
  aside.append(link);
 }
}
