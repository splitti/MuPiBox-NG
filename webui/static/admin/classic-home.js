'use strict';

const classicSymbols = ['book','music','radio','star','heart','game','moon','animal'];

function fillClassicHome(display) {
 const enabled = document.getElementById('classic-home-enabled');
 const hold = document.getElementById('classic-parent-hold');
 if (!hold.options.length) {
  for (let seconds = 1; seconds <= 10; seconds++) hold.add(new Option(String(seconds), String(seconds)));
 }
 hold.value = String(display?.parent_hold_seconds || 3);
 document.getElementById('classic-home-layout').value = display?.classic_layout || 'stage';
 document.getElementById('classic-symbol-header').checked = !display?.classic_symbol_rail_only;
 document.getElementById('classic-symbol-rail').value = display?.classic_symbol_rail || 'left';
 enabled.checked = !!display?.classic_home;
 const options = document.getElementById('classic-home-options');
 options.hidden = !enabled.checked;
 enabled.onchange = () => { options.hidden = !enabled.checked; };
 const cards = document.getElementById('category-cards');
 const cardLayout = document.getElementById('category-cards-layout-row');
 cards.checked = !!display?.category_cards;
 document.getElementById('category-cards-layout').value = display?.category_cards_layout || 'three';
 cardLayout.hidden = !cards.checked;
 cards.onchange = () => { cardLayout.hidden = !cards.checked; };
}

function readClassicHome() {
 return {classic_layout: document.getElementById('classic-home-layout').value,
  classic_symbol_rail_only: !document.getElementById('classic-symbol-header').checked,
  classic_symbol_rail: document.getElementById('classic-symbol-rail').value,
  category_cards: document.getElementById('category-cards').checked,
  category_cards_layout: document.getElementById('category-cards-layout').value,
  parent_hold_seconds: Number(document.getElementById('classic-parent-hold').value)};
}

// Legacy boxes used selected symbols as a whitelist. Preserve that meaning
// until a user edits a category, then switch to explicit visibility.
function classicCategoryChoice(display,id) {
 const symbols=display?.classic_categories||{};
 const hidden=display?.classic_hidden_categories;
 if(hidden!=null ? Object.hasOwn(hidden,id) : Object.keys(symbols).length>0&&!Object.hasOwn(symbols,id))return 'hidden';
 return Object.hasOwn(symbols,id)?symbols[id]:'';
}
function applyClassicCategoryChoice(display,categories,id,value) {
 const symbols=Object.assign(Object.create(null),display.classic_categories||{});
 const hidden=Object.assign(Object.create(null),display.classic_hidden_categories||{});
 if(display.classic_hidden_categories==null&&Object.keys(symbols).length) {
  for(const category of categories)if(!Object.hasOwn(symbols,category.id))hidden[category.id]=true;
 }
 delete hidden[id];delete symbols[id];
 if(value==='hidden')hidden[id]=true;
 else if(classicSymbols.includes(value))symbols[id]=value;
 display.classic_categories=symbols;display.classic_hidden_categories=hidden;
}
function renderClassicCategorySetting(category) {
 const display=settings?.content_display;
 if(!display?.classic_home)return null;
 const wrapper=document.createElement('div');wrapper.className='classic-category-setting';
 const label=document.createElement('label');
 const title=document.createElement('span');title.textContent=t('classic_category_symbol');
 const select=document.createElement('select');
 select.add(new Option(t('classic_category_auto'),''));
 for(const symbol of classicSymbols)select.add(new Option(t('classic_icon_'+symbol),symbol));
 select.add(new Option(t('classic_category_hidden'),'hidden'));
 select.value=classicCategoryChoice(display,category.id);
 const status=document.createElement('small');status.className='hint';status.setAttribute('role','status');
 status.textContent=t('classic_category_hint');
 select.onchange=()=>{
  const value=select.value;select.disabled=true;
  status.textContent=t('autosave_pending','Saving …');
  void queueSettingsMutation(async()=>{
   try{
    const next=await request('/api/admin/settings');
    if(!next.content_display?.classic_home)throw Error(t('classic_category_inactive'));
    applyClassicCategoryChoice(next.content_display,homeCategoryEntries(),category.id,value);
    const result=await request('/api/admin/settings',{method:'PUT',body:JSON.stringify(next)});
    settings=result.settings;
    status.textContent=t('autosave_saved','Saved');
   }catch(error){
    select.value=classicCategoryChoice(settings?.content_display,category.id);
    status.textContent=t('autosave_failed','Save failed');message(error.message,true);
   }finally{select.disabled=false}
  });
 };
 label.append(title,select);wrapper.append(label,status);return wrapper;
}

