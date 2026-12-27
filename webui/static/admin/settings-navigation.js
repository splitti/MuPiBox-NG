'use strict';
// A single settings taxonomy sits above existing NG pages. We deliberately
// retain old #box/*, #network/*, #hardware/* URLs and their save scopes.
let adminDashboardFavorites=[];
let adminDashboardLoaded=false;
let adminDashboardSavePending=false;
function adminSettingsRouteLabel(view,subview=''){
 return adminSettingRouteLabel(view,subview);
}
function adminSettingsRouteAvailable(view,subview=''){
 return !!document.querySelector('[data-admin-view="'+view+'"]') &&
  (!ADMIN_SUBVIEWS[view]||ADMIN_SUBVIEWS[view].tabs.some(tab=>tab.id===subview));
}
function adminSettingsCategoryTitle(category){return t(category.label,category.fallback)}
function adminSettingsButton(label,description,callback,className=''){
 const button=document.createElement('button');button.type='button';
 button.className='admin-settings-tile '+className;
 const title=document.createElement('strong');title.textContent=label;
 const hint=document.createElement('span');hint.textContent=description;
 const arrow=document.createElement('span');arrow.textContent='›';arrow.setAttribute('aria-hidden','true');
 button.append(title,hint,arrow);button.onclick=callback;return button
}
function renderAdminSettingsLanding(categoryID=''){
 const root=$('admin-settings-categories');if(!root)return;
 const category=ADMIN_SETTINGS_CATEGORIES.find(item=>item.id===categoryID);
 $('admin-settings-heading').textContent=category?adminSettingsCategoryTitle(category):t('nav_group_settings','Einstellungen');
 $('admin-settings-description').textContent=category
  ?t('settings_category_hint','Wähle eine Einstellung, um sie zu bearbeiten.')
  :t('settings_home_hint','Alle Einstellungen nach Themen sortiert. Provider bleiben unter Inhalte.');
 root.replaceChildren();
 if(!category){
  for(const item of ADMIN_SETTINGS_CATEGORIES){
   const title=adminSettingsCategoryTitle(item);
   const visibleCount=item.routes.filter(([view,subview])=>
    adminSettingsRouteAvailable(view,subview)&&adminRouteShown({view,subview})&&
    !(view==='tts'&&subview==='voices'&&typeof ttsMode==='function'&&ttsMode()==='online')).length;
   root.append(adminSettingsButton(title,
    t('settings_category_count','{count} Bereiche').replace('{count}',visibleCount),
    ()=>navigateAdmin('settings',item.id),'category'));
  }
 }else for(const [view,subview] of category.routes){
  if(view==='tts'){
   if(subview!=='config')continue;
   const group=document.createElement('details');group.className='admin-settings-tts-group';
   const summary=document.createElement('summary');
   summary.textContent=t('nav_box_tts_group','Text-to-Speech (TTS)');
   group.append(summary);
   if(adminCurrentRoute().view==='tts')group.open=true;
   for(const [childView,childTab] of category.routes.filter(([v])=>v==='tts')){
    if(childTab==='voices'&&typeof ttsMode==='function'&&ttsMode()==='online')continue;
    if(!adminSettingsRouteAvailable(childView,childTab)||
       !adminRouteShown({view:childView,subview:childTab}))continue;
    group.append(adminSettingsButton(adminSettingsRouteLabel(childView,childTab),
      t('dashboard_open_setting','Einstellung öffnen'),()=>navigateAdmin(childView,childTab)));
   }
   root.append(group);continue;
  }
  if(!adminSettingsRouteAvailable(view,subview)||!adminRouteShown({view,subview}))continue;
  if(view==='tts'&&subview==='voices'&&typeof ttsMode==='function'&&ttsMode()==='online')continue;
  const route={view,subview};
  if(!adminRouteShown(route,view,subview))continue;
  root.append(adminSettingsButton(adminSettingsRouteLabel(view,subview),
    t('dashboard_open_setting','Einstellung öffnen'),
    ()=>navigateAdmin(view,subview)));
 }
}
function adminBreadButton(label,callback,current=false){
 const el=document.createElement(current?'span':'button');
 el.textContent=label;
 if(!current){el.type='button';el.onclick=callback}
 else el.setAttribute('aria-current','page');
 return el
}
function renderAdminPath(view,subview=''){
 const root=$('admin-breadcrumb'),host=$('admin-route-pin');
 if(!root||!host)return;
 root.replaceChildren();
 host.hidden=true;
 if(view==='quick'){root.hidden=true;return}
 if(view==='box'&&subview==='app'){
  root.hidden=false;
  root.append(adminBreadButton(t('app_pairing_title','MuPiBox App'),null,true));
  return
 }
 root.hidden=false;
 const parts=[];
 if(view==='navigation'||view==='providers'||view==='library-browser'){
  parts.push([t('nav_group_content','Inhalte'),()=>navigateAdmin('navigation','')]);
  if(view==='providers'){
   parts.push([t('nav_providers','Provider & Dienste'),()=>navigateAdmin('providers','overview')]);
   if(subview&&subview!=='overview')parts.push([adminSettingsRouteLabel(view,subview),null])
  }else if(view==='library-browser')parts.push([t('nav_library_browser','Bibliothek'),null]);
  else parts.push([t('nav_content','Medien & Kategorien'),null])
 }else{
  parts.push([t('nav_group_settings','Einstellungen'),()=>navigateAdmin('settings','')]);
  const category= view==='settings'
   ? ADMIN_SETTINGS_CATEGORIES.find(item=>item.id===subview)
   : adminSettingsCategoryForRoute(view,subview);
  if(category)parts.push([adminSettingsCategoryTitle(category),
   view==='settings'?null:()=>navigateAdmin('settings',category.id)]);
  if(view!=='settings')parts.push([adminSettingsRouteLabel(view,subview),null])
 }
 parts.forEach(([label,callback],index)=>{
  if(index){const sep=document.createElement('span');sep.className='admin-breadcrumb-separator';sep.textContent='›';sep.setAttribute('aria-hidden','true');root.append(sep)}
  root.append(adminBreadButton(label,callback,index===parts.length-1))
 });
 const key=adminPageRoute(view,subview);
 const canPin=(view!=='settings'&&view!=='quick'&&view!=='navigation'&&
   !!adminSettingsCategoryForRoute(view,subview)) ||
   (view==='providers'&&!!subview&&subview!=='overview');
 host.hidden=!canPin;
 if(canPin)renderAdminPinButton(view,subview)
}
function renderAdminPinButton(view,subview){
 const button=$('admin-route-pin-toggle');
 if(!button)return;
 const key=adminPageRoute(view,subview),isPinned=adminDashboardFavorites.includes(key);
 button.disabled=adminDashboardSavePending;
 button.setAttribute('aria-pressed',String(isPinned));
 button.textContent=(isPinned?'★ ':'☆ ')+t(isPinned?'dashboard_unpin':'dashboard_pin',
  isPinned?'Vom Dashboard entfernen':'Im Dashboard merken');
 button.onclick=()=>void toggleAdminFavorite(key)
}
async function loadAdminDashboard(force=false){
 if(!force&&adminDashboardLoaded){renderAdminDashboardPins();return}
 try{
  const data=await request('/api/admin/dashboard/favorites');
  // The former page "Wi-Fi & adapters" is the status page now.
  adminDashboardFavorites=Array.isArray(data.routes)?[...new Set(data.routes.map(key=>key==='network/wifi'?'network/overview':key))]:[];
  adminDashboardLoaded=true;renderAdminDashboardPins();
  const route=adminCurrentRoute();renderAdminPath(route.view,route.subview)
  if(typeof loadDashboardWidgetLayout==='function')void loadDashboardWidgetLayout();
  if(typeof renderDashboardAddPicker==='function')renderDashboardAddPicker();
 }catch(error){
  console.warn('Dashboard favorites unavailable:',error);
  $('admin-dashboard-empty').textContent=t('dashboard_pins_unavailable','Favoriten konnten nicht geladen werden.')
 }
}
function renderAdminDashboardPins(){
 const root=$('admin-dashboard-pins');if(!root)return;
 const editing=$('dashboard-customize-toggle')?.getAttribute('aria-pressed')==='true';
 root.replaceChildren();
 for(const key of adminDashboardFavorites){
  const [view,subview='']=key.split('/');
  if(!adminSettingsRouteAvailable(view,subview)||!adminRouteShown({view,subview}))continue;
  const group=view==='providers'?null:adminSettingsCategoryForRoute(view,subview);
  const title=adminSettingsRouteLabel(view,subview);
  const container=document.createElement('div');
  container.className='admin-dashboard-pin';container.dataset.route=key;container.setAttribute('role','listitem');
  const open=document.createElement('button');open.type='button';open.className='admin-dashboard-pin-open';
  const caption=document.createElement('strong');caption.textContent=title;
  const hint=document.createElement('small');hint.textContent=group?adminSettingsCategoryTitle(group):t('nav_providers','Provider & Dienste');
  open.append(caption,hint);open.onclick=()=>navigateAdmin(view,subview);
  container.append(open);
  if(editing){
   const controls=document.createElement('div');controls.className='dashboard-pin-edit';
   const grip=document.createElement('span');grip.className='dashboard-grip';grip.textContent='⠿';
   grip.draggable=!adminDashboardSavePending;grip.title='Ziehen, um zu sortieren';grip.setAttribute('aria-hidden','true');
   grip.addEventListener('dragstart',event=>{event.dataTransfer.setData('text/plain',key);event.dataTransfer.effectAllowed='move';container.classList.add('is-dragging')});
   grip.addEventListener('dragend',()=>container.classList.remove('is-dragging'));
   controls.append(grip);
   for(const [symbol,direction] of [['↑',-1],['↓',1]]){
    const index=adminDashboardFavorites.indexOf(key);
    const move=document.createElement('button');move.type='button';move.textContent=symbol;
    move.title=direction<0?'Nach vorne verschieben':'Nach hinten verschieben';
    move.setAttribute('aria-label',move.title+': '+title);
    move.disabled=adminDashboardSavePending||(direction<0?index===0:index===adminDashboardFavorites.length-1);
    move.onclick=()=>void moveAdminDashboardFavorite(key,direction);
    controls.append(move);
   }
   container.append(controls);
   container.addEventListener('dragover',event=>{if(!adminDashboardSavePending){event.preventDefault();event.dataTransfer.dropEffect='move'}});
   container.addEventListener('drop',event=>{event.preventDefault();const source=event.dataTransfer.getData('text/plain');if(source&&source!==key)void moveAdminDashboardFavoriteTo(source,key)});
  }
  const remove=document.createElement('button');remove.type='button';remove.className='admin-dashboard-pin-remove';
  remove.textContent='×';remove.setAttribute('aria-label',t('dashboard_unpin','Von Start entfernen')+': '+title);
  remove.disabled=adminDashboardSavePending;remove.onclick=()=>void toggleAdminFavorite(key);
  container.append(remove);root.append(container)
 }
 $('admin-dashboard-empty').hidden=!!root.children.length;
 // Keep the desktop sidebar synchronized with Start and the page stars.
 if(typeof renderClassicSidebar==='function'){
  const route=adminCurrentRoute();renderClassicSidebar(route.view,route.subview)
 }
}
async function saveAdminDashboardFavorites(next){
 if(adminDashboardSavePending||!adminDashboardLoaded)return false;
 if(next.length>24){message(t('dashboard_pins_limit','Maximal 24 Favoriten möglich.'),true);return false}
 const original=adminDashboardFavorites.slice();
 adminDashboardSavePending=true;renderAdminDashboardPins();
 try{
  const data=await request('/api/admin/dashboard/favorites',{method:'PUT',body:JSON.stringify({routes:next})});
  adminDashboardFavorites=Array.isArray(data.routes)?data.routes:next;return true
 }catch(error){
  adminDashboardFavorites=original;message(error.message,true);return false
 }finally{
  adminDashboardSavePending=false;renderAdminDashboardPins();
  const route=adminCurrentRoute();renderAdminPath(route.view,route.subview);
  if(typeof renderDashboardAddPicker==='function')renderDashboardAddPicker()
 }
}
async function moveAdminDashboardFavorite(key,direction){
 const next=adminDashboardFavorites.slice(),from=next.indexOf(key),to=from+direction;
 if(from<0||to<0||to>=next.length)return;
 next.splice(to,0,next.splice(from,1)[0]);await saveAdminDashboardFavorites(next)
}
async function moveAdminDashboardFavoriteTo(source,target){
 const next=adminDashboardFavorites.slice(),from=next.indexOf(source),to=next.indexOf(target);
 if(from<0||to<0||from===to)return;
 next.splice(to,0,next.splice(from,1)[0]);await saveAdminDashboardFavorites(next)
}
async function toggleAdminFavorite(key){
 if(adminDashboardSavePending)return;
 if(!adminDashboardLoaded){await loadAdminDashboard(true);if(!adminDashboardLoaded)return}
 const next=adminDashboardFavorites.includes(key)
  ?adminDashboardFavorites.filter(route=>route!==key):[...adminDashboardFavorites,key];
 await saveAdminDashboardFavorites(next)
}
// Start page picker and layout editor are initialized by dashboard-customize.js.
