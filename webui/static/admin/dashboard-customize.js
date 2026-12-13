'use strict';
// Editable Start page. Preferences live on the box, not in browser storage.
const DASHBOARD_WIDGETS={
 controls:[
  {id:'playback',label:'Wiedergabe',key:'dashboard_playback_controls',selector:'#admin-quick-grid > .mobile-playback-card'},
  {id:'volume',label:'Lautstärke',key:'mobile_volume_label',selector:'#admin-quick-grid > .mobile-volume-card'},
  {id:'tts',label:'Text-to-Speech',key:'nav_box_tts_group',selector:'#admin-quick-grid > .mobile-tts-card'}
 ],
 health:[
  {id:'system',label:'Systemwerte',key:'nav_system',selector:".quick-health-grid > .quick-health-card[data-i18n-aria-label='nav_system']"},
  {id:'battery',label:'Akku / MuPiHAT',key:'battery_percent',selector:'#quick-battery-card'},
  {id:'fan',label:'Lüfter',key:'fan_title',selector:'#quick-fan-card'},
  {id:'power',label:'Box-Steuerung',key:'power_setup_title',selector:'.quick-health-grid > .quick-power-card'}
 ]
};
function dashboardWidgetLabel(spec){return t(spec.key,spec.label)}
function dashboardWidgetPhrase(key,spec){return t(key).replace('{name}',dashboardWidgetLabel(spec))}
let dashboardWidgetLayout={controls:['playback','volume','tts'],health:['system','battery','fan','power']};
let dashboardWidgetLoaded=false,dashboardWidgetSavePending=false,dashboardEditMode=false;