// The picture on the category's card. The browser turns and shrinks a photo
// like one for the gallery, so it is upright on the display and the place
// where it was taken does not reach the box.
function categoryPictureEditor(id) {
 return userMediaArtworkEditor('category',id,'',{
  title:t('category_picture','Bild der Kategorie'),
  upload:t('category_picture_choose','Bild auswählen'),
  remove:t('category_picture_remove','Eigenes Bild entfernen'),
  hint:t('category_picture_hint','Erscheint auf der Startseite mit großen Kategorie-Bildern und in der Classic-Symbolleiste. Quadratische Bilder passen am besten.'),
  accept:'image/*',prepare:file=>galleryUploadJPEG(file,1024,'#fff')
 });
}
// Its content loads when opened: the list is drawn again after every change.
function categoryPictureDetails(id,open) {
 const details=document.createElement('details'),summary=document.createElement('summary');
 summary.textContent=t('category_picture','Bild der Kategorie');details.dataset.group='picture-'+id;details.append(summary);
 const load=()=>{if(details.open&&details.children.length===1)details.append(categoryPictureEditor(id))};
 details.addEventListener('toggle',load);details.open=open;load();
 return details;
}

// Stable virtual categories are managed alongside the shared content editor.
const communityHomeGroups=['games','creative','learning','tools','other'];
let communityHomeApps=[];
function homeCategoryEntries(){
 const configured=navigation?.categories||[];
 const automatic=[{id:'__favorites',name:t('admin_sidebar_favorites','Favorites')},...communityHomeGroups.map(key=>({id:'community-'+key,name:t('plugins_catalog_category_'+key,key)}))];
 const ids=new Set(configured.map(c=>c.id));
 return [automatic[0],...configured,...automatic.slice(1)].filter(c=>!c.name||!ids.has(c.id));
}
function orderedHomeCategoryEntries(entries,configured,order){
 if(!order?.length)return entries;
 const byID=new Map(entries.map(c=>[c.id,c])),actual=new Set(configured.map(c=>c.id)),seen=new Set(),out=[];
 let cursor=0;
 function add(id){if(byID.has(id)&&!seen.has(id)){out.push(byID.get(id));seen.add(id)}}
 for(const id of order){if(actual.has(id)){if(cursor<configured.length)add(configured[cursor++].id)}else add(id)}
 while(cursor<configured.length)add(configured[cursor++].id);
 for(const c of entries)add(c.id);
 return out;
}
function updateCommunityHomeApps(apps){
 communityHomeApps=Array.isArray(apps)?apps:[];renderCommunityCategorySettings();
}
function homeCategoryName(c){return c.name||labelFor(c.labels,c.id)}
function targetOptions(select,configured,value,defaultLabel,standalone){
 select.append(new Option(defaultLabel,''));
 if(standalone&&!configured.some(c=>c.id===standalone))select.append(new Option(t('community_home_standalone','Own automatic category'),standalone));
 for(const c of configured)select.append(new Option(homeCategoryName(c),c.id));
 if(value&&!Array.from(select.options).some(o=>o.value===value))select.append(new Option(t('community_home_missing','Unavailable category')+' · '+value,value));
 select.value=value||'';
}
async function saveCommunityHomeSetting(mutate,control,status){
 control.disabled=true;status.textContent=t('autosave_pending','Saving …');
 await queueSettingsMutation(async()=>{
  try{
   if(navAutosaveReady&&JSON.stringify(navigation)!==navLastSavedJSON&&!(await saveNavigationPending()))throw Error(t('autosave_failed','Save failed'));
   const next=await request('/api/admin/settings');
   mutate(next.content_display);
   const result=await request('/api/admin/settings',{method:'PUT',body:JSON.stringify(next)});
   settings=result.settings;renderCommunityCategorySettings();
   document.getElementById('community-home-status').textContent=t('autosave_saved','Saved');
  }catch(error){message(error.message,true);renderCommunityCategorySettings();document.getElementById('community-home-status').textContent=t('autosave_failed','Save failed')}
  finally{control.disabled=false}
 });
}
function renderCommunityCategorySettings(){
 const root=document.getElementById('community-home-categories');if(!root||!settings||!navigation)return;
 const opened=new Set(Array.from(root.querySelectorAll('details[open]')).map(d=>d.dataset.group));
 root.replaceChildren();
 const configured=navigation.categories||[],display=settings.content_display||{};
 const entries=orderedHomeCategoryEntries(homeCategoryEntries(),configured,display.home_category_order);
 const configuredIDs=new Set(configured.map(c=>c.id));
 const status=document.createElement('p');status.id='community-home-status';status.className='hint';status.setAttribute('role','status');
 const intro=document.createElement('p');intro.className='hint';intro.textContent=t('community_home_hint','Manage automatic app groups, favorites and their position. Empty categories never appear on the display.');root.append(intro,status);
 for(const [index,entry] of entries.entries()){
  const row=document.createElement('section');row.className='community-home-category';
  const head=document.createElement('div');head.className='community-home-category-head';
  const title=document.createElement('strong');title.textContent=homeCategoryName(entry);head.append(title);
  const automatic=!configuredIDs.has(entry.id);
  if(automatic){
   const actions=document.createElement('div');actions.className='actions';
   for(const [delta,key] of [[-1,'move_up'],[1,'move_down']]){
    const button=document.createElement('button');button.type='button';button.textContent=delta<0?'↑':'↓';button.title=t(key);button.setAttribute('aria-label',t(key)+' '+homeCategoryName(entry));button.disabled=index+delta<0||index+delta>=entries.length;
    button.onclick=()=>{const ids=entries.map(c=>c.id);[ids[index],ids[index+delta]]=[ids[index+delta],ids[index]];void saveCommunityHomeSetting(d=>{d.home_category_order=ids},button,status)};actions.append(button);
   }
   head.append(actions);
  }
  row.append(head);
  const group=communityHomeGroups.find(key=>'community-'+key===entry.id);
  if(automatic){const classic=renderClassicCategorySetting(entry);if(classic)row.append(classic);row.append(categoryPictureDetails(entry.id,opened.has('picture-'+entry.id)))}
  if(group){
   const label=document.createElement('label'),name=document.createElement('span'),select=document.createElement('select');
   name.textContent=t('community_home_group_target','Assign entire app group to');
   targetOptions(select,configured,display.community_category_targets?.[entry.id],t('community_home_auto','Automatic assignment'),entry.id);
   select.onchange=()=>{const value=select.value;void saveCommunityHomeSetting(d=>{const map=Object.assign(Object.create(null),d.community_category_targets||{});if(value)map[entry.id]=value;else delete map[entry.id];d.community_category_targets=map},select,status)};
   label.append(name,select);row.append(label);
   const apps=communityHomeApps.filter(app=>app.enabled&&(app.settings?.category||app.category||'games')===group);
   const details=document.createElement('details'),summary=document.createElement('summary');details.dataset.group=group;details.open=opened.has(group);summary.textContent=t('community_home_apps','Individual apps')+' ('+apps.length+')';details.append(summary);
   for(const app of apps){
    const appLabel=document.createElement('label'),appName=document.createElement('span'),appSelect=document.createElement('select');
    appName.textContent=app.name||app.id;
    targetOptions(appSelect,configured,display.community_app_targets?.[app.id],t('community_home_inherit','Use group assignment'));
    appSelect.onchange=()=>{const value=appSelect.value;void saveCommunityHomeSetting(d=>{const map=Object.assign(Object.create(null),d.community_app_targets||{});if(value)map[app.id]=value;else delete map[app.id];d.community_app_targets=map},appSelect,status)};
    appLabel.append(appName,appSelect);details.append(appLabel);
   }
   if(apps.length)row.append(details);
  }
  root.append(row);
 }
 const reset=document.createElement('button');reset.type='button';reset.textContent=t('community_home_reset_order','Reset automatic category order');reset.disabled=!display.home_category_order?.length;reset.onclick=()=>void saveCommunityHomeSetting(d=>{d.home_category_order=[]},reset,status);root.append(reset);
}