function dashboardWidgetCard(group,id){
 const spec=DASHBOARD_WIDGETS[group].find(item=>item.id===id);
 return spec?document.querySelector(spec.selector):null;
}
function dashboardButton(label,title,callback){
 const button=document.createElement('button');
 button.type='button';button.textContent=label;button.title=title;button.setAttribute('aria-label',title);
 button.onclick=callback;return button
}
function dashboardEditWidgetTools(group,spec){
 const card=dashboardWidgetCard(group,spec.id);
 if(!card||card.querySelector(':scope > .dashboard-widget-toolbar'))return;
 card.dataset.dashboardWidget=spec.id;
 const toolbar=document.createElement('div');toolbar.className='dashboard-widget-toolbar';
 const grip=document.createElement('span');grip.className='dashboard-widget-grip';
 grip.textContent='⠿';grip.draggable=true;grip.title=t('dashboard_drag');
 grip.addEventListener('dragstart',event=>{
  if(!dashboardEditMode||dashboardWidgetSavePending){event.preventDefault();return}
  event.dataTransfer.setData('text/plain',group+':'+spec.id);
  event.dataTransfer.effectAllowed='move';card.classList.add('is-dragging')
 });
 grip.addEventListener('dragend',()=>card.classList.remove('is-dragging'));
 toolbar.append(grip);
 for(const [glyph,step] of [['↑',-1],['↓',1]]){
  toolbar.append(dashboardButton(glyph,dashboardWidgetPhrase(step<0?'dashboard_move_up':'dashboard_move_down',spec),
   ()=>void dashboardMoveWidget(group,spec.id,step)))
 }
 toolbar.append(dashboardButton('×',dashboardWidgetPhrase('dashboard_hide',spec),()=>void dashboardToggleWidget(group,spec.id,false)));
 if(!card.dataset.dashboardDragBound){
 card.dataset.dashboardDragBound='1';
 card.addEventListener('dragover',event=>{
  if(!dashboardEditMode||dashboardWidgetSavePending)return;
  event.preventDefault();event.dataTransfer.dropEffect='move'
 });
 card.addEventListener('drop',event=>{
  if(!dashboardEditMode||dashboardWidgetSavePending)return;
  event.preventDefault();
  const [sourceGroup,source]=event.dataTransfer.getData('text/plain').split(':');
  if(sourceGroup===group&&source&&source!==spec.id)void dashboardMoveWidgetTo(group,source,spec.id)
 });
 }
 card.prepend(toolbar)
}
function renderDashboardWidgets(){
 for(const [group,specs] of Object.entries(DASHBOARD_WIDGETS)){
  const keys=dashboardWidgetLayout[group]||[];
  const parent=dashboardWidgetCard(group,specs[0].id)?.parentElement;
  if(!parent)continue;
  for(const spec of specs)dashboardEditWidgetTools(group,spec);
  // Order DOM nodes (not their contents): the live player listeners survive.
  for(const key of [...keys,...specs.map(item=>item.id).filter(key=>!keys.includes(key))]){
   const card=dashboardWidgetCard(group,key);if(card)parent.append(card)
  }
  for(const spec of specs){
   const card=dashboardWidgetCard(group,spec.id);if(!card)continue;
   card.dataset.dashboardRemoved=String(!keys.includes(spec.id));
   const toolbar=card.querySelector(':scope > .dashboard-widget-toolbar');
   if(toolbar)toolbar.hidden=!dashboardEditMode;
   const buttons=toolbar?.querySelectorAll('button')||[];
   if(buttons[0])buttons[0].disabled=dashboardWidgetSavePending||keys.indexOf(spec.id)<=0;
   if(buttons[1])buttons[1].disabled=dashboardWidgetSavePending||keys.indexOf(spec.id)>=keys.length-1;
   if(buttons[2])buttons[2].disabled=dashboardWidgetSavePending;
  }
  parent.classList.toggle('dashboard-group-empty',!keys.length);
 }
 const top=document.querySelector('.admin-quick-header');
 const controlKeys=dashboardWidgetLayout.controls||[];
 if(top)top.classList.toggle('dashboard-group-empty',!controlKeys.length);
 const health=document.querySelector('#admin-quick-panel > .quick-health');
 if(health)health.classList.toggle('dashboard-group-empty',!dashboardWidgetLayout.health.length);
 renderDashboardHiddenWidgets()
}
function renderDashboardHiddenWidgets(){
 const root=document.getElementById('dashboard-hidden-widgets');if(!root)return;
 root.replaceChildren();
 for(const [group,specs] of Object.entries(DASHBOARD_WIDGETS)){
  for(const spec of specs){
   if(dashboardWidgetLayout[group].includes(spec.id))continue;
   const button=dashboardButton('+ '+dashboardWidgetLabel(spec),dashboardWidgetPhrase('dashboard_show',spec),()=>void dashboardToggleWidget(group,spec.id,true));
   button.disabled=dashboardWidgetSavePending;
   root.append(button)
  }
 }
 if(!root.children.length){const small=document.createElement('small');small.textContent=t('dashboard_all_visible');root.append(small)}
}
async function loadDashboardWidgetLayout(force=false){
 if(dashboardWidgetLoaded&&!force){renderDashboardWidgets();return}
 try{
  const data=await request('/api/admin/dashboard/widgets');
  if(!Array.isArray(data.controls)||!Array.isArray(data.health))throw Error('Invalid dashboard layout');
  dashboardWidgetLayout={controls:data.controls,health:data.health};
  dashboardWidgetLoaded=true;renderDashboardWidgets()
 }catch(error){console.warn('Dashboard widgets unavailable',error);renderDashboardWidgets()}
}
async function saveDashboardWidgetLayout(next){
 if(dashboardWidgetSavePending)return false;
 const old={controls:[...dashboardWidgetLayout.controls],health:[...dashboardWidgetLayout.health]};
 dashboardWidgetSavePending=true;dashboardWidgetLayout=next;renderDashboardWidgets();
 try{
  const result=await request('/api/admin/dashboard/widgets',{method:'PUT',body:JSON.stringify(next)});
  dashboardWidgetLayout={controls:result.controls,health:result.health};dashboardWidgetLoaded=true;
  return true
 }catch(error){dashboardWidgetLayout=old;message(error.message,true);return false}
 finally{dashboardWidgetSavePending=false;renderDashboardWidgets()}
}
function dashboardMoveWidget(group,id,step){
 const keys=dashboardWidgetLayout[group].slice(),from=keys.indexOf(id),to=from+step;
 if(from<0||to<0||to>=keys.length)return;
 keys.splice(to,0,keys.splice(from,1)[0]);
 return saveDashboardWidgetLayout({...dashboardWidgetLayout,[group]:keys})
}
function dashboardMoveWidgetTo(group,id,target){
 const keys=dashboardWidgetLayout[group].slice(),from=keys.indexOf(id),to=keys.indexOf(target);
 if(from<0||to<0||from===to)return;
 keys.splice(to,0,keys.splice(from,1)[0]);
 return saveDashboardWidgetLayout({...dashboardWidgetLayout,[group]:keys})
}
function dashboardToggleWidget(group,id,show){
 const keys=dashboardWidgetLayout[group].filter(key=>key!==id);
 if(show)keys.push(id);
 return saveDashboardWidgetLayout({...dashboardWidgetLayout,[group]:keys})
}
function dashboardPickerRoutes(){
 const routes=[];
 for(const group of ADMIN_SETTINGS_CATEGORIES){
  for(const [view,subview] of group.routes){
   if(!adminSettingsRouteAvailable(view,subview)||!adminRouteShown({view,subview}))continue;
   if(view==='tts'&&subview==='voices'&&typeof ttsMode==='function'&&ttsMode()==='online')continue;
   routes.push({key:adminPageRoute(view,subview),name:adminSettingsRouteLabel(view,subview),group:adminSettingsCategoryTitle(group)})
  }
 }
 for(const tab of ADMIN_SUBVIEWS.providers.tabs){
  if(tab.id==='overview'||!adminSettingsRouteAvailable('providers',tab.id)||
    !adminRouteShown({view:'providers',subview:tab.id}))continue;
  routes.push({key:adminPageRoute('providers',tab.id),name:adminSettingsRouteLabel('providers',tab.id),group:t('nav_providers','Dienste & Inhalte')})
 }
 return routes.filter((item,index,items)=>items.findIndex(candidate=>candidate.key===item.key)===index)
}
function renderDashboardAddPicker(){
 const root=document.getElementById('dashboard-add-results'),search=document.getElementById('dashboard-add-search');
 if(!root||!search)return;
 root.replaceChildren();
 const normalize=value=>String(value).toLocaleLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g,'');
 const term=normalize(search.value.trim());
 const matches=dashboardPickerRoutes().filter(item=>!adminDashboardFavorites.includes(item.key)&&normalize(item.name+' '+item.group).includes(term));
 for(const item of matches){
  const button=dashboardButton('+ '+item.name,t('dashboard_pin_name').replace('{name}',item.name),()=>void toggleAdminFavorite(item.key));
  const small=document.createElement('small');small.textContent=item.group;
  button.append(small);button.disabled=adminDashboardSavePending;root.append(button)
 }
 if(!matches.length){const hint=document.createElement('p');hint.textContent=t('dashboard_no_more');root.append(hint)}
}
function initDashboardCustomizing(){
 const add=document.getElementById('dashboard-browse-settings');
 const picker=document.getElementById('dashboard-add-picker');
 const edit=document.getElementById('dashboard-customize-toggle');
 const editor=document.getElementById('dashboard-layout-editor');
 if(!add||!picker||!edit||!editor)return;
 add.onclick=()=>{
  picker.hidden=!picker.hidden;
  add.setAttribute('aria-expanded',String(!picker.hidden));
  if(!picker.hidden){renderDashboardAddPicker();document.getElementById('dashboard-add-search').focus()}
 };
 document.getElementById('dashboard-add-search').addEventListener('input',renderDashboardAddPicker);
 edit.onclick=()=>{
  dashboardEditMode=!dashboardEditMode;
  edit.setAttribute('aria-pressed',String(dashboardEditMode));
  edit.textContent=t(dashboardEditMode?'dashboard_done':'dashboard_customize');
  editor.hidden=!dashboardEditMode;
  renderAdminDashboardPins();renderDashboardWidgets()
 };
 renderDashboardWidgets()
}
if(document.readyState==='loading')document.addEventListener('DOMContentLoaded',initDashboardCustomizing,{once:true});
else initDashboardCustomizing();

document.addEventListener('mupibox-admin-locale',()=>{document.querySelectorAll('.dashboard-widget-toolbar').forEach(el=>el.remove());const edit=document.getElementById('dashboard-customize-toggle');if(edit)edit.textContent=t(dashboardEditMode?'dashboard_done':'dashboard_customize');renderDashboardWidgets();if(!document.getElementById('dashboard-add-picker')?.hidden)renderDashboardAddPicker()});
