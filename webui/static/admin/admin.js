'use strict';
const $=id=>document.getElementById(id);
// Browser-local Admin appearance, independent from the player theme and box settings.
const ADMIN_APPEARANCE_KEY='mupibox-admin-appearance';
function updateAdminAppearanceToggle(){
 const button=$('admin-appearance-toggle');
 if(!button)return;
 const light=document.documentElement.dataset.adminAppearance==='light';
 const label=light
  ?t('admin_appearance_switch_dark','Switch to dark mode')
  :t('admin_appearance_switch_light','Switch to light mode');
 button.setAttribute('aria-label',label);
 button.setAttribute('title',label);
 button.setAttribute('aria-pressed',String(light));
}
function setAdminAppearance(mode){
 if(mode==='light')document.documentElement.dataset.adminAppearance='light';
 else delete document.documentElement.dataset.adminAppearance;
 try{localStorage.setItem(ADMIN_APPEARANCE_KEY,mode)}catch(_){}
 updateAdminAppearanceToggle()
}
$('admin-appearance-toggle').addEventListener('click',()=>{
 setAdminAppearance(document.documentElement.dataset.adminAppearance==='light'?'dark':'light')
});
// Shared activity surface; each independent operation owns one named token.
// An error or completion clears that token rather than leaving the UI locked.
// The dismiss control does not cancel or interrupt background operations.
const mupiLoadingTasks=new Map();
let mupiLoadingDismissed=false;
const MUPI_LOADING_DELAY_MS=700;
let mupiLoadingDelayTimer=null;
// Update polling may continue after a user changes sections. Display the
// large progress overlay only while the Updates subview is actually open.
function adminUpdatePageVisible(){
 const section=document.querySelector('[data-admin-view="maintenance"]');
 return !!section&&!section.hidden&&section.dataset.activeSubview==='updates'
}
// A blocking task keeps the page behind it out of reach, also for the keyboard.
function blockBehindMupiLoading(overlay,on){
 overlay.classList.toggle('blocking',on);
 for(const id of ['admin-main','admin-nav','admin-group-nav']){const part=$(id);if(part)part.inert=on}
}
function renderMupiLoading(){
 const overlay=$('mupi-loading');
 if(!overlay)return;
 blockBehindMupiLoading(overlay,false);
 const active=[...mupiLoadingTasks.values()];
 if(!active.length){
  clearTimeout(mupiLoadingDelayTimer);mupiLoadingDelayTimer=null;
  overlay.hidden=true;mupiLoadingDismissed=false;
  return
 }
 if(mupiLoadingDismissed){clearTimeout(mupiLoadingDelayTimer);mupiLoadingDelayTimer=null;overlay.hidden=true;return}
 const task=active[active.length-1];
 const remaining=MUPI_LOADING_DELAY_MS-(Date.now()-task.startedAt);
 if(remaining>0){
  overlay.hidden=true;
  clearTimeout(mupiLoadingDelayTimer);
  mupiLoadingDelayTimer=setTimeout(renderMupiLoading,remaining);
  return
 }
 clearTimeout(mupiLoadingDelayTimer);mupiLoadingDelayTimer=null;
 overlay.hidden=false;
 blockBehindMupiLoading(overlay,!!task.blocking);
 $('mupi-loading-message').textContent=task.message||t('loading','Wird geladen …');
 $('mupi-loading-detail').textContent=task.detail||'';
 const progress=$('mupi-loading-track'),fill=$('mupi-loading-fill');
 const known=Number.isFinite(task.percent)&&task.percent>=0&&task.percent<=100;
 progress.dataset.determinate=String(known);
 if(known){
  fill.style.width=task.percent+'%';
  progress.setAttribute('aria-valuenow',String(Math.round(task.percent)));
  $('mupi-loading-percent').hidden=false;
  $('mupi-loading-percent').textContent=Math.round(task.percent)+' %'
 }else{
  fill.style.width='27%';
  progress.removeAttribute('aria-valuenow');
  $('mupi-loading-percent').hidden=true
 }
 const skip=$('mupi-loading-dismiss');
 skip.hidden=active.every(x=>!x.dismissible);
 skip.textContent=t('mupi_loading_background','Im Hintergrund fortsetzen');
}
function setMupiLoading(key,active,message='',detail='',percent=null,dismissible=false,blocking=false){
 if(active){
  const previous=mupiLoadingTasks.get(key);
  const next={message,detail,percent,dismissible,blocking,startedAt:previous?.startedAt??Date.now()};
  mupiLoadingTasks.set(key,next)
 }else mupiLoadingTasks.delete(key);
 renderMupiLoading()
}
$('mupi-loading-dismiss').addEventListener('click',()=>{
 mupiLoadingDismissed=true;
 renderMupiLoading()
});
// Network polling pauses while the tab is in the background (phones keep admin tabs open for hours).
const setVisibleInterval=(fn,ms)=>setInterval(()=>{if(!document.hidden)fn()},ms);
let settings=null;
let systemSounds=[];
let navigation={categories:[]};
const mobileAdminMedia=window.matchMedia('(max-width:720px)');
let mobileDashboardTimer=null;
let locale='de';
let translations={};
updateAdminAppearanceToggle();
let idCounter=0;
let localDirectories=[];
let localRoot='/srv/mupibox/music';
let nasMounts=[],nasSources=[],nasEditID='',nasBrowseID='',nasBrowsePath='',nasLocalCopyPollTimer=null;
let galleryNASBrowseID='';
let nasScanPollTimer=null;

let audibleBooks=[];
const expandedCategories=new WeakSet();
const SUPPORTED_ADMIN_LANGUAGES=['en','de','fr','es','it','nl','sv'];
function browserAdminLanguage(){
 const preferred=Array.isArray(navigator.languages)&&navigator.languages.length?navigator.languages:[navigator.language||'en'];
 for(const value of preferred){const code=String(value||'').toLowerCase().split('-')[0];if(SUPPORTED_ADMIN_LANGUAGES.includes(code))return code}
 return 'en'
}
const expandedMedia=new WeakSet();
const expandedLocalMediaTools=new WeakMap();
let authState={protected:false,authenticated:false,setup_required:false,password_required:false};
let parentalQuietWindows=[];
let parentalCameraApprovedApps=new Set();
let parentalCameraApps=[];
let parentalGameApps=[];
let parentalGameUnrestrictedApps=new Set();
let displayNightWindows=[],displayNightPlace=null;
let idleSequences={playing:[],stopped:[]};
const PARENTAL_DAYS=['mon','tue','wed','thu','fri','sat','sun'];
let systemStatus=null;
let systemMetricsHistory=[];
let systemMetricsTimer=null;
let systemMetricsWindowMs=300000;
const SYSTEM_METRICS_RETENTION_MS=21600000;
const SYSTEM_METRICS_MAX_SAMPLES=7300;
const SYSTEM_METRICS_CHART_POINTS=360;
const SYSTEM_METRIC_RANGES=new Map([
 [60000,['system_chart_window_1m','Letzte Minute']],
 [300000,['system_chart_window_5m','Letzte 5 Minuten']],
 [900000,['system_chart_window_15m','Letzte 15 Minuten']],
 [3600000,['system_chart_window_1h','Letzte Stunde']],
 [21600000,['system_chart_window_6h','Letzte 6 Stunden']]
]);
let sambaStatus=null;
let displayStatus=null;
let splashStatus=null;
let appBackgroundMeta={backgrounds:[],customExists:false,customURL:''};
let splashDesignerState=null;
let splashDesignerMeta={templates:[],fonts:[],currentTheme:'modern-dark',backgroundURL:'',backgroundExists:false};
let splashDesignerBackgroundImage=null;
let splashDesignerHitBoxes=[];
let splashDesignerSelected=0;
let splashDesignerDrag=null;
const SPLASH_DESIGN_WIDTH=800;
const SPLASH_DESIGN_HEIGHT=480;
let remoteDisplayStatus=null;
let screenCastStatus=null,screenCastPollTimer=null;
let contentStorageStatus=null;
let settingsSaveQueue=Promise.resolve();
let bluetoothSettingsBusy=false;
function queueSettingsMutation(work){
 const run=()=>work();
 settingsSaveQueue=settingsSaveQueue.then(run,run);
 return settingsSaveQueue
}

const providerCatalog={
 'local-library':{label:'source_local',types:['library','path']},
 'nas-library':{label:'source_nas',types:['path']},
 'mixed-collection':{label:'source_mixed_collection',types:['rows']},
 'resume-list':{label:'source_resume',types:['limit']},
 audible:{label:'source_audible',types:['book']},
 spotify:{label:'source_spotify',types:['artist','playlist','album','show','track']},
 'music-assistant':{label:'source_music_assistant',types:[]},
 tidal:{label:'tidal_title',types:['library','artist','album','playlist','track']},
 // Add-media source only: the row it creates is a Music Assistant row.
 'tidal-ma':{label:'source_tidal_ma',types:[],disabled:true},
 tonstudio:{label:'source_tonstudio',types:[]},
 gallery:{label:'source_gallery',types:[]},
 'random-playback':{label:'random_playback_title',types:[]},
 jellyfin:{label:'source_jellyfin',types:[]},
 audiobookshelf:{label:'source_audiobookshelf',types:[]},
 stream:{label:'source_stream',types:['url']},
 podcast:{label:'source_podcast',types:['feed']},
 'ard-sounds':{label:'source_ard_sounds',types:['show']},
 radio:{label:'source_radio',types:[]}
};

const ADMIN_GROUPS={
 box:{label:'nav_group_box',fallback:'Box',routes:[
  {view:'box',subview:'general',label:'general',fallback:'Allgemein',icon:'▦'},
  {view:'box',subview:'player',label:'admin_subnav_player_behavior',fallback:'Player',icon:'▶'},
  {view:'box',subview:'display-power',label:'admin_subnav_display_power',fallback:'Display & Energie',icon:'☼'},
  {view:'box',subview:'display',label:'admin_subnav_customizing',fallback:'Customizing',icon:'◈'},
  {view:'box',subview:'audio',label:'audio',fallback:'Audio',icon:'♪'},
  {view:'tts',subview:'overview',label:'nav_tts',fallback:'Text-to-Speech',icon:'A'}
 ]},
 content:{label:'nav_group_content',fallback:'Inhalte',routes:[
  {view:'navigation',subview:'',label:'nav_content',fallback:'Medien & Kategorien',icon:'▤'},
  {view:'library-browser',subview:'',label:'nav_library_browser',fallback:'Bibliothek',icon:'▤'},
  {view:'rfid-cards',subview:'',label:'rfid_cards_title',fallback:'RFID-Karten',icon:'◇'},
  {view:'providers',subview:'overview',label:'nav_providers',fallback:'Provider & Dienste',icon:'◇'}
 ]},
 settings:{label:'nav_group_settings',fallback:'Einstellungen',routes:[
  {view:'network',subview:'overview',label:'nav_network',fallback:'Netzwerk',icon:'⌁'},
  {view:'profiles',subview:'',label:'profile_manage_title',fallback:'Benutzerprofile',icon:'♙'},
  {view:'parental',subview:'',label:'parental_control',fallback:'Elternkontrolle',icon:'♙'},
  {view:'smart-home',subview:'',label:'nav_smart_home',fallback:'Smart Home',icon:'⌂'},
  {view:'mqtt',subview:'',label:'smart_home_mqtt',fallback:'MQTT',icon:'⌁'},
  {view:'telegram',subview:'',label:'nav_telegram',fallback:'Telegram',icon:'✉'},
  {view:'box',subview:'security',label:'security',fallback:'Sicherheit',icon:'◉'}
 ]},
 app:{label:'app_pairing_title',fallback:'MuPiBox App',routes:[
  {view:'box',subview:'app',label:'app_pairing_title',fallback:'MuPiBox App',icon:'◇'}
 ]},
 hardware:{label:'nav_hardware',fallback:'Hardware',routes:[
  {view:'hardware',subview:'display',label:'admin_subnav_display',fallback:'Display & Touch',icon:'▣'},
  {view:'hardware',subview:'audio',label:'audio_output_title',fallback:'Audioausgänge',icon:'♪'},
  {view:'hardware',subview:'power-setup',label:'power_setup_title',fallback:'Stromversorgung & Power',icon:'⏻'},
  {view:'hardware',subview:'mupihat',label:'mupihat_title',fallback:'MuPiHAT',icon:'▣'},
  {view:'hardware',subview:'onoff-shim',label:'onoff_shim_title',fallback:'OnOff SHIM',icon:'⏻'},
  {view:'hardware',subview:'controls',label:'admin_subnav_controls',fallback:'Tasten & Drehregler',icon:'⌨'},
  {view:'hardware',subview:'rfid',label:'rfid_title',fallback:'RFID',icon:'◇'},
  {view:'hardware',subview:'fan',label:'fan_title',fallback:'Lüfter',icon:'≋'},
  {view:'hardware',subview:'bluetooth',label:'bluetooth',fallback:'Bluetooth',icon:'B'}
 ]},
 system:{label:'nav_group_system',fallback:'System',routes:[
  {view:'system',subview:'status',label:'admin_subnav_status',fallback:'Status',icon:'⌘'},
  {view:'maintenance',subview:'diagnostics',label:'diagnostics_title',fallback:'Diagnose / Fehler melden',icon:'◉'},
  {view:'maintenance',subview:'ui',label:'nav_maintenance',fallback:'Wartung',icon:'↻'},
  {view:'about',subview:'',label:'nav_about',fallback:'Über',icon:'i'}
 ]}
};
function adminGroupForRoute(view,subview=''){
 if(view==='quick')return '';
 if(view==='navigation'||view==='providers'||view==='rfid-cards')return 'content';
 if(view==='box'&&subview==='app')return 'app';
 return 'settings'
}
// Browser-local expert mode (legacy migration); box preference, off by default. A single route policy controls
// every navigation surface; expert pages are not reachable through ordinary
// menus, search, favorites or bookmarks while expert mode is disabled.
const ADMIN_EXPERT_KEY='mupibox-admin-expert';
const ADMIN_EXPERT_ROUTES=new Set(['providers/music-assistant','providers/sendspin','tts/cache','hardware/fan','system/display','system/performance','system/terminal','maintenance/logs','network/certificate','mqtt/','telegram/']);
try{if(localStorage.getItem(ADMIN_EXPERT_KEY)==='1')document.documentElement.dataset.adminExpert='1'}catch(_){}
function adminExpertMode(){return document.documentElement.dataset.adminExpert==='1'}
function adminExpertRoute(view,subview=''){return ADMIN_EXPERT_ROUTES.has(view+'/'+(subview||''))}
function adminRouteBlocked(view,subview=''){return !adminExpertMode()&&adminExpertRoute(view,subview)}
function adminRouteShown(route,_view,_subview=''){
 return !adminRouteBlocked(route.view,route.subview)&&adminIntegrationShown(route)
}
// Pages that belong to an app are offered once it is installed, or while the
// box still keeps settings for it. The pages stay reachable by address.
const ADMIN_INTEGRATION_ROUTES={'providers/audiobookshelf':'audiobookshelf','providers/links':'links'};
let adminIntegrations=null,adminIntegrationsRequest=0;
const adminIntegrationKept=name=>{const state=adminIntegrations?.[name];return !!(state&&(state.installed||state.stored))};
function adminIntegrationShown(route){
 const name=ADMIN_INTEGRATION_ROUTES[route.view+'/'+(route.subview||'')];
 return !name||adminIntegrationKept(name)
}
function applyAdminIntegrations(){
 document.querySelectorAll('[data-integration-block]').forEach(block=>{
  // A section of a subpage stays hidden on its sibling pages.
  const kept=adminIntegrationKept(block.dataset.integrationBlock),tab=block.dataset.adminSubview;
  block.dataset.unavailable=kept?'':'1';
  block.hidden=!kept||!!tab&&tab!==block.closest('[data-admin-view]')?.dataset.activeSubview
 });
 document.querySelectorAll('.integration-hint').forEach(hint=>{
  const state=adminIntegrations?.[hint.dataset.integration];
  hint.hidden=!state||state.active;
  if(state)hint.querySelector('span').textContent=state.installed
   ?t('integration_inactive','No app for this is active. Enable it in the community store.')
   :t('integration_missing','No app for this is installed. Your settings are kept.');
  hint.querySelector('button').onclick=()=>navigateAdmin('providers','plugins');
  const forget=hint.querySelector('.integration-forget');
  if(forget){
   forget.hidden=!state||state.installed||!state.stored;
   forget.onclick=()=>forgetAdminIntegration(hint.dataset.integration)
  }
 })
}
async function forgetAdminIntegration(name){
 if(!window.confirm(t('integration_forget_confirm','Delete the stored address, access and approvals?')))return;
 try{
  const response=await fetch('/api/admin/integrations/'+name,{method:'DELETE',credentials:'same-origin'});
  if(!response.ok)throw Error((await response.json().catch(()=>({}))).error||'HTTP '+response.status);
  // Load again, so that the fields are empty.
  location.reload()
 }catch(error){message(error.message,true)}
}
async function refreshAdminIntegrations(){
 const request=++adminIntegrationsRequest;
 let next=null;
 try{
  const response=await fetch('/api/admin/integrations',{credentials:'same-origin',cache:'no-store'});
  if(response.ok)next=(await response.json()).integrations||null
 }catch(_){}
 if(request!==adminIntegrationsRequest||!next)return;
 const changed=JSON.stringify(next)!==JSON.stringify(adminIntegrations);
 adminIntegrations=next;
 applyAdminIntegrations();
 if(changed){const {view,subview}=adminCurrentRoute();renderAdminGroupNav(view,subview);if(ADMIN_SUBVIEWS[view])renderAdminSubview(view,subview)}
}
document.addEventListener?.('mupibox-admin-route',()=>void refreshAdminIntegrations());
document.addEventListener?.('community-apps-list-updated',()=>void refreshAdminIntegrations());
async function refreshAdminBuildRoutes(){
 const {view,subview}=adminCurrentRoute();
 if(adminRouteBlocked(view,subview)){const fallback=adminExpertFallbackRoute(view,subview);navigateAdmin(fallback.view,fallback.subview);return}
 renderAdminGroupNav(view,subview);
 if(ADMIN_SUBVIEWS[view])renderAdminSubview(view,subview);
}
function adminExpertFallbackRoute(view,subview=''){
 const category=typeof adminSettingsCategoryForRoute==='function'
  ?adminSettingsCategoryForRoute(view,subview):null;
 return category?{view:'settings',subview:category.id}
  :view==='providers'?{view:'providers',subview:'overview'}
  :{view:'settings',subview:''}
}
function adminCurrentRoute(){
 const section=document.querySelector('[data-admin-view]:not([hidden])');
 return {view:section?.dataset.adminView||'quick',subview:section?.dataset.activeSubview||''}
}
function setAdminExpertMode(on){
 if(on)document.documentElement.dataset.adminExpert='1';else delete document.documentElement.dataset.adminExpert;
 if(!on && typeof closeNGTerminal==='function')closeNGTerminal();
 if(!on){
  const current=adminCurrentRoute();
  if(adminExpertRoute(current.view,current.subview)){
   const fallback=adminExpertFallbackRoute(current.view,current.subview);
   navigateAdmin(fallback.view,fallback.subview);
  }
 }
 try{localStorage.setItem(ADMIN_EXPERT_KEY,on?'1':'0')}catch(_){}
 const {view,subview}=adminCurrentRoute();
 if(ADMIN_SUBVIEWS[view]&&!adminExpertRoute(view,subview))renderAdminSubview(view,subview);
 if(view==='settings'&&typeof renderAdminSettingsLanding==='function')renderAdminSettingsLanding(subview);
 if(view==='system')void loadBootloader();
 if(on&&view==='hardware'&&subview==='display'&&typeof refreshDisplayOutput==='function')refreshDisplayOutput();
 renderAdminGroupNav(view,subview);
 renderMobileMore();
 if(typeof renderAdminDashboardPins==='function')renderAdminDashboardPins();
 if(typeof renderDashboardAddPicker==='function')renderDashboardAddPicker();
 if(document.getElementById('admin-global-search-dialog')?.open)renderAdminGlobalSearch()
}
// The box is authoritative; localStorage is only a legacy migration and rollback cache.
async function loadAdminExpertMode(){
 let legacy=null;
 try{legacy=localStorage.getItem(ADMIN_EXPERT_KEY)}catch(_){}
 try{
  let data=await request('/api/admin/expert-mode',{cache:'no-store',skipLoginOn401:true});
  if(data.enabled===null&&(legacy==='1'||legacy==='0')){
   data=await request('/api/admin/expert-mode',{method:'POST',body:JSON.stringify({enabled:legacy==='1'}),skipLoginOn401:true});
  }
  if(data.enabled===true)document.documentElement.dataset.adminExpert='1';
  else delete document.documentElement.dataset.adminExpert;
  if(typeof data.enabled==='boolean'){
   try{localStorage.setItem(ADMIN_EXPERT_KEY,data.enabled?'1':'0')}catch(_){}
  }
 }catch(error){
  if(error.status===401||error.status===428)throw error;
  delete document.documentElement.dataset.adminExpert;
  console.warn('Unable to load expert mode:',error.message);
 }
}
let adminExpertSaving=false;
async function persistAdminExpertMode(on){
 if(adminExpertSaving)return;
 adminExpertSaving=true;
 try{
  const data=await request('/api/admin/expert-mode',{method:'PUT',body:JSON.stringify({enabled:on})});
  if(typeof data.enabled!=='boolean')throw new Error('Invalid expert mode response');
  setAdminExpertMode(data.enabled);
 }catch(error){message(error.message,true)}
 finally{adminExpertSaving=false}
}
// One switch row for the desktop sidebar and the mobile menu.
function adminExpertToggle(){
 const row=document.createElement('label');row.className='admin-expert-toggle';
 const input=document.createElement('input');input.type='checkbox';input.setAttribute('role','switch');input.checked=adminExpertMode();
 // The menus are rebuilt; keep the keyboard focus on the switch.
 input.onchange=async()=>{
  const host=row.closest('#admin-nav, #mobile-more-sheet'),on=input.checked;
  input.checked=adminExpertMode();input.disabled=true;
  try{await persistAdminExpertMode(on)}
  finally{input.checked=adminExpertMode();input.disabled=false;host?.querySelector('.admin-expert-toggle input')?.focus()}
 };
 const text=document.createElement('span');text.className='admin-expert-text';
 const title=document.createElement('strong');title.textContent=t('admin_expert_mode','Expertenmodus');
 const hint=document.createElement('small');hint.textContent=t('admin_expert_mode_hint','Zeigt Terminal, Protokolle und weitere technische Bereiche.');
 text.append(title,hint);row.append(input,text);
 return row
}
function adminRouteMatches(route,view,subview=''){
 if(route.view!==view)return false;
 if(route.subview===subview)return true;
 // The new group bar owns top-level navigation. When a view is on one of
 // its deeper local subpages, keep that view's overview route highlighted
 // instead of leaving the entire group bar without an active item.
 if(route.subview==='overview'){
  const hasExact=(ADMIN_GROUPS[adminGroupForRoute(view,subview)]?.routes||[]).some(item=>item.view===view&&item.subview===subview);
  return !hasExact
 }
 return !route.subview&&!subview
}
let quickUpdateAvailable=null;
const ADMIN_QUICK_LINKS=[
 ['quick','','Dashboard','Dashboard'],['box','player','Player & Verhalten','Player & behaviour'],['navigation','','Medien & Kategorien','Media & categories'],['box','theme','Theme','Theme'],['hardware','bluetooth','Bluetooth','Bluetooth'],['parental','','Elternkontrolle','Parental controls'],['network','overview','WLAN','Wi-Fi']
];
const ADMIN_EXPLANATIONS={
 'box/player':'Legt fest, wie die Box Medien abspielt und bei Start oder Wiedergabe reagiert.',
 'box/display':'Ändert Theme, Farben, Hintergrund und Startbild auf dem Box-Display.',
 'box/display-power':'Beeinflusst Display-Helligkeit sowie das automatische Dimmen und Ausschalten der Anzeige.',
 'box/audio':'Konfiguriert das Audioverhalten. Die Wahl physischer Ausgänge erfolgt unter Hardware.',
 'box/security':'Verwaltet Passwörter sowie die Rechte und SDK-Aktivität von Community-Apps. Native Qt-Apps benötigen separate Freigaben und eine sichere Sandbox.',
  'box/app':'Verwaltet gekoppelte MuPiBox Apps und den optionalen Fernzugriff.',
 'providers/spotify':'Richtet Spotify ein. Einzelne Playlists und Alben werden unter Inhalte hinzugefügt.',
 'providers/nas':'Verbindet Medienfreigaben im Netzwerk. Auf dem NAS müssen passende Zugriffsrechte bestehen.',
 'network/overview':'Beim Wechsel von Adapter oder WLAN kann die Verbindung zum Adminmenü vorübergehend abbrechen.',
 'hardware/bluetooth':'Richtet Bluetooth-Geräte ein; für die Wiedergabe den gewünschten Ausgang wählen.',
 'hardware/rfid':'Weist Karten Medien oder Aktionen zu. Einlesen löst die gespeicherte Aktion aus.',
 'hardware/power-setup':'Wählt zwischen Netzteil, MuPiHAT und OnOff SHIM und richtet Power-Taster und Status-LED ein.',
 'hardware/mupihat':'Konfiguriert Stromversorgung und Akku; physische Hardwaregrenzen bleiben bestehen.',
 'hardware/onoff-shim':'Richtet den Ein/Aus-Taster des OnOff SHIM ein; wirksam nach einem Neustart.',
 'maintenance/updates':'Installiert Updates des gewählten Kanals. Währenddessen die Box nicht ausschalten.',
 'maintenance/backup':'Stellt Einstellungen aus Sicherungen wieder her und ersetzt dabei bisherige Werte.',
 'tts/config':'Wählt die Sprachausgabe. Online-Stimmen benötigen Internetzugriff.'
};
const ADMIN_EXPLANATIONS_EN={
 'box/player':'Controls how the box starts and plays media.',
 'box/display':'Changes the box screen theme, background and startup image.',
 'box/display-power':'Controls screen brightness, dimming and timeout.',
 'box/audio':'Configures audio behaviour. Physical outputs are under Hardware.',
 'box/security':'Manage passwords plus Community-App permissions and SDK activity. Native Qt apps require separate approvals and a secure sandbox.',
  'box/app':'Manages paired MuPiBox apps and optional remote access.',
 'providers/spotify':'Connects Spotify. Add individual playlists and albums under Content.',
 'providers/nas':'Connects network media shares; NAS permissions must allow access.',
 'network/overview':'Changing an adapter or Wi-Fi network may temporarily disconnect this page.',
 'hardware/bluetooth':'Pairs Bluetooth devices; select the output to use it for audio.',
 'hardware/rfid':'Assigns media or actions to RFID tags; scanning triggers the saved action.',
 'hardware/power-setup':'Selects power hardware, power button and status LED.',
 'hardware/mupihat':'Configures battery and power within the board hardware limits.',
 'hardware/onoff-shim':'Sets up the OnOff SHIM power button; takes effect after a restart.',
 'maintenance/updates':'Installs releases from the selected channel. Do not power off during installation.',
 'maintenance/backup':'Restores a backup and replaces existing settings.',
 'tts/config':'Selects speech synthesis. Online voices need Internet connectivity.'
};
const ADMIN_FIELD_GUIDANCE={
 max_volume:['Begrenzt die maximale Lautstärke bei Tasten- und App-Steuerung.','Limits maximum volume for buttons and the app.'],
 brightness:['Legt die normale Displayhelligkeit fest. Nacht- und Energiesparregeln können sie ändern.','Sets normal brightness; night and energy rules may override it.'],
 display_idle_seconds:['Nach dieser Zeit ohne Bedienung greift die eingestellte Display-Ruheaktion.','After this idle time the selected screen action takes effect.'],
 display_idle_action:['Bei Inaktivität das Display dimmen oder abschalten, ohne die Musikwiedergabe zu beenden.','Dim or turn off the idle screen without stopping music.'],
 display_night_enabled:['Aktiviert die reduzierte Helligkeit während der festgelegten Nachtzeiten.','Enables reduced brightness during configured night hours.'],
 parental_enabled:['Aktiviert die Elternregeln, auch für Hardwaretasten und RFID-Aktionen.','Enforces parental controls, including RFID and hardware buttons.'],
 parental_allowed_start:['Beginn des erlaubten Hörzeitfensters.','Start of permitted listening hours.'],
 parental_allowed_end:['Ende des erlaubten Hörzeitfensters.','End of permitted listening hours.'],
 parental_block_output:['Verhindert den Wechsel des Audioausgangs bei aktiven Einschränkungen.','Blocks changing audio output during restrictions.'],
 parental_block_offline:['Sperrt Offline-Downloads und deren Löschen bei aktiven Einschränkungen.','Restricts offline downloads and deletion during restrictions.'],
 bluetooth_enabled:['Schaltet Bluetooth ein, wählt aber nicht automatisch einen Audioausgang.','Enables Bluetooth without automatically selecting audio output.'],
 mupihat_current:['Begrenzt den USB-Eingangsstrom. Die Platine setzt zusätzliche physische Grenzen.','Limits USB input current; the board has additional physical limits.'],
 battery_shutdown_percent:['Akkustand, bei dessen Unterschreitung die Abschaltlogik ausgelöst wird.','Battery threshold that triggers configured shutdown logic.'],
 fan_enabled:['Aktiviert die temperaturabhängige Lüfterregelung.','Enables temperature-based fan control.'],
 spotify_enabled:['Aktiviert die Spotify-Quelle; für die Wiedergabe ist eine gültige Anmeldung erforderlich.','Enables Spotify; playback also requires valid authentication.'],
 ha_discovery_enabled:['Macht die Box über automatische Erkennung für Home Assistant verfügbar.','Enables automatic discovery in Home Assistant.'],
 jellyfin_server_url:['Adresse des von der Box erreichbaren Jellyfin-Servers.','Jellyfin server URL, reachable from the box.']
};
// Mobile drawer and desktop sidebar share the exact routes, labels and
// nesting. No separate list of translated phone-only shortcuts to drift.
const MOBILE_MENU_GROUPS=['content','settings'];
let mobileExpandedGroup='';
// On phones the third level must be discoverable without hunting for a
// second, small chevron. Open the known nested groups on first use; users
// can collapse them independently using the 40px touch target.
const mobileExpandedSubgroups=new Set(['content/providers']);
function mobileRouteKey(route){return route.view+(route.subview?'/'+route.subview:'')}
function renderMobileMore(){
 const root=document.querySelector('#mobile-more-sheet .mobile-more-list');
 if(!root||typeof classicGroupRoutes!=='function'||typeof classicIcon!=='function')return;
 const query=($('mobile-more-search')?.value||'').trim().toLocaleLowerCase(locale);
 // Only the menu entries scroll; the panel title, search, and Close
 // button must remain visible even in a long expanded group.
 const priorScroll=root.scrollTop;
 root.replaceChildren();
 const current=adminCurrentRoute();
 for(const id of MOBILE_MENU_GROUPS){
  const group=ADMIN_GROUPS[id];
  // Match the desktop's complete route taxonomy, including every
  // settings subpage. Previously the mobile drawer replaced Settings with
  // only six category shortcuts, silently omitting Player/Cover Flow,
  // display settings, backup, Bluetooth and many more deep routes.
  const allRoutes=classicGroupRoutes(id);
  const routes=allRoutes.filter(route=>!(route.view==='tts'&&route.subview==='voices'&&typeof ttsMode==='function'&&ttsMode()==='online')&&adminRouteShown(route,current.view,current.subview));
  const groupTitle=t(group.label,group.fallback);
  const matchesGroup=query&&groupTitle.toLocaleLowerCase(locale).includes(query);
  const normalizedQuery=adminGlobalSearchNormalize(query);
  const visibleRoutes=routes.filter(route=>!query||matchesGroup||
   adminGlobalSearchNormalize(t(route.label,route.fallback)+' '+adminRouteSearchText(route.view,route.subview)).includes(normalizedQuery));
  if(query&&!matchesGroup&&!visibleRoutes.length)continue;
  const section=document.createElement('section');section.className='mobile-menu-group';section.dataset.mobileGroup=id;
  const open=!!query||mobileExpandedGroup===id;
  const head=document.createElement('button');head.type='button';head.className='mobile-menu-heading';head.setAttribute('aria-expanded',String(open));
  head.setAttribute('aria-controls','mobile-menu-items-'+id);
  head.append(classicIcon(id));
  const name=document.createElement('span');name.className='mobile-menu-text';name.textContent=groupTitle;head.append(name);
  if(id==='system'&&quickUpdateAvailable?.version){
   const notice=document.createElement('span');notice.className='mobile-menu-update-notice';notice.textContent=t('admin_version_available','Neue Version');head.append(notice)
  }
  head.append(classicChevron());
  head.onclick=()=>{mobileExpandedGroup=open?'':id;renderMobileMore()};
  section.append(head);
  const children=document.createElement('div');children.className='mobile-menu-children';children.id='mobile-menu-items-'+id;children.hidden=!open;
  for(let i=0;i<routes.length;i++){
   if(routes[i].categoryHeader){
    if(query&&!matchesGroup){
     let matchingChild=false;
     for(let j=i+1;j<routes.length&&!routes[j].categoryHeader;j++){
      if(visibleRoutes.includes(routes[j])){matchingChild=true;break}
     }
     if(!matchingChild)continue;
    }
    const heading=document.createElement('strong');heading.className='mobile-settings-category';
    heading.textContent=t(routes[i].label,routes[i].fallback);children.append(heading);continue
   }
   const route=routes[i];const nested=!route.nested&&routes[i+1]?.nested;
   const next=[];if(nested)while(routes[i+1]?.nested)next.push(routes[++i]);
   if(query&&!matchesGroup&&!visibleRoutes.includes(route)&&!next.some(item=>visibleRoutes.includes(item)))continue;
   const entry=document.createElement('div');entry.className='mobile-menu-entry';
   const createLink=item=>{
    const link=document.createElement('button');link.type='button';link.className='mobile-menu-link';link.dataset.mobileRoute=mobileRouteKey(item);
    const caption=document.createElement('span');caption.textContent=t(item.label,item.fallback);link.append(caption);
    // Cover Flow is a setting INSIDE the Player page, not a top-level
    // route. Name it in the phone menu so it stays discoverable without search.
    if(item.view==='box'&&item.subview==='player'){
     const hint=document.createElement('small');hint.className='mobile-menu-route-hint';
     hint.textContent=t('content_display_title','Inhaltsdarstellung')+' · '+t('content_display_coverflow','Cover Flow');
     link.append(hint);link.classList.add('has-route-hint')
    }
    if(item.view===location.hash.replace(/^#/,'').split('/')[0]&&mobileRouteKey(item)===location.hash.replace(/^#/,''))link.classList.add('active');
    return link;
   };
   if(!nested){entry.append(createLink(route));children.append(entry);continue}
   const parent=document.createElement('div');parent.className='mobile-menu-parent';parent.append(createLink(route));
   const subOpen=!!query||mobileExpandedSubgroups.has(id+'/'+route.view);
   const toggle=document.createElement('button');toggle.type='button';toggle.className='mobile-menu-subtoggle';toggle.setAttribute('aria-expanded',String(subOpen));
   const subtreeId='mobile-menu-subtree-'+id+'-'+route.view;
   toggle.setAttribute('aria-controls',subtreeId);
   toggle.setAttribute('aria-label',t(route.label,route.fallback)+' – '+(subOpen?t('admin_menu_collapse','Einklappen'):t('admin_menu_expand','Aufklappen')));
   toggle.append(classicChevron());
   toggle.onclick=()=>{const key=id+'/'+route.view;if(subOpen)mobileExpandedSubgroups.delete(key);else mobileExpandedSubgroups.add(key);renderMobileMore()};
   parent.append(toggle);entry.append(parent);
   const sub=document.createElement('div');sub.className='mobile-menu-subtree';sub.id=subtreeId;sub.hidden=!subOpen;
   for(const child of next)if(!query||matchesGroup||visibleRoutes.includes(child))sub.append(createLink(child));
   entry.append(sub);children.append(entry);
  }
  section.append(children);root.append(section);
 }
 const appEntry=document.createElement('button');appEntry.type='button';
 appEntry.className='mobile-menu-heading mobile-app-entry';
 appEntry.append(classicIcon('app'));
 const appLabel=document.createElement('span');appLabel.className='mobile-menu-text';
 appLabel.textContent=t('app_pairing_title','MuPiBox App');
 appEntry.append(appLabel,classicChevron());
 appEntry.onclick=()=>{navigateAdmin('box','app');document.querySelector('[data-mobile-more-close]')?.click()};
 root.append(appEntry);
 root.append(adminExpertToggle());
 root.scrollTop=priorScroll;
}
function applyAdminMobileLabels(){renderMobileMore()}
function applyAdminFieldGuidance(){
 for(const [name,desc] of Object.entries(ADMIN_FIELD_GUIDANCE)){
  const field=document.querySelector('#settings-form [name="'+name+'"]');
  const label=field?.closest('label');if(!label)continue;
  const toggle=label.classList.contains('toggle');
  let hint=toggle&&label.nextElementSibling?.classList.contains('admin-field-help')?label.nextElementSibling:label.querySelector(':scope > .admin-field-help');
  if(!hint){hint=document.createElement('small');hint.className='admin-field-help';if(toggle)label.after(hint);else label.append(hint)}
  hint.textContent=desc[locale==='de'?0:1];
 }
}
function renderAdminGroupNav(view,subview=''){
 const groupID=view==='quick'?'':adminGroupForRoute(view,subview);
 document.querySelectorAll('#admin-nav button[data-group]').forEach(button=>button.classList.toggle('active',view==='quick'?button.dataset.group==='dashboard':!!groupID&&button.dataset.group===groupID));
 const root=$('admin-group-nav');if(!root)return;
 root.replaceChildren();
 const group=ADMIN_GROUPS[groupID];
 document.querySelector('#admin-nav .admin-quick-links')?.remove();
 const quick=document.createElement('div');quick.className='admin-quick-links';
 const heading=document.createElement('strong');
 heading.className='admin-quick-links-heading';
 heading.textContent=t('admin_quick_links','Quick Links');
 quick.append(heading);
 for(const [v,sub,label,labelEN] of ADMIN_QUICK_LINKS){
  const button=document.createElement('button');button.type='button';button.textContent=locale==='de'?label:labelEN;
  button.title=button.textContent;button.className='admin-quick-link'+(view===v&&subview===sub?' active':'');
  button.onclick=()=>navigateAdmin(v,sub||adminDefaultSubview(v));quick.append(button);
  if(v==='quick'){
   const update=document.createElement('button');update.type='button';
   update.className='admin-quick-update';update.hidden=!quickUpdateAvailable;
   update.setAttribute('aria-label',t('admin_quick_update','Neues Update'));
   const title=document.createElement('strong');title.textContent=t('admin_quick_update','Neues Update');
   const version=document.createElement('small');version.className='admin-quick-update-version';
   version.textContent=quickUpdateAvailable?.version||'';
   update.append(document.createTextNode('↥ '),title,version);
   update.onclick=openQuickUpdatePage;
   quick.append(update)
  }
 }
 document.querySelector('#admin-nav')?.append(quick);
 root.hidden=view==='quick';
 if(typeof renderClassicSidebar==='function')renderClassicSidebar(view,subview);
 renderAdminDocsLinks(view,subview);
 // A single row of direct links. There is no area dropdown and no duplicate
 // overview tab. The group menu stays visible when navigating to subpages.
 const routes=[];
 if(groupID==='content')routes.push(...ADMIN_GROUPS.content.routes);
 else if(groupID==='settings'){
  const category=adminSettingsCategoryForRoute(view,subview);
  if(category){
   for(const [v,tab] of category.routes){
    const route={view:v,subview:tab,label:ADMIN_SUBVIEWS[v]?.tabs.find(x=>x.id===tab)?.label||
       (v==='parental'?'parental_control':v==='smart-home'?'nav_smart_home':v==='mqtt'?'smart_home_mqtt':v==='telegram'?'nav_telegram':'nav_about'),
       fallback:adminSettingRouteLabel(v,tab),icon:adminSubviewIcon(v,tab)};
    routes.push(route)
   }
  }
  else routes.push(...ADMIN_SETTINGS_CATEGORIES.map(cat=>({view:'settings',subview:cat.id,label:cat.label,fallback:cat.fallback,icon:cat.icon})));
 }
 routes.forEach(route=>{
  if(route.view==='tts'&&route.subview==='voices'&&ttsMode()==='online')return;
  if(!adminRouteShown(route,view,subview))return;
  const button=document.createElement('button');button.type='button';button.className='admin-group-link';
  button.dataset.routeView=route.view;button.dataset.subview=route.subview||'';
  const isActive=route.view===view&&(route.subview===subview||(groupID==='content'&&route.view==='providers'&&route.subview==='overview'));
  if(isActive){button.classList.add('active');button.setAttribute('aria-current','page')}
  const icon=document.createElement('span');icon.className='admin-group-icon';icon.textContent=route.icon||'•';
  const label=document.createElement('span');label.dataset.i18n=route.label;label.textContent=t(route.label,route.fallback);
  button.append(icon,label);button.onclick=()=>navigateAdmin(route.view,route.subview||adminDefaultSubview(route.view));root.append(button)
 })
}

// Every admin page links to its page on docs.mupibox.de in the admin
// language (de, en, es, fr; the other admin languages get English). The map
// mirrors docs/site/ng/pages.json; tools/docsgen tests that both agree.
const ADMIN_DOCS={'quick':'quick-controls','box/overview':'general','box/general':'general','box/player':'player','box/display-power':'display-power','box/display':'design','box/interface':'design','box/theme':'design','box/splash':'design','box/effects':'design','box/background':'design','box/audio':'audio','hardware/audio':'audio','tts/overview':'text-to-speech','tts/config':'text-to-speech','tts/voices':'text-to-speech','tts/test':'text-to-speech','tts/cache':'text-to-speech','navigation':'media-categories','providers/overview':'providers','providers/spotify':'spotify','providers/audible':'audible','providers/audiobookshelf':'providers','providers/links':'providers','providers/jellyfin':'jellyfin','providers/music-assistant':'music-assistant','providers/tidal':'music-assistant','providers/sendspin':'music-assistant','providers/nas':'nas','providers/piano':'kids-apps','providers/tonstudio':'kids-apps','providers/games':'kids-apps','providers/coloring-book':'kids-apps','providers/plugins':'kids-apps','providers/gallery':'gallery','providers/random-playback':'random-playback','network/overview':'network','network/files':'file-sharing','network/wireguard':'network','network/certificate':'network','profiles':'parental-control','parental':'parental-control','smart-home':'smart-home','mqtt':'smart-home','telegram':'smart-home','box/security':'security','box/app':'security','hardware/overview':'hardware','hardware/display':'display-touch','hardware/power-setup':'gpio-reference','hardware/mupihat':'mupihat','hardware/onoff-shim':'gpio-reference','hardware/controls':'buttons','hardware/rfid':'rfid','rfid-cards':'rfid','hardware/fan':'fan','hardware/bluetooth':'bluetooth','system/overview':'system','system/status':'system','system/performance':'system','system/display':'remote-display','system/power':'power','system/terminal':'system','maintenance/overview':'touch-ui','maintenance/ui':'touch-ui','maintenance/backup':'backup','maintenance/updates':'updates','maintenance/logs':'logs','maintenance/diagnostics':'logs','about':'about'};
const ADMIN_DOCS_LANGUAGES=['de','en','es','fr'];
function adminDocsURL(view,subview){
 const route=view+'/'+subview;
 const slug=Object.hasOwn(ADMIN_DOCS,route)?ADMIN_DOCS[route]:Object.hasOwn(ADMIN_DOCS,view)?ADMIN_DOCS[view]:undefined;
 if(typeof slug!=='string'||! /^[a-z0-9-]+$/.test(slug))return 'https://docs.mupibox.de/ng/';
 const lang=ADMIN_DOCS_LANGUAGES.includes(locale)?locale:'en';
 return 'https://docs.mupibox.de/ng/'+lang+'/'+(slug?slug+'/':'')
}
function renderAdminDocsLinks(view,subview){
 const url=adminDocsURL(view,subview);
 // One contextual help link in the right-hand toolbar; no duplicated
 // documentation links inside pages or extra setup/GPIO buttons.
 const global=$('admin-context-docs');
 if(global){global.href=url;global.title=t('admin_docs_link_title','Open help for this page');
  const caption=global.querySelector('span');if(caption)caption.textContent=t('admin_docs_link','Help')}
}
const ADMIN_SUBVIEWS={
 box:{tabs:[
  {id:'overview',label:'admin_subnav_overview',fallback:'Übersicht'},
  {id:'general',label:'general',fallback:'Allgemein',legends:['general','box_language_title','hostname_title','additional_hostnames_title','timezone_title','oled_title','display_extras_title','own_screens_title','clock_format_title'],desc:'admin_desc_box_general'},
  {id:'player',label:'admin_subnav_player_behavior',fallback:'Player & Verhalten',legends:['player_settings_title','content_display_title'],desc:'admin_desc_box_player'},
  {id:'display-power',label:'admin_subnav_display_power',fallback:'Display & Energie',legends:['display_power'],desc:'admin_desc_box_display_power'},
  {id:'display',label:'admin_subnav_customizing',fallback:'Aussehen',legends:[],desc:'admin_desc_box_display',inOverview:false},
  {id:'interface',label:'interface_settings_title',fallback:'Bedienoberfläche',legends:['classic_home']},
  {id:'theme',label:'theme',fallback:'Theme',legends:['theme'],desc:'admin_desc_box_display'},
  {id:'splash',label:'splash_title',fallback:'Splashscreen',legends:['splash_title']},
  {id:'effects',label:'effects_title',fallback:'Effekte',legends:['effects_title']},
  {id:'background',label:'app_background_title',fallback:'Anwendungshintergrund',legends:['app_background_title']},
  {id:'audio',label:'nav_box_volume_sounds',fallback:'Lautstärke & Sounds',legends:['audio'],desc:'admin_desc_box_audio'},
  {id:'security',label:'security',fallback:'Sicherheit',legends:['security','system_access_title','community_security_title'],extras:['#password-warning'],desc:'admin_desc_box_security',inOverview:false},
  {id:'app',label:'app_pairing_title',fallback:'MuPiBox App',legends:['app_pairing_title','parental_parent_app_title'],desc:'admin_desc_box_app',inOverview:false}
 ]},
 network:{tabs:[
  {id:'overview',label:'netstatus_tab',fallback:'Status',pageTitle:'network_status_title',legends:['network_status_title'],desc:'admin_desc_network_overview'},
  {id:'files',label:'admin_subnav_files',fallback:'Dateifreigabe',legends:['samba_title'],desc:'admin_desc_network_files',inOverview:false},
  {id:'wireguard',label:'wireguard_title',fallback:'WireGuard',legends:['wireguard_title'],desc:'wireguard_hint',inOverview:false},
  {id:'certificate',label:'certificate_title',fallback:'HTTPS-Zertifikat',legends:['certificate_title'],desc:'certificate_hint',inOverview:false}
 ]},
 providers:{tabs:[
  {id:'overview',label:'admin_subnav_overview',fallback:'Übersicht',extras:['#providers-view > .guide']},
  {id:'audible',label:'admin_subnav_audible',fallback:'Audible',legendTexts:['Audible'],desc:'admin_desc_provider_audible'},
  {id:'jellyfin',label:'admin_subnav_jellyfin',fallback:'Jellyfin',legendTexts:['Jellyfin'],desc:'admin_desc_provider_jellyfin'},
  {id:'music-assistant',label:'admin_subnav_music_assistant',fallback:'Music Assistant',legendTexts:['Music Assistant'],desc:'admin_desc_provider_music_assistant'},
  {id:'nas',label:'admin_subnav_nas',fallback:'NAS',legends:['nas_title'],desc:'admin_desc_provider_nas'},
  {id:'tonstudio',label:'admin_subnav_tonstudio',fallback:'Tonstudio',legends:['tonstudio_service_title'],desc:'tonstudio_service_hint'},
  {id:'plugins',label:'plugins_title',fallback:'Community-Apps',legends:['plugins_title','statusbar_title'],desc:'plugins_intro'},
  {id:'audiobookshelf',label:'admin_subnav_audiobookshelf',fallback:'Audiobookshelf',legends:['abs_stream_title'],desc:'abs_stream_hint'},
  {id:'links',label:'admin_subnav_links',fallback:'Links',legends:['community_links_title'],desc:'community_links_hint'},
  {id:'gallery',label:'admin_subnav_gallery',fallback:'Fotogalerie',legends:['gallery_service_title'],desc:'gallery_service_hint'},
  {id:'random-playback',label:'random_playback_title',fallback:'Zufallswiedergabe',legends:['random_playback_title'],desc:'random_playback_description'},
  {id:'sendspin',label:'admin_subnav_sendspin',fallback:'Sendspin',legendTexts:['Sendspin'],desc:'admin_desc_service_sendspin'},
  {id:'tidal',label:'tidal_title',fallback:'TIDAL',legends:['tidal_app_title','tidal_ma_legend'],
   // The app is only mentioned where it is installed.
   get desc(){return adminIntegrations?.tidal?'tidal_provider_hint':'tidal_ma_hint'}},
  {id:'spotify',label:'admin_subnav_spotify',fallback:'Spotify',legendTexts:['Spotify'],desc:'admin_desc_provider_spotify'}
 ]},
 hardware:{tabs:[
  {id:'overview',label:'admin_subnav_overview',fallback:'Übersicht'},
  {id:'display',label:'admin_subnav_display',fallback:'Display & Touch',legends:['display_hardware_title','display_output_title'],desc:'admin_desc_hardware_display'},
  {id:'power-setup',label:'power_setup_title',fallback:'Stromversorgung & Power',legends:['power_setup_title'],desc:'admin_desc_hardware_power'},
  {id:'mupihat',label:'mupihat_title',fallback:'MuPiHAT',legends:['mupihat_title'],desc:'admin_desc_hardware_mupihat'},
  {id:'onoff-shim',label:'onoff_shim_title',fallback:'OnOff SHIM',legends:['onoff_shim_title'],desc:'admin_desc_hardware_onoff_shim'},
  {id:'audio',label:'audio_output_title',fallback:'Audio',legends:['audio_output_title'],desc:'admin_desc_hardware_audio'},
  {id:'controls',label:'admin_subnav_controls',fallback:'Tasten',legends:['buttons_title','rotary_title','inputs_title'],extras:['#gpio-inventory-section'],desc:'admin_desc_hardware_controls'},
  {id:'rfid',label:'rfid_title',fallback:'RFID',legends:['rfid_title','ble_reader_title'],desc:'admin_desc_hardware_rfid'},
  {id:'fan',label:'fan_title',fallback:'Lüfter',legends:['fan_title'],desc:'admin_desc_hardware_fan'},
  {id:'bluetooth',label:'bluetooth',fallback:'Bluetooth',legends:['bluetooth','phone_title','remote_title'],desc:'admin_desc_hardware_bluetooth'}
 ]},
 system:{tabs:[
  {id:'status',label:'admin_subnav_status',fallback:'Status',legends:['system_live_status'],desc:'admin_desc_system_status'},
  {id:'display',label:'admin_subnav_remote_display',fallback:'Display & Remote',legends:['display_preview','remote_display_title'],desc:'admin_desc_system_display'},
  {id:'performance',label:'admin_subnav_cpu_boot',fallback:'CPU & Bootleistung',legends:['system_tuning'],desc:'admin_desc_system_performance'},
  {id:'power',label:'admin_subnav_power',fallback:'Neustart & Power',legends:['power_controls','bootloader_title'],desc:'admin_desc_system_power'},
  {id:'terminal',label:'terminal_title',fallback:'Browser-Terminal',legends:['terminal_title'],desc:'terminal_intro',inOverview:false},
 ]},
 maintenance:{tabs:[
  {id:'ui',label:'admin_subnav_touch_ui',fallback:'Touch-Oberfläche',legends:['touch_ui'],desc:'admin_desc_maintenance_ui'},
  {id:'diagnostics',label:'diagnostics_title',fallback:'Diagnose / Fehler melden',legends:['diagnostics_title'],desc:'diagnostics_intro'},
  {id:'backup',label:'backup_restore',fallback:'Backup',legends:['backup_restore'],desc:'admin_desc_maintenance_backup'},
  {id:'updates',label:'alpha_updates',fallback:'Updates',legends:['alpha_updates'],desc:'admin_desc_maintenance_updates'},
  {id:'logs',label:'logs_title',fallback:'Protokolle',legends:['logs_title'],desc:'admin_desc_maintenance_logs'}
 ]},
 tts:{tabs:[
  {id:'overview',label:'admin_subnav_overview',fallback:'Übersicht'},
  {id:'config',label:'tts_config_title',fallback:'Konfiguration',legends:['tts_config_title'],desc:'admin_desc_tts_config'},
  {id:'voices',label:'tts_voice_catalog_tab',fallback:'Stimmen',legends:['tts_voice_catalog_title'],desc:'admin_desc_tts_voices'},
  {id:'test',label:'tts_test_title',fallback:'Stimme testen',legends:['tts_test_title'],desc:'admin_desc_tts_test'},
  {id:'cache',label:'admin_subnav_cache',fallback:'Cache',legends:['tts_status_title','tts_cache_actions_title'],desc:'admin_desc_tts_cache'}
 ]}
};
// One navigation taxonomy for desktop, phone, breadcrumb and Dashboard.
// Keep the existing route keys: old bookmarks, dirty settings protection,
// server storage, and settings API actions remain unchanged.
const ADMIN_SETTINGS_CATEGORIES=[
 {id:'appearance',label:'nav_settings_appearance',fallback:'Aussehen',icon:'◈',routes:[['box','theme'],['box','interface'],['box','splash'],['box','background'],['box','effects'],['box','display-power']]},
 {id:'box',label:'nav_settings_box',fallback:'Box & Bedienung',icon:'▶',routes:[['box','general'],['box','player'],['box','audio'],['tts','config'],['tts','voices'],['tts','test'],['tts','cache']]},
 {id:'hardware',label:'nav_hardware',fallback:'Hardware',icon:'▣',routes:[['hardware','display'],['hardware','audio'],['hardware','power-setup'],['hardware','mupihat'],['hardware','onoff-shim'],['hardware','controls'],['hardware','rfid'],['hardware','fan'],['hardware','bluetooth']]},
 {id:'network',label:'nav_network',fallback:'Verbindungen',icon:'⌁',routes:[['network','overview'],['network','files'],['network','wireguard'],['network','certificate'],['smart-home',''],['mqtt',''],['telegram','']]},
 {id:'family',label:'nav_settings_family',fallback:'Familie & Schutz',icon:'♙',routes:[['profiles',''],['parental',''],['box','security']]},
 {id:'system',label:'nav_group_system',fallback:'System & Wartung',icon:'⌘',routes:[['system','status'],['system','display'],['system','performance'],['system','power'],['system','terminal'],['maintenance','diagnostics'],['maintenance','ui'],['maintenance','backup'],['maintenance','updates'],['maintenance','logs'],['about','']]},
];
// A group within Box & Bedienung, without changing underlying TTS routes.
function adminSettingsSubgroupForRoute(view,subview=''){
 if(view==='tts' && ['config','voices','test','cache'].includes(subview)){
  return {id:'tts',label:'nav_box_tts_group',fallback:'Text-to-Speech (TTS)'};
 }
 return null;
}
function adminPageRoute(view,subview=''){
 return view+(subview?'/'+subview:'')
}
function adminSettingsCategoryForRoute(view,subview=''){
 return ADMIN_SETTINGS_CATEGORIES.find(group=>group.routes.some(([v,tab])=>v===view&&tab===(subview||'')))||null
}
function adminSettingRouteLabel(view,subview=''){
 const tab=ADMIN_SUBVIEWS[view]?.tabs.find(item=>item.id===subview);
 if(tab)return t(tab.pageTitle||tab.label,tab.fallback);
 if(view==='profiles')return t('profile_manage_title','Benutzerprofile');
 if(view==='parental')return t('parental_control','Elternkontrolle');
 if(view==='smart-home')return t('nav_smart_home','Smart Home');
 if(view==='mqtt')return t('smart_home_mqtt','MQTT');
 if(view==='telegram')return t('nav_telegram','Telegram');
 if(view==='about')return t('nav_about','Über');
 if(view==='navigation')return t('nav_content','Medien & Kategorien');
 if(view==='rfid-cards')return t('rfid_cards_title','RFID-Karten');
 return t(ADMIN_GROUPS.content.routes.find(r=>r.view===view)?.label||view,view);
}

let adminNavigationReady=false;
// Lightweight client-side route search: searches existing pages, never settings values.
// Results always use navigateAdmin so unsaved-change protection and deep links are kept.
const ADMIN_GLOBAL_SEARCH_SYNONYMS={
 'box/player':'wiedergabe play pause resume fortschritt shuffle coverflow cover flow Inhaltsdarstellung darstellungsmodus horizontal vertikal anzeige blättern',
 'box/display':'theme design hintergrund splashscreen startbild farben',
 'box/display-power':'standby idle helligkeit dimmen bildschirm',
 'box/audio':'lautstarke lautstaerke equalizer klang spotify volume',
 'box/app':'pairing app fernzugriff koppeln',
 'box/security':'kennwort passwort login anmeldung sicherheit community apps berechtigungen freigaben qt laufzeit aktivität',
 'network/overview':'wlan wlan0 wlan1 eth0 lan adapter dhcp wifi netzwerk ip gateway dns',
 'network/files':'samba smb dateifreigabe',
 'network/wireguard':'vpn wireguard nas tunnel fernzugriff',
 'network/certificate':'https tls ssl zertifikat certificate letsencrypt acme dns domain inwx desec cloudflare hetzner netcup',
 'providers/nas':'nas netzwerkordner freigabe scan medien',
 'providers/audiobookshelf':'audiobookshelf horbuch hoerbuch',
 'providers/links':'links webseiten url favoriten',
 'providers/spotify':'spotify account login connect',
 'providers/audible':'audible horbuch hoerbuch',
 'providers/gallery':'fotos fotoalbum diashow bilder galerie',
 'providers/random-playback':'zufall zufallswiedergabe shuffle',
 'hardware/rfid':'barcode reader scanner usb pn532 nfc',
 'rfid-cards':'rfid karten zuordnung belohnung bonuszeit hoerzeit player steuerung hoerspiel',
 'hardware/controls':'gpio drehregler tasten taster buttons doppeltaster drehknopf touch kind profil adresse ip',
 'hardware/onoff-shim':'onoffshim onoff shim pimoroni ein aus taster power button abschalten',
 'hardware/power-setup':'stromversorgung power taste ein ausschalten standard gpio led gpio3',
 'hardware/mupihat':'akku batterie strom laden hat',
 'hardware/fan':'lufter luefter pwm temperatur fan',
 'hardware/bluetooth':'bluetooth kopfhorer kopfhoerer fernbedienung remote presenter media keys tasten handy stream smartphone lautsprecher a2dp koppeln',
 'system/status':'temperatur cpu ram speicher laufzeit status',
 'system/performance':'bootzeit cpu leistung ram performance',
 'maintenance/updates':'update version aktualisieren release community apps',
 'maintenance/backup':'sicherung wiederherstellen backup',
 'profiles':'profile profiles user users user profile user profiles user account user accounts account accounts benutzer benutzerkonto benutzerkonten benutzerverwaltung nutzer nutzerkonto profil profile profilverwaltung kinder kind famille profil utilisateur perfiles usuario profili utente gebruikersprofielen användarprofiler',
 'parental':'elternkontrolle spielzeit horzeit hoerzeit kindersicherung',
 'navigation':'medien kategorie inhalte alben mixed media',
 'tts/config':'text to speech stimme sprachansage tts'
};
function adminGlobalSearchNormalize(value){
 return String(value||'').normalize('NFD').replace(/[\u0300-\u036f]/g,'').toLowerCase().replace(/ß/g,'ss').trim()
}
// Use the actual settings controls (not only page titles) to find routes.
// The page schema is shared with desktop. Only static translated labels and
// choices are indexed; never include user-entered values or provider data.
function adminRouteSearchText(view,subview=''){
 const route=adminPageRoute(view,subview),section=document.querySelector('[data-admin-view="'+view+'"]');
 const aliases=ADMIN_GLOBAL_SEARCH_SYNONYMS[route]||'';
 if(!section||!subview)return aliases;
 const parts=[aliases];
 for(const fieldset of section.querySelectorAll(':scope > fieldset[data-admin-subview]')){
  if(fieldset.dataset.adminSubview!==subview)continue;
  fieldset.querySelectorAll('legend[data-i18n], label [data-i18n], option[data-i18n], .content-display-choice [data-i18n], .player-mode-choice [data-i18n]').forEach(el=>{
   const fallback=el.textContent||'';
   parts.push(t(el.dataset.i18n,fallback),fallback,el.dataset.i18n||'');
  });
 }
 return parts.join(' ');
}
function adminGlobalSearchEntries(){
 const entries=[],seen=new Set();
 function add(view,subview,label,desc=''){
  const key=view+(subview?'/'+subview:'');if(seen.has(key))return;
  if(!document.querySelector('[data-admin-view="'+view+'"]')||!adminRouteShown({view,subview}))return;
  seen.add(key);
  const group=ADMIN_GROUPS[adminGroupForRoute(view,subview)];
  entries.push({view,subview,key,title:label,description:desc,group:group?t(group.label,group.fallback):'',icon:adminSubviewIcon(view,subview)})
 }
 for(const [view,cfg] of Object.entries(ADMIN_SUBVIEWS)){
  for(const tab of cfg.tabs){
   if(tab.id==='overview'&&view!=='network'&&view!=='providers')continue;
   add(view,tab.id,t(tab.pageTitle||tab.label,tab.fallback),tab.desc?t(tab.desc,''):'')
  }
 }
 for(const group of Object.values(ADMIN_GROUPS)){
  for(const route of group.routes){
   if(route.view==='box'&&route.subview==='overview')continue;
   add(route.view,route.subview,t(route.label,route.fallback))
  }
 }
 add('quick','','Schnellsteuerung','Wiedergabe, Lautstärke, Systemstatus');
 add('navigation','','Medien & Kategorien','Alben, Quellen, Mixed Media');
 add('parental','',t('parental_control','Elternkontrolle'),'Hörzeiten und Sperren');
 add('smart-home','',t('nav_smart_home','Smart Home'),'Home Assistant HACS WLED Licht');
 add('mqtt','',t('smart_home_mqtt','MQTT'),'MQTT Broker Discovery');
 add('telegram','',t('nav_telegram','Telegram'),'Telegram Bot Chat');
 return entries
}
const PROFILE_SEARCH_TERMS=new Set(['profile','profiles','user','users','user profile','user profiles','user account','user accounts','benutzer','benutzerkonto','benutzerkonten','benutzerverwaltung','nutzer','nutzerkonto','profil','profile','profilverwaltung']);
function adminGlobalSearchMatches(query){
 const terms=adminGlobalSearchNormalize(query).split(/\s+/).filter(Boolean);
 if(!terms.length)return [];
 return adminGlobalSearchEntries().map(item=>{
  const title=adminGlobalSearchNormalize(item.title),all=adminGlobalSearchNormalize([
   item.title,item.description,item.group,item.key,adminRouteSearchText(item.view,item.subview)
  ].join(' '));
  if(!terms.every(term=>all.includes(term)))return null;
  return {...item,score:terms.reduce((score,term)=>score+(title===term?10:title.startsWith(term)?5:title.includes(term)?3:1),0)+(item.key==='profiles'&&PROFILE_SEARCH_TERMS.has(terms.join(' '))?100:0)}
 }).filter(Boolean).sort((a,b)=>b.score-a.score||a.title.localeCompare(b.title)).slice(0,12)
}
function renderAdminGlobalSearch(){
 const input=document.getElementById('admin-global-search-input');
 const results=document.getElementById('admin-global-search-results');
 const status=document.getElementById('admin-global-search-status');
 if(!input||!results||!status)return;
 results.replaceChildren();
 const query=input.value.trim();
 if(!query){status.textContent=t('admin_search_hint','Suche z. B. nach WLAN, Barcode, Spotify, Lüfter oder Updates.');return}
 const matches=adminGlobalSearchMatches(query);
 status.textContent=matches.length?t('admin_search_matches','{count} passende Bereiche').replace('{count}',String(matches.length)):t('admin_search_empty','Keine Einstellung gefunden. Versuche einen anderen Begriff.');
 for(const item of matches){
  const button=document.createElement('button');button.type='button';button.className='admin-global-search-result';
  const icon=document.createElement('span');icon.className='admin-global-search-icon';icon.textContent=item.icon;
  const details=document.createElement('span');details.className='admin-global-search-detail';
  const title=document.createElement('strong');title.textContent=item.title;
  const sub=document.createElement('small');sub.textContent=[item.group,item.description,!adminExpertMode()&&adminExpertRoute(item.view,item.subview)?t('admin_expert_mode','Expertenmodus'):''].filter(Boolean).join(' · ');
  details.append(title,sub);
  const arrow=document.createElement('span');arrow.textContent='›';arrow.setAttribute('aria-hidden','true');
  button.append(icon,details,arrow);
  button.addEventListener('click',()=>{document.getElementById('admin-global-search-dialog').close();navigateAdmin(item.view,item.subview)});
  results.append(button)
 }
}
function initAdminGlobalSearch(){
 const dialog=document.getElementById('admin-global-search-dialog');
 const input=document.getElementById('admin-global-search-input');
 const open=document.getElementById('admin-global-search-open');
 if(!dialog||!input||!open)return;
 const show=()=>{if(!authState.authenticated)return;input.value='';renderAdminGlobalSearch();if(!dialog.open)dialog.showModal();input.focus()};
 open.addEventListener('click',show);
 document.getElementById('admin-global-search-close').addEventListener('click',()=>dialog.close());
 input.addEventListener('input',renderAdminGlobalSearch);
 input.addEventListener('keydown',event=>{
  if(event.key==='ArrowDown'){const first=dialog.querySelector('.admin-global-search-result');if(first){event.preventDefault();first.focus()}}
  if(event.key==='Enter'){const first=dialog.querySelector('.admin-global-search-result');if(first){event.preventDefault();first.click()}}
 });
 dialog.addEventListener('click',event=>{if(event.target===dialog)dialog.close()});
 document.addEventListener('keydown',event=>{
  if((event.ctrlKey||event.metaKey)&&event.key.toLowerCase()==='k'&&authState.authenticated){event.preventDefault();show()}
 });
}
function adminDefaultSubview(view){const cfg=ADMIN_SUBVIEWS[view];if(!cfg)return '';if(view==='box'&&document.documentElement.dataset.theme!=='admin-mobile')return 'general';return (cfg.tabs.find(tab=>tab.id==='overview')||cfg.tabs[0]).id}
function adminFieldsetMatches(fieldset,tab){
 const legend=fieldset.querySelector(':scope > legend');
 const key=legend?.dataset.i18n||'';
 const text=(legend?.textContent||'').trim();
 return (tab.legends||[]).includes(key)||(tab.legendTexts||[]).includes(text)
}
function adminSubviewBrandIcon(view,id){
 if(view!=='providers')return '';
 return {tidal:'/admin/icons/providers/tidal.svg',spotify:'/admin/icons/providers/spotify.svg',audible:'/admin/icons/providers/audible.svg',jellyfin:'/admin/icons/providers/jellyfin.svg','music-assistant':'/admin/icons/providers/music-assistant.svg',nas:'/admin/icons/providers/nas.svg',sendspin:'/admin/icons/providers/sendspin.svg',piano:'/admin/icons/providers/piano.svg',tonstudio:'/admin/icons/providers/tonstudio.svg',games:'/admin/icons/providers/games.svg','coloring-book':'/admin/icons/providers/coloring-book.svg',gallery:'/admin/icons/providers/gallery.svg','random-playback':'/admin/icons/providers/random-playback.svg',plugins:'/admin/icons/providers/plugins.svg',links:'/admin/icons/providers/links.svg',audiobookshelf:'/admin/icons/providers/audiobookshelf.svg'}[id]||''
}
function adminSubviewIcon(view,id){
 for(const group of Object.values(ADMIN_GROUPS)){const route=(group.routes||[]).find(item=>item.view===view&&item.subview===id);if(route?.icon)return route.icon}
 const icons={overview:'⌂',general:'▦',player:'▶','display-power':'☼',display:'▣',audio:'♪',security:'◉',wifi:'⌁',files:'▤',audible:'◖',jellyfin:'J','music-assistant':'M',tidal:'T',piano:'♬',tonstudio:'♫',games:'★','coloring-book':'✎',gallery:'▧','random-playback':'🎲',nas:'▦',sendspin:'S',spotify:'♫',mupihat:'▣','power-setup':'⏻',controls:'⌨',rfid:'◇',fan:'≋',bluetooth:'B',status:'●',performance:'⌁',power:'⏻',ui:'▣',backup:'↥',updates:'↻',config:'⚙',voices:'A',test:'▶',cache:'▤'};
 return icons[id]||'•'
}
function initAdminNavigation(){
 if(adminNavigationReady)return;
 Object.entries(ADMIN_SUBVIEWS).forEach(([view,cfg])=>{
  const section=document.querySelector('[data-admin-view="'+view+'"]');
  if(!section)return;
  const bar=document.createElement('div');bar.className='admin-subnav';bar.dataset.forView=view;bar.setAttribute('role','tablist');
  cfg.tabs.forEach(tab=>{
   const button=document.createElement('button');button.type='button';button.dataset.subview=tab.id;button.dataset.i18n=tab.label;button.textContent=t(tab.label,tab.fallback);button.setAttribute('role','tab');button.onclick=()=>navigateAdmin(view,tab.id);bar.append(button)
  });
  (cfg.links||[]).forEach(item=>{
   const link=document.createElement('a');link.id=item.id;link.className='admin-subnav-link';link.href='#';link.target='_blank';link.rel='noopener noreferrer';link.dataset.i18n=item.label;link.textContent=t(item.label,item.fallback);link.setAttribute('role','link');bar.append(link)
  });
  const anchor=section.querySelector(':scope > .section-head, :scope > h1');
  if(anchor)anchor.after(bar);else section.prepend(bar);
  const overview=document.createElement('div');overview.className='admin-overview-grid';overview.dataset.overviewFor=view;
  cfg.tabs.filter(tab=>tab.id!=='overview'&&tab.inOverview!==false).forEach(tab=>{
   const card=document.createElement('button');card.type='button';card.className='admin-overview-card';card.dataset.subview=tab.id;card.dataset.icon=adminSubviewIcon(view,tab.id);card.onclick=()=>navigateAdmin(view,tab.id);
   const brandIcon=adminSubviewBrandIcon(view,tab.id);
   if(brandIcon){const img=document.createElement('img');img.className='admin-overview-brand-icon';img.src=brandIcon;img.alt='';img.loading='lazy';card.classList.add('has-brand-icon');card.prepend(img)}
   const title=document.createElement('strong');title.dataset.i18n=tab.label;title.textContent=t(tab.label,tab.fallback);
   const desc=document.createElement('span');if(tab.desc)desc.dataset.i18n=tab.desc;desc.textContent=tab.desc?t(tab.desc,''):t('admin_open_section','Einstellungen öffnen');
   const open=document.createElement('em');open.textContent='›';open.setAttribute('aria-hidden','true');
   card.append(title,desc,open);overview.append(card)
  });
  const help=document.createElement('p');help.className='admin-inline-help';
  bar.after(help);
  bar.after(overview);
  section.querySelectorAll(':scope > fieldset').forEach(fieldset=>{
   const tab=cfg.tabs.find(item=>adminFieldsetMatches(fieldset,item));
   if(tab)fieldset.dataset.adminSubview=tab.id
  });
  cfg.tabs.forEach(tab=>(tab.extras||[]).forEach(selector=>section.querySelectorAll(selector).forEach(el=>el.dataset.adminSubview=tab.id)))
 });
 adminNavigationReady=true
}
function renderAdminSubview(view,requested){
 const cfg=ADMIN_SUBVIEWS[view];if(!cfg)return '';
 const normalized=view==='box'&&requested==='overview'&&document.documentElement.dataset.theme!=='admin-mobile'?'general':requested;
 const selected=cfg.tabs.some(tab=>tab.id===normalized)?normalized:adminDefaultSubview(view);
 const section=document.querySelector('[data-admin-view="'+view+'"]');
 if(section)section.dataset.activeSubview=selected;
 // data-unavailable: a section the box does not support (e.g. no bootloader EEPROM) stays hidden.
 section?.querySelectorAll('[data-admin-subview]').forEach(el=>{el.hidden=(el.dataset.adminSubview!==selected)||el.dataset.unavailable==='1'});
 const overview=section?.querySelector('[data-overview-for="'+view+'"]');if(overview)overview.hidden=selected!=='overview';
 const help=section?.querySelector('.admin-inline-help');
 if(help){const description=ADMIN_EXPLANATIONS[view+'/'+selected]||cfg.tabs.find(tab=>tab.id===selected)?.desc;
  help.textContent=(locale==='de'?ADMIN_EXPLANATIONS:ADMIN_EXPLANATIONS_EN)[view+'/'+selected]||(description?t(description,''):'');
  help.hidden=selected==='overview'||!help.textContent;}
 section?.querySelectorAll('.admin-subnav button').forEach(button=>{const active=button.dataset.subview===selected;button.classList.toggle('active',active);button.setAttribute('aria-selected',String(active));button.hidden=!adminRouteShown({view,subview:button.dataset.subview},view,selected)});
 overview?.querySelectorAll('.admin-overview-card').forEach(card=>{card.hidden=!adminRouteShown({view,subview:card.dataset.subview},view,selected)});
 if(view==='tts')syncTTSLocalCatalogVisibility();
 if(view==='system')renderSystemSubviewHeading(selected);
 if(view==='network')renderNetworkSubviewHeading(selected);
 return selected
}
// The status page names itself; the other pages keep the area's title.
function renderNetworkSubviewHeading(subview){
 const title=document.querySelector('#network-view>.section-head h1'),intro=document.querySelector('#network-view>.section-head p');
 if(!title||!intro)return;
 const status=subview==='overview';
 title.dataset.i18n=status?'network_status_title':'network_title';
 intro.dataset.i18n=status?'netstatus_intro':'network_intro';
 title.textContent=t(title.dataset.i18n,title.textContent);
 intro.textContent=t(intro.dataset.i18n,intro.textContent);
}
function renderSystemSubviewHeading(subview){
 const tab=ADMIN_SUBVIEWS.system.tabs.find(item=>item.id===subview);
 const title=$('system-page-title'),intro=$('system-page-intro'),refresh=$('refresh-system');
 if(!title||!intro||!tab)return;
 title.textContent=t(tab.label,tab.fallback);
 title.dataset.i18n=tab.label;
 const hintKey={
  status:'system_intro',
  display:'admin_desc_system_display',
  performance:'performance_hint',
  power:'admin_desc_system_power',
  terminal:'terminal_intro'
 }[subview]||'system_intro';
 intro.textContent=t(hintKey,'');
 intro.dataset.i18n=hintKey;
 if(refresh)refresh.hidden=!['status','performance'].includes(subview);
}
// The former page "Wi-Fi & adapters" is part of the status page now.
function adminMovedRoute(view,subview){return view==='network'&&subview==='wifi'?'overview':subview}
function navigateAdmin(view,subview){
 subview=adminMovedRoute(view,subview);
 const known=!!document.querySelector('[data-admin-view="'+view+'"]');if(!known)view='quick';
 const normalized=view==='box'&&subview==='display'?'theme':view==='box'&&subview==='overview'&&document.documentElement.dataset.theme!=='admin-mobile'?'general':subview;
 let selected=view==='settings'?(ADMIN_SETTINGS_CATEGORIES.some(cat=>cat.id===subview)?subview:''):ADMIN_SUBVIEWS[view]&&ADMIN_SUBVIEWS[view].tabs.some(tab=>tab.id===normalized)?normalized:adminDefaultSubview(view);
 if(adminRouteBlocked(view,selected)){
  const fallback=adminExpertFallbackRoute(view,selected);
  view=fallback.view;selected=fallback.subview;
 }
 const hash='#'+encodeURIComponent(view)+(selected?'/'+encodeURIComponent(selected):'');
 if(typeof adminBeforeRouteChange==='function'&&!adminBeforeRouteChange(hash))return;
 if(location.hash===hash)showView(view,selected);else location.hash=hash
}
// Choose the page and subpage synchronously once authentication succeeds.
// Full data loading can take several seconds (or fail for one provider); it
// must never expose the unfiltered Box form or leave the wrong page on screen.
function primeAdminRouteShell(){
 const parts=location.hash.replace(/^#/, '').split('/').map(part=>decodeURIComponent(part||''));
 let view=document.querySelector('[data-admin-view="'+parts[0]+'"]')?parts[0]:'quick';
 let subview=adminMovedRoute(view,parts[1])||adminDefaultSubview(view);
 if(view==='system'&&subview==='overview')subview='status';
 if(view==='box'&&subview==='display')subview='theme';
 if(adminRouteBlocked(view,subview)){
  const fallback=adminExpertFallbackRoute(view,subview);
  view=fallback.view;subview=fallback.subview;
 }
 document.querySelectorAll('[data-admin-view]').forEach(section=>{section.hidden=section.dataset.adminView!==view});
 if(view==='settings'){
  subview=ADMIN_SETTINGS_CATEGORIES.some(cat=>cat.id===subview)?subview:'';
  document.querySelector('[data-admin-view="settings"]').dataset.activeSubview=subview;
  if(typeof renderAdminSettingsLanding==='function')renderAdminSettingsLanding(subview);
 }else subview=renderAdminSubview(view,subview)||subview;
 updateMobileNav(view,subview);
 renderAdminGroupNav(view,subview);
 if(typeof renderAdminPath==='function')renderAdminPath(view,subview);
 if(typeof renderClassicPageOutline==='function')renderClassicPageOutline(view,subview);
}
function restoreAdminRoute(){
 if(!authState.authenticated)return;
 if(typeof adminHandleHashChange==='function'&&!adminHandleHashChange(location.hash))return;
 // The plain /admin/ entry (including after login or reload) always starts
 // with Quick controls. Explicit deep links such as #system/dietpi still work.
 const parts=location.hash.replace(/^#/,'').split('/').map(part=>decodeURIComponent(part||''));
 const view=document.querySelector('[data-admin-view="'+parts[0]+'"]')?parts[0]:'quick';
 parts[1]=adminMovedRoute(view,parts[1]);
 if(view==='system'&&parts[1]==='overview')parts[1]='status';
 if(view==='box'&&parts[1]==='display')parts[1]='theme';
 showView(view,parts[1]||adminDefaultSubview(view))
}
const typeKeys={library:'type_library',path:'type_path',limit:'type_limit',book:'type_audible_book',artist:'type_artist',playlist:'type_playlist',album:'type_album',track:'type_track',url:'type_url',feed:'type_feed',show:'type_ard_show'};

async function request(path,options={}){
 const {skipLoginOn401=false,...fetchOptions}=options;
 const headers=fetchOptions.body instanceof FormData?{...(fetchOptions.headers||{})}:{'Content-Type':'application/json',...(fetchOptions.headers||{})};const r=await fetch(path,{...fetchOptions,headers});
 const data=await r.json().catch(()=>({}));
 if(r.status===401&&!skipLoginOn401&&path!=='/api/admin/login'){showLogin()}
 // 428: the box has no Admin password yet and answers only the first-run setup.
 if(r.status===428){showSetup()}
 if(!r.ok){const error=new Error(data.error||('HTTP '+r.status));error.code=data.code||'';error.status=r.status;error.data=data;throw error}
 return data
}
function t(key,fallback=''){return translations[key]||fallback||key}
// Full-screen image uploads: the box rejects images whose decoding would
// need more memory than it can spare and reports the numbers.
function imageUploadErrorMessage(error){
 if(error?.code!=='image_too_large_for_memory')return error?.message||String(error);
 const data=error.data||{};
 return t('image_too_large_for_memory','This image is too large for this box: {width}×{height} pixels need about {needed} MB of memory, {available} MB are available. Please use a smaller image, for example a JPEG with 1920×1080 pixels.')
  .replace('{width}',String(data.width??'?')).replace('{height}',String(data.height??'?'))
  .replace('{needed}',String(data.needed_mb??'?')).replace('{available}',String(data.available_mb??'?'))
}
async function setLocale(language){
 const requested=(language||'en').toLowerCase().split('-')[0];
 const englishResponse=await fetch('/admin/locales/en.json',{cache:'no-store'});
 if(!englishResponse.ok)throw new Error('English Admin locale is unavailable');
 const english=await englishResponse.json();
 let selected=requested,localized={};
 if(selected==='en')localized=english;
 else{
  const response=await fetch('/admin/locales/'+selected+'.json',{cache:'no-store'});
  if(response.ok)localized=await response.json();else selected='en';
 }
 // English is the canonical Admin fallback. This lets new language packs land
 // incrementally without ever exposing the German source text from index.html
 // for a missing translation key.
 translations=selected==='en'?english:{...english,...localized};
 locale=selected;
 document.documentElement.lang=selected;
 updateAdminAppearanceToggle();
 document.querySelectorAll('[data-i18n]').forEach(el=>{el.textContent=t(el.dataset.i18n,el.textContent)});
 document.querySelectorAll('[data-i18n-placeholder]').forEach(el=>{el.placeholder=t(el.dataset.i18nPlaceholder,el.placeholder)});
 document.querySelectorAll('[data-i18n-aria-label]').forEach(el=>{el.setAttribute('aria-label',t(el.dataset.i18nAriaLabel,el.getAttribute('aria-label')||''))});
 document.querySelectorAll('[data-i18n-title]').forEach(el=>{el.title=t(el.dataset.i18nTitle,el.title)});
 document.querySelectorAll('[data-i18n-alt]').forEach(el=>{el.alt=t(el.dataset.i18nAlt,el.alt)});

 applyAdminFieldGuidance();
 applyAdminMobileLabels();
 updateStartupVolumePreview();
 renderQuickUpdateNotice();
 const mobileSearch=$('mobile-more-search');if(mobileSearch){mobileSearch.placeholder=t('admin_search_open','Einstellung suchen …');mobileSearch.setAttribute('aria-label',mobileSearch.placeholder)}
 if(navAutosaveReady)navSaveStatus(navSaveState);
 if(typeof cdTagsUpdateLanguage==='function')cdTagsUpdateLanguage();
 const visibleGroup=document.querySelector('[data-admin-view]:not([hidden])');
 if(visibleGroup){const view=visibleGroup.dataset.adminView;if(view)renderAdminGroupNav(view,visibleGroup.dataset.activeSubview||'')}
 const activeHelpSection=document.querySelector('[data-admin-view]:not([hidden])');
 if(activeHelpSection){const v=activeHelpSection.dataset.adminView;const sub=activeHelpSection.dataset.activeSubview;if(v&&sub)renderAdminSubview(v,sub)}

 if(settings){renderContentStorage();renderNavigation();if(systemStatus)renderSystemStatus()}
 if(typeof renderAdminPersistentSave==='function')renderAdminPersistentSave();

 updateSystemMetricsRangeUI();
 document.dispatchEvent(new CustomEvent('mupibox-admin-locale',{detail:{language:selected}}));
}
let messageTimer=null;
// Errors stay twice as long; a newer message restarts the timer instead of
// being hidden by the previous one's.
function message(text,error=false){const el=$('message');el.textContent=text;el.style.background=error?'#682f45':'#263348';el.hidden=false;clearTimeout(messageTimer);messageTimer=setTimeout(()=>el.hidden=true,error?8000:4000)}
function field(name){return document.querySelector('[name="'+name+'"]')||document.getElementById(name)}
async function saveAdminLanguage(language){
 const select=field('admin_language'),previous=settings?.admin_language||'en',selected=(language||'en').toLowerCase().split('-')[0];
 select.disabled=true;
 try{
  await setLocale(selected);
  const result=await request('/api/admin/settings/admin-language',{method:'PUT',body:JSON.stringify({admin_language:selected})});
  if(settings)settings.admin_language=result.admin_language;
  select.value=result.admin_language||selected;
  // Status tiles rendered by code (Soloist update, Spotify, ...) keep the old
  // language until their view loads again.
  restoreAdminRoute();
  message(t('admin_language_saved','Admin language saved.'));
 }catch(error){
  select.value=previous;
  await setLocale(previous);
  message(error.message,true)
 }finally{select.disabled=false}
}
const CUSTOM_THEME_DEFAULTS={version:2,background:'#0B0D11',status:'#0A0C10',status_accent:'#F59ACA',status_shape:'edge',status_shadow:'soft',panel:'#202632',card:'#141820',text:'#F7F7FA',muted:'#9AA3B2',heading:'#F7F7FA',accent:'#F59ACA',accent2:'#FFB8D8',line:'#2A313D',font:'dejavu-sans',radius_percent:100,status_opacity_pct:82,status_border_width:1,border_width:1};
const CUSTOM_THEME_FONTS=[
 ['dejavu-sans','DejaVu Sans'],['sniglet','Sniglet'],['comic-neue','Comic Neue'],['bubblegum-sans','Bubblegum Sans'],
 ['patrick-hand','Patrick Hand'],['kalam','Kalam'],['caveat','Caveat'],['dancing-script','Dancing Script'],['pacifico','Pacifico'],
 ['great-vibes','Great Vibes'],['almendra','Almendra'],['marcellus','Marcellus'],['bebas-neue','Bebas Neue'],['rajdhani','Rajdhani'],
 ['chakra-petch','Chakra Petch'],['audiowide','Audiowide'],['silkscreen','Silkscreen'],['press-start-2p','Press Start 2P']
];
function customThemeFontFamily(id){return CUSTOM_THEME_FONTS.find(item=>item[0]===id)?.[1]||'DejaVu Sans'}
const THEME_CUSTOM_PRESETS={
 'modern-dark':{background:'#0B0D11',status:'#0A0C10',status_accent:'#F59ACA',status_shape:'edge',status_shadow:'soft',panel:'#202632',card:'#141820',text:'#F7F7FA',muted:'#9AA3B2',heading:'#F7F7FA',accent:'#F59ACA',accent2:'#FFB8D8',line:'#2A313D',font:'dejavu-sans',radius_percent:100,status_opacity_pct:82,status_border_width:1,border_width:0},
 'pulse':{background:'#07090E',status:'#0D121B',status_accent:'#4DE1FF',status_shape:'floating',status_shadow:'glow',panel:'#141C29',card:'#0B1018',text:'#F5F8FF',muted:'#AAB6C8',heading:'#F5F8FF',accent:'#4DE1FF',accent2:'#A88BFF',line:'#2D3A50',font:'chakra-petch',radius_percent:115,status_opacity_pct:94,status_border_width:1,border_width:1},
 'arcade-8bit':{background:'#1A1666',status:'#25207A',status_accent:'#FFCF4A',status_shape:'edge',status_shadow:'none',panel:'#40318D',card:'#302878',text:'#FFFFFF',muted:'#C7C2FF',heading:'#FFFFFF',accent:'#8B7DDB',accent2:'#FFCF4A',line:'#B8AFFF',font:'press-start-2p',radius_percent:0,status_opacity_pct:92,status_border_width:3,border_width:0},
 'block-world':{background:'#17140F',status:'#142A17',status_accent:'#7CC957',status_shape:'icons',status_shadow:'deep',panel:'#39342E',card:'#24211D',text:'#FFF8E8',muted:'#D7CBB4',heading:'#B8E986',accent:'#7CC957',accent2:'#58B6F0',line:'#7A6B58',font:'silkscreen',radius_percent:0,status_opacity_pct:92,status_border_width:2,border_width:2},
 'mupi-kids':{background:'#1B2F83',status:'#173B9A',status_accent:'#FFD447',status_shape:'floating',status_shadow:'soft',panel:'#5532A8',card:'#213C93',text:'#FFFFFF',muted:'#DCE7FF',heading:'#FFF3A8',accent:'#FFD447',accent2:'#FF69B4',line:'#8FB8FF',font:'sniglet',radius_percent:170,status_opacity_pct:90,status_border_width:2,border_width:3},
 'ark-storybook':{background:'#BFE8EE',status:'#FFFFFF',status_accent:'#1F6F8B',status_shape:'icons',status_shadow:'soft',panel:'#D9F4F7',card:'#FFFFFF',text:'#1E2A33',muted:'#245468',heading:'#1E2A33',accent:'#A96500',accent2:'#1F6F8B',line:'#1F6F8B',font:'sniglet',radius_percent:175,status_opacity_pct:100,status_border_width:1,border_width:2},
 'space':{background:'#030817',status:'#071128',status_accent:'#42E8F4',status_shape:'floating',status_shadow:'glow',panel:'#111B46',card:'#09122E',text:'#EFFAFF',muted:'#A7BCEB',heading:'#76F0F6',accent:'#42E8F4',accent2:'#A06CFF',line:'#31478D',font:'chakra-petch',radius_percent:70,status_opacity_pct:85,status_border_width:1,border_width:1},
 'magic':{background:'#110B24',status:'#1A102D',status_accent:'#F5C85C',status_shape:'icons',status_shadow:'glow',panel:'#37205A',card:'#21143B',text:'#FFF8EE',muted:'#DACAEA',heading:'#F8D983',accent:'#F5C85C',accent2:'#A97BFF',line:'#7154A5',font:'marcellus',radius_percent:120,status_opacity_pct:85,status_border_width:1,border_width:1},
 'dino':{background:'#142719',status:'#1E3A22',status_accent:'#FF9B3D',status_shape:'icons',status_shadow:'soft',panel:'#36552D',card:'#213C26',text:'#FFF6DF',muted:'#DDD0A5',heading:'#FFE6A6',accent:'#FF9B3D',accent2:'#9ED15A',line:'#728D4E',font:'kalam',radius_percent:140,status_opacity_pct:88,status_border_width:2,border_width:2},
 'neon-arcade':{background:'#03030A',status:'#120622',status_accent:'#FF3CB4',status_shape:'edge',status_shadow:'glow',panel:'#1A0D38',card:'#0B081C',text:'#FFFFFF',muted:'#C7BDF5',heading:'#26E5FF',accent:'#FF3CB4',accent2:'#26E5FF',line:'#6A35D4',font:'audiowide',radius_percent:35,status_opacity_pct:88,status_border_width:2,border_width:2},
 'neon-grid':{background:'#02070D',status:'#04111D',status_accent:'#00D8FF',status_shape:'floating',status_shadow:'glow',panel:'#061725',card:'#03101A',text:'#EFFCFF',muted:'#8CB8C8',heading:'#73EEFF',accent:'#00D8FF',accent2:'#FF3B3B',line:'#0C6F89',font:'chakra-petch',radius_percent:45,status_opacity_pct:80,status_border_width:1,border_width:1},
 'neon-grid-red':{background:'#080102',status:'#140202',status_accent:'#FF8A3D',status_shape:'edge',status_shadow:'glow',panel:'#1B0505',card:'#100303',text:'#FFF5F2',muted:'#D4A199',heading:'#FF8A6C',accent:'#FF3A2E',accent2:'#FF8A3D',line:'#7A1712',font:'chakra-petch',radius_percent:38,status_opacity_pct:82,status_border_width:1,border_width:1},
 'lcars':{background:'#000000',status:'#05060A',status_accent:'#F39A3D',status_shape:'floating',status_shadow:'soft',panel:'#0A0A10',card:'#07080C',text:'#FFF7EC',muted:'#C8BDEB',heading:'#F0A14A',accent:'#F39A3D',accent2:'#9D91E3',line:'#655B8F',font:'rajdhani',radius_percent:135,status_opacity_pct:100,status_border_width:4,border_width:3},
 'dreamy-pastel':{background:'#FFF7F1',status:'#F8E8FF',status_accent:'#D94F96',status_shape:'icons',status_shadow:'soft',panel:'#E9DBFF',card:'#FFFDFC',text:'#33284D',muted:'#66587F',heading:'#824493',accent:'#D94F96',accent2:'#65C9B7',line:'#C8B6EB',font:'patrick-hand',radius_percent:180,status_opacity_pct:85,status_border_width:1,border_width:2},
 'kawaii-pop':{background:'#FFF1F8',status:'#FFE2F2',status_accent:'#D73C9D',status_shape:'floating',status_shadow:'soft',panel:'#F2D7FF',card:'#FFF9FC',text:'#40234E',muted:'#6E4E7A',heading:'#9A2B79',accent:'#D73C9D',accent2:'#35C8C1',line:'#D8A4E7',font:'bubblegum-sans',radius_percent:150,status_opacity_pct:90,status_border_width:2,border_width:3},
 'fairy-garden':{background:'#171225',status:'#211831',status_accent:'#9ADB72',status_shape:'icons',status_shadow:'glow',panel:'#33254A',card:'#231A35',text:'#FFF7F8',muted:'#D8C6DE',heading:'#B9E79A',accent:'#9ADB72',accent2:'#F09ACB',line:'#755C8C',font:'almendra',radius_percent:140,status_opacity_pct:85,status_border_width:1,border_width:1},
 'moonwalk':{background:'#070709',status:'#0B0B0E',status_accent:'#D9233A',status_shape:'edge',status_shadow:'none',panel:'#242429',card:'#121215',text:'#FFFFFF',muted:'#C3C7CF',heading:'#FFFFFF',accent:'#F1F2F5',accent2:'#D9233A',line:'#525660',font:'bebas-neue',radius_percent:50,status_opacity_pct:100,status_border_width:0,border_width:1},
 'web-hero':{background:'#050B20',status:'#98131F',status_accent:'#FFFFFF',status_shape:'floating',status_shadow:'deep',panel:'#17377E',card:'#0A1D4D',text:'#FFFFFF',muted:'#C7D9FF',heading:'#FFFFFF',accent:'#D32231',accent2:'#3568FF',line:'#5577D8',font:'comic-neue',radius_percent:60,status_opacity_pct:88,status_border_width:1,border_width:2},
 'night-guardian':{background:'#080B0F',status:'#0C1118',status_accent:'#F5C542',status_shape:'edge',status_shadow:'deep',panel:'#20262E',card:'#12171D',text:'#F3F5F7',muted:'#A9B1BC',heading:'#F5C542',accent:'#F5C542',accent2:'#4D6F9C',line:'#394651',font:'rajdhani',radius_percent:40,status_opacity_pct:95,status_border_width:1,border_width:1},
 'football':{background:'#0B2A16',status:'#07200F',status_accent:'#FFE66B',status_shape:'icons',status_shadow:'deep',panel:'#14502A',card:'#0F3A20',text:'#F4FFF5',muted:'#B5E3BF',heading:'#FFFFFF',accent:'#5FD044',accent2:'#FFE66B',line:'#2E8B4A',font:'dejavu-sans',radius_percent:100,status_opacity_pct:90,status_border_width:2,border_width:2},
 'classic':{background:'#054B61',status:'#054B61',status_accent:'#44AFE2',status_shape:'edge',status_shadow:'none',panel:'#054B61',card:'#054B61',text:'#FFFFFF',muted:'#FFFFFF',heading:'#FFFFFF',accent:'#44AFE2',accent2:'#FFFFFF',line:'#44AFE2',font:'dejavu-sans',radius_percent:100,status_opacity_pct:82,status_border_width:1,border_width:2},
 'ocean':{background:'#04182A',status:'#06233A',status_accent:'#2FD9C9',status_shape:'floating',status_shadow:'soft',panel:'#0B3352',card:'#072640',text:'#EAFBFF',muted:'#A6CFDE',heading:'#7DF2E6',accent:'#2FD9C9',accent2:'#FF8A6B',line:'#1F5C7E',font:'sniglet',radius_percent:130,status_opacity_pct:86,status_border_width:1,border_width:1},
 'vinyl':{background:'#1B120C',status:'#2A1A10',status_accent:'#F2A541',status_shape:'edge',status_shadow:'none',panel:'#3A2617',card:'#24170E',text:'#FFF3DC',muted:'#DCC7A6',heading:'#F2A541',accent:'#F2A541',accent2:'#E2574C',line:'#7A5434',font:'bebas-neue',radius_percent:60,status_opacity_pct:100,status_border_width:3,border_width:2},
 'rainbow':{background:'#FFFBF2',status:'#FFFFFF',status_accent:'#C2255C',status_shape:'edge',status_shadow:'none',panel:'#FFF0D6',card:'#FFFFFF',text:'#2B2240',muted:'#5A5068',heading:'#5B36C9',accent:'#C2255C',accent2:'#1C6FC4',line:'#F4B860',font:'comic-neue',radius_percent:160,status_opacity_pct:0,status_border_width:0,border_width:3}
};
let lastNonCustomTheme='modern-dark';
function initCustomThemeFonts(){
 const select=field('custom_theme_font');if(!select||select.options.length)return;
 CUSTOM_THEME_FONTS.forEach(([id,label])=>{const option=document.createElement('option');option.value=id;option.textContent=label;select.append(option)})
}
function initCustomThemeTemplatePicker(){
 const source=field('custom_theme_template'),theme=field('theme');if(!source||source.options.length||!theme)return;
 [...theme.options].filter(option=>option.value!=='custom'&&THEME_CUSTOM_PRESETS[option.value]).forEach(option=>source.append(option.cloneNode(true)));
 source.value=THEME_CUSTOM_PRESETS[lastNonCustomTheme]?lastNonCustomTheme:'modern-dark'
}
function loadCustomThemeTemplate(){
 const source=field('custom_theme_template');if(!source)return;
 const id=source.value,preset=THEME_CUSTOM_PRESETS[id];if(!preset)return;
 fillCustomTheme({version:2,...preset});
 field('theme').value='custom';
 updateCustomThemeUI();
 const label=source.options[source.selectedIndex]?.textContent||id;
 message(t('custom_theme_template_loaded','{theme} was loaded as a custom-theme template. Changes are applied only after saving.').replace('{theme}',label))
}
function readCustomTheme(){
 return {
  version:2,
  background:field('custom_theme_background').value,status:field('custom_theme_status').value,status_accent:field('custom_theme_status_accent').value,
  status_shape:field('custom_theme_status_shape').value,status_shadow:field('custom_theme_status_shadow').value,
  panel:field('custom_theme_panel').value,card:field('custom_theme_card').value,
  text:field('custom_theme_text').value,muted:field('custom_theme_muted').value,heading:field('custom_theme_heading').value,accent:field('custom_theme_accent').value,
  accent2:field('custom_theme_accent2').value,line:field('custom_theme_line').value,font:field('custom_theme_font').value,
  radius_percent:Number(field('custom_theme_radius').value),status_opacity_pct:Number(field('custom_theme_status_opacity').value),status_border_width:Number(field('custom_theme_status_border_width').value),border_width:Number(field('custom_theme_border_width').value)
 }
}
function fillCustomTheme(value){
 initCustomThemeFonts();const v={...CUSTOM_THEME_DEFAULTS,...(value||{})};
 for(const key of ['background','status','status_accent','panel','card','text','muted','heading','accent','accent2','line'])field('custom_theme_'+key).value=v[key];
 field('custom_theme_status_shape').value=v.status_shape||'edge';field('custom_theme_status_shadow').value=v.status_shadow||'soft';
 field('custom_theme_font').value=v.font||'dejavu-sans';field('custom_theme_radius').value=String(v.radius_percent??100);
 field('custom_theme_status_opacity').value=String(v.status_opacity_pct??82);field('custom_theme_status_border_width').value=String(v.status_border_width??1);field('custom_theme_border_width').value=String(v.border_width??1);
 updateCustomThemeUI()
}
async function ensureCustomThemeFontLoaded(id){
 const family=customThemeFontFamily(id);if(id==='dejavu-sans'||!window.FontFace||!document.fonts)return family;
 try{const face=new FontFace(family,'url("/api/admin/splash/font/'+encodeURIComponent(id)+'")');document.fonts.add(await face.load())}catch(error){}
 return family
}
function syncCustomThemeChoiceButtons(){
 document.querySelectorAll('.ct-choice[data-ct-field]').forEach(button=>{
  const select=field(button.dataset.ctField),selected=!!select&&select.value===button.dataset.ctValue;
  button.classList.toggle('selected',selected);button.setAttribute('aria-pressed',selected?'true':'false')
 })
}
function customThemePreviewAccentText(hex){
 const value=String(hex||'').replace('#','');if(!/^[0-9A-Fa-f]{6}$/.test(value))return '#111111';
 const r=parseInt(value.slice(0,2),16),g=parseInt(value.slice(2,4),16),b=parseInt(value.slice(4,6),16);
 return (r*299+g*587+b*114)>150000?'#111111':'#FFFFFF'
}
function customThemePreviewVars(v){
 return {'--bg':v.background,'--status':v.status,'--status-accent':v.status_accent||v.accent,'--panel':v.panel,'--panel2':v.card,'--line':v.line,'--text':v.text,'--muted':v.muted,'--accent':v.accent,'--accent-text':customThemePreviewAccentText(v.accent),'--accent2':v.accent2,'--focus':v.accent2,'--r':String(v.radius_percent/100),'--bw':String(v.border_width)+'px','--status-bw':String(v.status_border_width)+'px','--font':'"'+customThemeFontFamily(v.font)+'",system-ui,sans-serif','--status-alpha-pct':String(v.status_opacity_pct)+'%','--heading':v.heading}
}
function applyCustomThemePreview(target,v){
 if(!target)return;
 Object.entries(customThemePreviewVars(v)).forEach(([key,value])=>target.style.setProperty(key,value));
 target.dataset.statusShape=v.status_shape||'edge';target.dataset.statusShadow=v.status_shadow||'none'
}
function updateCustomThemeUI(){
 const editor=$('custom-theme-editor'),active=field('theme')?.value==='custom';if(editor)editor.hidden=!active;
 const radius=Number(field('custom_theme_radius')?.value||0),opacity=Number(field('custom_theme_status_opacity')?.value??82);
 if($('custom-theme-radius-value'))$('custom-theme-radius-value').textContent=radius+' %';
 if($('custom-theme-status-opacity-value'))$('custom-theme-status-opacity-value').textContent=opacity+' %';
 syncCustomThemeChoiceButtons();
 if(active){
  const v=readCustomTheme();
  document.querySelectorAll('#custom-theme-editor .ct-live').forEach(target=>applyCustomThemePreview(target,v));
  ensureCustomThemeFontLoaded(v.font).then(()=>document.querySelectorAll('#custom-theme-editor .ct-live').forEach(target=>target.style.fontFamily='"'+customThemeFontFamily(v.font)+'",system-ui,sans-serif'))
 }
 updateThemePreview()
}
function isMobileAdmin(){return mobileAdminMedia.matches}
function syncAdminPresentationTheme(){
 // The administration deliberately has its own stable presentation.
 // Player/theme choices are only rendered inside the theme preview.
 document.documentElement.dataset.theme=isMobileAdmin()?'admin-mobile':'admin-desktop'
}
// Status icons the owner hides on the touch display (display.status_hidden);
// the theme preview hides the same ones.
function statusHiddenIcons(){return [...document.querySelectorAll('[data-status-icon]')].filter(box=>!box.checked).map(box=>box.dataset.statusIcon)}
function syncStatusIconPreview(){const hidden=statusHiddenIcons();document.querySelectorAll('#theme-preview [data-preview-icon]').forEach(icon=>{icon.hidden=hidden.includes(icon.dataset.previewIcon)})}
function syncClockFormatPreview(){
 const target=document.querySelector('#theme-preview [data-preview-icon=clock]');
 if(target)target.textContent=field('clock_format')?.value==='12h'?'8:00 PM':'20:00';
}
function fillStatusIcons(hidden){const list=Array.isArray(hidden)?hidden:[];document.querySelectorAll('[data-status-icon]').forEach(box=>{box.checked=!list.includes(box.dataset.statusIcon)});syncStatusIconPreview()}
document.querySelectorAll('[data-status-icon]').forEach(box=>box.addEventListener('change',()=>{syncStatusIconPreview();persistSettingsScope('status-icons',null,true)}));
field('status_power').addEventListener('change',()=>{persistSettingsScope('status-icons',null,true)});
function updateThemePreview(){
 const preview=$('theme-preview'),select=field('theme');if(!preview||!select)return;
 const id=select.value||'modern-dark',preset=THEME_CUSTOM_PRESETS[id];
 preview.dataset.theme=id;
 if(id==='custom'){
  const v=readCustomTheme();applyCustomThemePreview(preview,v);
  ensureCustomThemeFontLoaded(v.font).then(()=>{preview.style.fontFamily='"'+customThemeFontFamily(v.font)+'",system-ui,sans-serif'})
 }else{
  for(const key of ['--bg','--status','--status-accent','--panel','--panel2','--line','--text','--muted','--accent','--accent-text','--accent2','--focus','--r','--bw','--status-bw','--font','--heading','--status-alpha-pct'])preview.style.removeProperty(key);
  preview.style.fontFamily='';
  preview.dataset.statusShape=preset?.status_shape||'edge';preview.dataset.statusShadow=preset?.status_shadow||'none';
  if(preset){
   preview.style.setProperty('--status-accent',preset.status_accent||preset.accent);
   preview.style.setProperty('--status-alpha-pct',String(preset.status_opacity_pct??100)+'%');
   preview.style.setProperty('--status-bw',String(preset.status_border_width??1)+'px')
  }
 }
}
function updateContentDisplayPreview(){
 const select=field('content_display_mode');if(!select)return;
 document.querySelectorAll('[data-content-display-choice]').forEach(choice=>{
  const selected=choice.dataset.contentDisplayChoice===select.value;
  choice.setAttribute('aria-pressed',selected?'true':'false')
 })
}
function updatePlayerModePreview(){
 const select=field('player_mode');if(!select)return;
 document.querySelectorAll('[data-player-mode-choice]').forEach(choice=>{
  const selected=choice.dataset.playerModeChoice===select.value;
  choice.setAttribute('aria-pressed',selected?'true':'false')
 })
}
function updateMiniPlayerSizePreview(){
 const selected=field('mini_player_size')?.value||'standard';
 document.querySelectorAll('[data-mini-player-size]').forEach(button=>button.setAttribute('aria-pressed',String(button.dataset.miniPlayerSize===selected)));
 const container=$('mini-player-size-section');if(container)container.hidden=field('player_mode').value!=='persistent';
}
function syncPlayerSeekButtonsUI(){const row=$('player-seek-step-row');if(row)row.hidden=field('player_seek_buttons').value==='off'}
function updatePlayerVisualizerPreview(){const select=field('player_visualizer_style');if(!select)return;document.querySelectorAll('[data-player-visualizer-choice]').forEach(choice=>{choice.setAttribute('aria-pressed',choice.dataset.playerVisualizerChoice===select.value?'true':'false')})}
function syncPlayerVisualizerUI(){const off=field('player_visualizer_style').value==='off';const intensity=$('player-visualizer-intensity-row'),placement=$('player-visualizer-placement-row');if(intensity)intensity.hidden=off;if(placement)placement.hidden=off;updatePlayerVisualizerPreview()}
function syncKaraokeUI(){const options=$('karaoke-options');if(options)options.hidden=!field('karaoke_enabled').checked}
function systemSoundLabel(sound){const meta=[sound.author,sound.license].filter(Boolean).join(' · ');return sound.name+(meta?' — '+meta:'')}
function fillSystemSoundSelect(name,current,eventName){
 const select=field(name);if(!select)return;
 const wanted=current||select.value||'';
 const options=systemSounds.filter(sound=>Array.isArray(sound.events)&&sound.events.includes(eventName));
 select.replaceChildren(...options.map(sound=>new Option(systemSoundLabel(sound),sound.id)));
 if(wanted&&options.some(sound=>sound.id===wanted))select.value=wanted
 else if(eventName==="shutdown"&&options.some(sound=>sound.id==="shutdown_mupibox_chime"))select.value="shutdown_mupibox_chime"
 else if(options.length)select.value=options[0].id
}
function refreshSystemSoundSelects(){
 fillSystemSoundSelect('button_sound_id',settings?.audio?.button_sound_id||'classic_powerbutton','button');
 fillSystemSoundSelect('start_sound_id',settings?.audio?.start_sound_id||'startup_soft_retro','startup');
 fillSystemSoundSelect('shutdown_sound_id',settings?.audio?.shutdown_sound_id||'shutdown_mupibox_chime','shutdown');
 fillSystemSoundSelect('battery_warning_sound_id',settings?.mupihat?.battery_warning_sound_id||'battery_low_oyster','battery');
 updateSystemSoundLicense()
}
function updateSystemSoundLicense(){
 const ids=['button_sound_id','start_sound_id','shutdown_sound_id','battery_warning_sound_id'].map(name=>field(name)?.value).filter(Boolean);
 const unique=[...new Set(ids)].map(id=>systemSounds.find(sound=>sound.id===id)).filter(Boolean);
 const target=$('system-sound-license');if(!target)return;
 target.textContent=unique.map(sound=>sound.name+': '+(sound.license||'unknown')+(sound.author?' · '+sound.author:'')).join(' | ')
}
function systemSoundEventLabel(eventName){
 return ({button:t('system_sound_event_button','Powerbutton / Taste'),startup:t('system_sound_event_startup','Startsound'),shutdown:t('system_sound_event_shutdown','Shutdownsound'),battery:t('system_sound_event_battery','Akkuwarnung'),notification:t('notification_sound_event','TTS-Benachrichtigung')})[eventName]||eventName
}
function renderCustomSystemSounds(){
 const fill=(selectId,deleteId,eventName)=>{
  const select=$(selectId),del=$(deleteId);if(!select||!del)return;
  const custom=systemSounds.filter(sound=>sound.custom&&((sound.events?.[0]||'')===eventName));
  select.replaceChildren(...custom.map(sound=>new Option(sound.name,sound.id)));
  select.disabled=custom.length===0;del.disabled=custom.length===0
 };
 const generalSelect=$('system-sound-custom-list'),generalDelete=$('system-sound-custom-delete');
 if(generalSelect&&generalDelete){
  const general=systemSounds.filter(sound=>sound.custom&&(sound.events?.[0]||'')!=='battery');
  generalSelect.replaceChildren(...general.map(sound=>new Option(sound.name+' — '+systemSoundEventLabel(sound.events?.[0]||''),sound.id)));
  generalSelect.disabled=general.length===0;generalDelete.disabled=general.length===0
 }
 fill('battery-sound-custom-list','battery-sound-custom-delete','battery')
}
async function loadSystemSounds(){
 const data=await request('/api/admin/system-sounds');
 systemSounds=data.sounds||[];
 refreshSystemSoundSelects();
 renderCustomSystemSounds();
 await loadNotificationSounds()
}
async function uploadSystemSoundFromControls(fileId,nameId,buttonId,eventName,targetName){
 const file=$(fileId)?.files?.[0],name=$(nameId)?.value||'';
 if(!file){message(t('system_sound_custom_missing','Bitte zuerst eine Audiodatei auswählen.'),true);return}
 const form=new FormData();form.append('sound',file);form.append('event',eventName);form.append('name',name);
 const button=$(buttonId);if(button)button.disabled=true;
 try{
  const result=await request('/api/admin/system-sounds/upload',{method:'POST',body:form});
  await loadSystemSounds();
  if(eventName==='notification')await loadNotificationSounds();
  if(targetName&&field(targetName)){field(targetName).value=result.sound.id;updateSystemSoundLicense()}
  if($(fileId))$(fileId).value='';
  if($(nameId))$(nameId).value='';
  message(t('system_sound_custom_uploaded','Sound hochgeladen und ausgewählt. Einstellungen noch speichern.'))
 }catch(error){message(error.message,true)}
 finally{if(button)button.disabled=false}
}
async function uploadCustomSystemSound(){
 const eventName=$('system-sound-upload-event')?.value||'';
 const target=({button:'button_sound_id',startup:'start_sound_id',shutdown:'shutdown_sound_id',notification:'notification_sound_id'})[eventName];
 if(!target){message(t('system_sound_custom_event_invalid','Ungültige Sound-Kategorie.'),true);return}
 await uploadSystemSoundFromControls('system-sound-upload-file','system-sound-upload-name','system-sound-upload',eventName,target)
}
async function uploadBatterySystemSound(){
 await uploadSystemSoundFromControls('battery-sound-upload-file','battery-sound-upload-name','battery-sound-upload','battery','battery_warning_sound_id')
}
async function deleteCustomSystemSoundFrom(listId,buttonId){
 const select=$(listId),id=select?.value;if(!id)return;
 const sound=systemSounds.find(item=>item.id===id);if(!sound?.custom)return;
 if(!confirm(t('system_sound_custom_delete_confirm','Diesen eigenen Sound wirklich löschen?')))return;
 const button=$(buttonId);if(button)button.disabled=true;
 try{
  await request('/api/admin/system-sounds/'+encodeURIComponent(id),{method:'DELETE'});
  await loadSystemSounds();
  await loadNotificationSounds();
  message(t('system_sound_custom_deleted','Eigener Sound gelöscht.'))
 }catch(error){message(error.message,true)}
 finally{if(button)button.disabled=false}
}
async function deleteCustomSystemSound(){await deleteCustomSystemSoundFrom('system-sound-custom-list','system-sound-custom-delete')}
async function deleteBatterySystemSound(){await deleteCustomSystemSoundFrom('battery-sound-custom-list','battery-sound-custom-delete')}
async function previewSystemSound(selectName){
 const id=field(selectName)?.value;if(!id)return;
 try{await request('/api/admin/system-sounds/preview',{method:'POST',body:JSON.stringify({id})})}
 catch(error){message(error.message,true)}
}
function restoreSystemSoundDefault(selectName,id){
 const select=field(selectName);if(!select)return;
 const option=[...select.options].find(item=>item.value===id);
 if(!option){message(t('system_sound_default_missing','Der Standardsound ist auf dieser Installation nicht verfügbar.'),true);return}
 select.value=id;updateSystemSoundLicense();message(t('system_sound_default_selected','Standardsound ausgewählt. Einstellungen noch speichern.'))
}
// The backend keeps an absolute initial volume for providers; the Admin
// input, like the touch volume display, is a relative 0–100% value.
function startupVolumePercent(audio){
 if(audio?.startup_volume_relative)return Number(audio.startup_volume_percent??0);
 const max=Math.max(1,Number(audio?.max_volume||100));
 return Math.max(0,Math.min(100,Math.round(100*Number(audio?.startup_volume||0)/max)));
}
function effectiveStartupVolume(percent,max){
 return Math.max(0,Math.min(100,Math.round(Number(percent)*Number(max)/100)));
}
function updateStartupVolumePreview(){
 const out=$('startup-volume-preview');
 if(!out)return;
 const percent=Number(field('startup_volume').value);
 const max=Number(field('max_volume').value);
 if(!Number.isInteger(percent)||percent<0||percent>100||!Number.isInteger(max)||max<1||max>100){
  out.textContent=t('startup_volume_invalid','Bitte Werte zwischen 0 und 100 % angeben.');
  return;
 }
 const raw=effectiveStartupVolume(percent,max);
 out.textContent=t('startup_volume_preview','Einschaltlautstärke: {percent} % auf dem Display · effektiv {raw} % (maximal {max} %).')
  .replace('{percent}',String(percent)).replace('{raw}',String(raw)).replace('{max}',String(max));
}
function fillSettings(v){
 settings=v;
 field('admin_language').value=v.admin_language||'en';
 const boxLanguageSelect=field('language');
 if(boxLanguageSelect){
  // Older installations may have a different content language configured.
  // Display the actual value without silently changing it on page load.
  boxLanguageSelect.querySelector('[data-legacy-box-language]')?.remove();
  const current=String(v.language||'de').trim().toLowerCase();
  if(![...boxLanguageSelect.options].some(option=>option.value===current)){
   const legacy=document.createElement('option');
   legacy.value=current;legacy.textContent=current.toUpperCase()+' ('+t('box_language_legacy','not fully translated')+')';
   legacy.dataset.legacyBoxLanguage='1';
   boxLanguageSelect.add(legacy);
  }
  boxLanguageSelect.value=current;
 }

 field('app_remote_enabled').checked=!!v.remote_access?.enabled;
 field('theme').value=v.theme;
 if(v.theme&&v.theme!=='custom')lastNonCustomTheme=v.theme;
 initCustomThemeTemplatePicker();
 if(field('custom_theme_template')&&THEME_CUSTOM_PRESETS[lastNonCustomTheme])field('custom_theme_template').value=lastNonCustomTheme;
 fillCustomTheme(v.custom_theme);updateThemePreview();
 syncAdminPresentationTheme();
 field('max_volume').value=v.audio.max_volume;
 field('loudness').value=v.audio.loudness||'';
 field('volume_step_percent').value=String(v.audio.volume_step_percent||5);
 field('startup_volume').value=startupVolumePercent(v.audio);
 updateStartupVolumePreview();
 field('start_sound_enabled').checked=!!v.audio.start_sound_enabled;
 field('shutdown_sound_enabled').checked=!!v.audio.shutdown_sound_enabled;
 field('button_sound_enabled').checked=!!v.audio.button_sound_enabled;
 field('brightness').value=v.display.brightness;
 field('ui_size').value=v.display.ui_size||'large';
 field('display_layout_mode').value=v.display.layout_mode==='portrait'?'portrait':'landscape';
 field('clock_format').value=v.display.clock_format==='12h'?'12h':'24h';syncClockFormatPreview();
 idleSequences={playing:(v.display.idle_playing||[]).map(step=>({...step})),stopped:(v.display.idle_stopped||[]).map(step=>({...step}))};renderIdleSequences();
 field('display_idle_brightness').value=Number(v.display.idle_brightness||20);field('display_signal_off').checked=!v.display.keep_signal_when_off;
 field('screensaver_style').value=v.display.screensaver_style||'pixel-worm';
 setScreensaverGallerySelectedId(v.display.screensaver_gallery_album||'');
 field('screensaver_background').value=v.display.screensaver_background||'#020305';
 field('screensaver_color_mode').value=v.display.screensaver_color_mode||'rainbow';
 field('screensaver_color').value=v.display.screensaver_color||'#55FFAA';
 field('screensaver_pixel_size').value=Number(v.display.screensaver_pixel_size||14);
 field('screensaver_length').value=Number(v.display.screensaver_length||26);
 field('screensaver_speed_ms').value=Number(v.display.screensaver_speed_ms||125);
 field('screensaver_turbo_enabled').checked=v.display.screensaver_turbo_enabled!==false;
 field('screensaver_turbo_chance').value=Number(v.display.screensaver_turbo_chance||4);
 field('display_night_enabled').checked=!!v.display.night_enabled;
 field('display_night_brightness').value=Number(v.display.night_brightness||30);
 fillStatusIcons(v.display.status_hidden);
 field('status_power').checked=!!v.display.status_power;
 displayNightWindows=(v.display.night_windows||[]).map(window=>({enabled:window.enabled!==false,weekdays:Array.isArray(window.weekdays)?[...window.weekdays]:[],start:window.start||'20:00',end:window.end||'07:00',sun:!!window.sun}));
 displayNightPlace=v.display.night_place||null;fillNightFade(Number(v.display.night_fade_minutes||0));
 if(displayNightPlace)void request('/api/admin/display/night-place').then(showNightPlace).catch(()=>showNightPlace({place:displayNightPlace}));else showNightPlace({});
 const illumination=v.illumination||{};
 field('illumination_follow_display_idle').checked=!!illumination.follow_display_idle;
 field('illumination_follow_night').checked=!!illumination.follow_night;
 field('illumination_active_brightness').value=Number(illumination.active_brightness??100);
 field('illumination_idle_brightness').value=Number(illumination.idle_brightness??20);
 renderDisplayNightWindows();toggleDisplayPowerUI();
 field('app_background_source').value=v.display.app_background_source||'theme';
 field('app_background_id').value=v.display.app_background_id||'';
 field('app_background_adjustment').value=String(v.display.app_background_adjustment!==undefined?v.display.app_background_adjustment:(v.display.app_background_dim!==undefined?-v.display.app_background_dim:0));
 toggleAppBackgroundUI();
 field('player_artwork_background_style').value=v.display.player_artwork_background_style||(v.display.player_artwork_background?'dark':'off');
 fillEffects(v.display);
 field('splash_mode').value=splashSource(v.display);toggleSplashSourceUI();
 fillClassicHome(v.content_display);
 field('content_display_mode').value=v.content_display?.mode||'vertical';
 field('content_search_enabled').checked=!!v.content_display?.search_enabled;updateContentDisplayPreview();
 field('player_mode').value=v.player?.mode||'dedicated';updatePlayerModePreview();
 field('mini_player_size').value=v.player?.mini_player_size||'standard';updateMiniPlayerSizePreview();
 field('player_cover_launch_animation').value=v.player?.cover_launch_animation==='off'?'off':'on';
 field('player_source_badges').value=v.player?.source_badges==='on'?'on':'off';
 field('player_listening_badges').value=v.player?.listening_badges==='on'?'on':'off';
 field('player_startup_resume').value=v.player?.startup_resume==='on'?'on':'off';
 if(field('player_local_album_tap_mode'))field('player_local_album_tap_mode').value=v.player?.local_album_tap_mode||'direct';
 if(field('player_track_order'))field('player_track_order').value=v.player?.track_order==='filename'?'filename':'tags';
 if(field('player_local_album_tap_overrides'))field('player_local_album_tap_overrides').value=JSON.stringify(v.player?.local_album_tap_overrides||{});
 if($('local-album-rules')?.open)renderLocalAlbumRules();
 field('player_resume_positions').value=v.player?.resume_positions==='off'?'off':'on';
 field('player_seek_buttons').value=v.player?.seek_buttons||'on';
 field('player_seek_step').value=String(v.player?.seek_step_seconds||10);
 field('player_visualizer_style').value=v.player?.visualizer_style||'off';
 field('player_visualizer_intensity').value=v.player?.visualizer_intensity||'normal';
 field('player_visualizer_placement').value=v.player?.visualizer_placement||'cover';
 field('karaoke_enabled').checked=!!v.player?.karaoke_enabled;
 field('karaoke_source').value=v.player?.karaoke_source||'auto';
 field('karaoke_display').value=v.player?.karaoke_display||'ball';
 field('karaoke_show_previous').checked=v.player?.karaoke_show_previous!==false;
 field('karaoke_show_next').checked=v.player?.karaoke_show_next!==false;
 field('karaoke_cache').checked=v.player?.karaoke_cache!==false;
 syncPlayerSeekButtonsUI();syncPlayerVisualizerUI();syncKaraokeUI();
 field('standby_enabled').checked=!!v.power.standby_enabled;
 field('standby_led_percent').value=Number(v.power.standby_led_percent||0);
 field('standby_battery_shutdown_percent').value=Number(v.power.standby_battery_shutdown_percent||20);
 field('standby_shutdown_minutes').value=v.power.standby_shutdown_minutes||0;field('standby_long_press').checked=!v.power.standby_long_press_disabled;field('standby_usb_wifi_off').checked=!!v.power.standby_usb_wifi_off;field('standby_bluetooth_off').checked=!!v.power.standby_bluetooth_off;field('standby_touch_wake').checked=!!v.power.standby_touch_wake;
 updateStandbyRows();
 refreshStandbyButton();
 field('bluetooth_enabled').checked=!!v.bluetooth?.enabled;
 v.wifi=v.wifi||{primary_interface:'',disabled_interfaces:[],profiles:{}};
 v.wifi.profiles=v.wifi.profiles||{};
 const spotify=v.providers?.spotify||{},musicAssistant=v.providers?.music_assistant||{},jellyfin=v.providers?.jellyfin||{},audible=v.providers?.audible||{},sendspin=v.services?.sendspin||{},piano=v.services?.piano||{},tonstudio=v.services?.tonstudio||{},games=v.services?.games||{},coloringBook=v.services?.coloring_book||{},gallery=v.services?.gallery||{};
 const randomPlayback=v.services?.random_playback||{};
 field('random_playback_enabled').checked=!!randomPlayback.enabled;
 document.querySelectorAll('[data-random-provider]').forEach(input=>{input.checked=(randomPlayback.providers||[]).includes(input.dataset.randomProvider)});
 field('random_playback_tracks_per_album').value=randomPlayback.tracks_per_album||'all';
 const randomCategoryWrap=document.getElementById('random-playback-categories');
 randomCategoryWrap.replaceChildren();
 (navigation.categories||[]).forEach(cat=>{
   const label=document.createElement('label');label.className='toggle';
   const input=document.createElement('input');input.type='checkbox';input.dataset.randomCategory=cat.id;
   input.checked=(randomPlayback.categories||[]).includes(cat.id);
   const text=document.createElement('span');text.textContent=cat.labels?.[v.admin_language||'de']||cat.labels?.de||cat.labels?.en||cat.id;
   label.append(input,text);randomCategoryWrap.append(label);
 });
 field('spotify_terms_accepted').checked=spotify.terms_accepted===true;
 field('spotify_enabled').checked=!!spotify.enabled;
 syncSpotifyTermsFields();
 field('spotify_country').value=spotify.country||'DE';field('spotify_playback_backend').value=spotify.playback_backend||'soloist';
 field('sendspin_enabled').checked=!!sendspin.enabled;field('sendspin_engine').value=sendspin.engine||'go';field('tonstudio_enabled').checked=!!tonstudio.enabled;field('tonstudio_live_enabled').checked=!!tonstudio.live_enabled;field('community_apps_enabled').checked=!!v.services?.community_apps?.enabled;field('gallery_enabled').checked=!!gallery.enabled;field('gallery_nas_folder').value=gallery.nas_folder||'Fotos';field('gallery_immich_enabled').checked=!!gallery.immich_enabled;field('gallery_immich_url').value=gallery.immich_url||'';field('gallery_slideshow_interval_seconds').value=Number(gallery.slideshow_interval_seconds||10);field('gallery_slideshow_fade_tenths').value=Number(gallery.slideshow_fade_tenths??0)/10;field('gallery_slideshow_include_subdirs').checked=!!gallery.slideshow_include_subdirs;field('gallery_slideshow_shuffle').value=gallery.slideshow_shuffle||'off';field('gallery_slideshow_motion').value=gallery.slideshow_motion||'subtle';field('gallery_portrait_zoom').value=gallery.portrait_zoom||'medium';field('sendspin_player_name').value=sendspin.player_name||'';field('sendspin_preferred_codec').value=sendspin.preferred_codec||'pcm';field('sendspin_buffer_ms').value=Number(sendspin.buffer_ms||150);field('sendspin_static_delay_ms').value=Number(sendspin.static_delay_ms||0);
 if($('spotify-client-id'))$('spotify-client-id').value=spotify.client_id||'';
 if($('spotify-soloist-api-key'))$('spotify-soloist-api-key').value='';
 field('music_assistant_enabled').checked=!!musicAssistant.enabled;field('music_assistant_server_url').value=musicAssistant.server_url||'';
 field('music_assistant_open_now_playing').checked=!musicAssistant.keep_browse_after_play;field('music_assistant_album_tap_mode').value=musicAssistant.album_tap_mode||'list';field('music_assistant_album_tap_overrides').value=JSON.stringify(musicAssistant.album_tap_overrides||{});renderMAAlbumRules([]);if($('ma-album-tracks'))$('ma-album-tracks').replaceChildren();
 const maPlayerSelect=field('music_assistant_player_id');if(musicAssistant.player_id&&!Array.from(maPlayerSelect.options).some(o=>o.value===musicAssistant.player_id)){const o=document.createElement('option');o.value=musicAssistant.player_id;o.textContent=musicAssistant.player_id;maPlayerSelect.append(o)}maPlayerSelect.value=musicAssistant.player_id||'';
 field('jellyfin_enabled').checked=!!jellyfin.enabled;field('jellyfin_server_url').value=jellyfin.server_url||'';
 const jellyfinUserSelect=field('jellyfin_user_id');if(jellyfin.user_id&&!Array.from(jellyfinUserSelect.options).some(o=>o.value===jellyfin.user_id)){const o=document.createElement('option');o.value=jellyfin.user_id;o.textContent=jellyfin.user_id;jellyfinUserSelect.append(o)}jellyfinUserSelect.value=jellyfin.user_id||'';field('jellyfin_share_progress').checked=!!jellyfin.share_progress;field('jellyfin_small_stream').checked=!!jellyfin.small_stream;
 const jellyfinLibrarySelect=field('jellyfin_library_id');if(jellyfin.library_id&&!Array.from(jellyfinLibrarySelect.options).some(o=>o.value===jellyfin.library_id)){const o=document.createElement('option');o.value=jellyfin.library_id;o.textContent=jellyfin.library_id;jellyfinLibrarySelect.append(o)}jellyfinLibrarySelect.value=jellyfin.library_id||'';
 if($('music-assistant-token'))$('music-assistant-token').value='';if($('jellyfin-token'))$('jellyfin-token').value='';
 field('audible_enabled').checked=!!audible.enabled;field('audible_country').value=audible.country||'DE';
 const samba=v.samba||{};field('samba_enabled').checked=!!samba.enabled;field('samba_mode').value=samba.mode||'guest';field('samba_share_name').value=samba.share_name||'MuPiBox';field('samba_workgroup').value=samba.workgroup||'WORKGROUP';field('samba_password').value='';toggleSamba();renderSambaStatus();
 v.mupihat=v.mupihat||{enabled:false,selected_battery:'USB-C mode (no battery)',battery_icon_style:'modern',current_limit_ma:1790,battery_profiles:[]};field('mupihat_enabled').checked=!!v.mupihat.enabled;field('onoff_shim_enabled').checked=!!v.onoff_shim?.enabled;const battery=field('mupihat_battery');const batteryLabel=name=>name==='USB-C mode (no battery)'?t('mupihat_battery_none','Kein Akku (nur USB-C)'):name==='Custom'?t('mupihat_battery_custom','Benutzerdefiniert'):name;battery.replaceChildren(...(v.mupihat.battery_profiles||[]).map(profile=>new Option(batteryLabel(profile.name),profile.name)));battery.value=v.mupihat.selected_battery||'';fillInputLimitSelect();field('mupihat_current').value=String(v.mupihat.current_limit_ma||1790);setBatteryIconStyle(v.mupihat.battery_icon_style||'modern');field('battery_warning_enabled').checked=!!v.mupihat.battery_warning_enabled;field('battery_warning_percent').value=Number(v.mupihat.battery_warning_percent||20);field('battery_warning_interval_minutes').value=Number(v.mupihat.battery_warning_interval_minutes||5);field('battery_image_percent').value=Number(v.mupihat.battery_image_percent||10);field('battery_auto_shutdown_enabled').checked=v.mupihat.battery_auto_shutdown_enabled!==false;field('battery_shutdown_percent').value=Number(v.mupihat.battery_shutdown_percent||5);fillBatteryProfile();toggleMuPiHATUI();
 const system=v.system||{};field('swap_policy').value=system.swap_policy||'keep';field('wait_online_policy').value=system.wait_online_policy||'keep';field('performance_mode').value=system.performance_mode||'balanced';field('initial_turbo_seconds').value=Number(system.initial_turbo_seconds||0);field('sd_overclock_mhz').value=String(system.sd_overclock_mhz||0);
 const rfid=v.rfid||{};field('rfid_enabled').checked=!!rfid.enabled;field('rfid_debounce_ms').value=Number(rfid.debounce_ms||1500);field('rfid_double_scan_restart').checked=!!rfid.double_scan_restart;field('rfid_remove_action').value=rfid.remove_action||'';field('rfid_busy_pin').value=rfid.busy_pin||'';field('rfid_reset_pin').value=rfid.reset_pin||'';field('rfid_open_now_playing').value=rfid.open_now_playing?'full':'mini';if($('rfid-reader-type'))$('rfid-reader-type').value=rfid.selected_reader_type||'hid-keyboard-wedge';updateRFIDReaderTypeUI();
 field('buttons_enabled').checked=!!v.buttons?.enabled;renderButtonsGrid(v.buttons||{});renderPowerLED(v.buttons||{});fillPowerSetup(v);
 const rotary=v.rotary||{};field('rotary_enabled').checked=!!rotary.enabled;field('rotary_clock_pin').value=Number(rotary.clock_pin||0);field('rotary_data_pin').value=Number(rotary.data_pin||0);field('rotary_pull_mode').value=rotary.pull_mode||'up';field('rotary_debounce_ms').value=Number(rotary.debounce_ms||2);field('rotary_invert_direction').checked=!!rotary.invert_direction;field('rotary_press_pin').value=Number(rotary.press_pin||0);field('rotary_press_action').value=rotary.press_action||'none';field('rotary_press_pull_mode').value=rotary.press_pull_mode||'up';field('rotary_press_debounce_ms').value=Number(rotary.press_debounce_ms??50);
 const fan=v.fan||{};field('fan_enabled').checked=!!fan.enabled;field('fan_pin').value=Number(fan.pin||12);field('fan_temp_25').value=Number(fan.temp_25||45);field('fan_temp_50').value=Number(fan.temp_50||55);field('fan_temp_75').value=Number(fan.temp_75||65);field('fan_temp_100').value=Number(fan.temp_100||75);
 const smartHome=v.smart_home||{};field('ha_discovery_enabled').checked=smartHome.home_assistant_discovery!=='disabled';
 fillParentalSettings(v.parental_control||{});
 void loadFanStatus();void loadHomeAssistantDiscoveryStatus();void loadParentalStatus();
}
const BUTTON_ACTIONS=[['play_pause','buttons_play_pause','Play/Pause'],['previous','buttons_previous','Zurück'],['next','buttons_next','Weiter'],['volume_up','buttons_volume_up','Lauter'],['volume_down','buttons_volume_down','Leiser'],['output_switch','headphones_button','Audioausgang wechseln'],['headphone_detect','headphone_detector_title','Kopfhörer-Steckererkennung']];
// Content display is intentionally one global mode for the first public releases.
// Per-media overrides remain backward-compatible in the store but are not exposed
// until every corresponding QML view consumes them consistently.
function appendLEDControls(wrap,led,prefix,parentEnabled){
 const enabledLabel=document.createElement('label');enabledLabel.className='toggle';const enabled=document.createElement('input');enabled.type='checkbox';enabled.className=prefix+'-enabled';enabled.checked=!!led.enabled;enabledLabel.append(enabled);const enabledText=document.createElement('span');enabledText.textContent=t('buttons_led_enable','LED-Beleuchtung aktivieren');enabledLabel.append(enabledText);wrap.append(enabledLabel);
 const pinLabel=document.createElement('label');pinLabel.innerHTML='<span>'+t('buttons_led_pin','LED GPIO (BCM)')+'</span>';const pin=document.createElement('input');pin.type='number';pin.min='0';pin.max='53';pin.className=prefix+'-pin';pin.value=Number(led.pin||0);pinLabel.append(pin);wrap.append(pinLabel);
 const lowLabel=document.createElement('label');lowLabel.className='toggle';const low=document.createElement('input');low.type='checkbox';low.className=prefix+'-active-low';low.checked=!!led.active_low;lowLabel.append(low);const lowText=document.createElement('span');lowText.textContent=t('buttons_led_active_low','LED Active Low');lowLabel.append(lowText);wrap.append(lowLabel);
 const parentOK=()=>typeof parentEnabled==='function'?!!parentEnabled():true;
 const sync=()=>{const available=parentOK();enabled.disabled=!available;pin.disabled=!available||!enabled.checked;low.disabled=!available||!enabled.checked};
 enabled.addEventListener('change',sync);sync();
 return {enabled,pin,low,sync}
}
function renderPowerLED(buttons){
 const grid=$('power-led-grid');if(!grid)return;grid.replaceChildren();
 const power=buttons.power_led||{enabled:false,pin:13,active_low:false};
 const row=document.createElement('div');row.className='button-pin-row power-led-row';
 appendLEDControls(row,power,'power-led');grid.append(row);
}
function readPowerLED(){
 return {enabled:!!document.querySelector('#power-led-grid .power-led-enabled')?.checked,
  pin:Number(document.querySelector('#power-led-grid .power-led-pin')?.value||13),
  active_low:!!document.querySelector('#power-led-grid .power-led-active-low')?.checked};
}
function fillPowerSetup(v){
 const mode=v.mupihat?.enabled?'hat':v.onoff_shim?.enabled?'shim':'basic';
 const selected=document.querySelector('[name="power_hardware"][value="'+mode+'"]');if(selected)selected.checked=true;
 $('power-button-enabled').checked=!!v.power_button?.enabled;
 $('power-button-pin').value=Number(v.power_button?.pin||3);
 updatePowerSetupUI();
}
function updatePowerSetupUI(){
 const mode=document.querySelector('[name="power_hardware"]:checked')?.value||'basic';
 ['basic','hat','shim'].forEach(type=>{$('power-setup-'+type).hidden=mode!==type});
 $('power-button-pin').disabled=mode!=='basic'||!$('power-button-enabled').checked;
}
function renderButtonsGrid(buttons){
 const grid=$('buttons-grid');grid.replaceChildren();
 BUTTON_ACTIONS.forEach(([action,i18nKey,fallback])=>{
  const pin=buttons[action]||{};const detector=action==='headphone_detect';
  const wrap=document.createElement('div');wrap.className='button-pin-row';wrap.dataset.action=action;
  const title=document.createElement('strong');title.textContent=t(i18nKey,fallback);wrap.append(title);
  const enabledLabel=document.createElement('label');enabledLabel.className='toggle';const enabledInput=document.createElement('input');enabledInput.type='checkbox';enabledInput.className='button-enabled';enabledInput.checked=!pin.disabled&&Number(pin.pin||0)>0;enabledLabel.append(enabledInput);const enabledText=document.createElement('span');enabledText.textContent=detector?t('headphone_detector_enable','Automatische Erkennung aktivieren'):t('buttons_single_enable','Diese Taste aktivieren');enabledLabel.append(enabledText);wrap.append(enabledLabel);
  const pinLabel=document.createElement('label');const pinLabelText=document.createElement('span');pinLabelText.textContent=t('buttons_pin','GPIO-Pin');pinLabel.append(pinLabelText);const pinInput=document.createElement('input');pinInput.type='number';pinInput.min=detector?'2':'0';pinInput.max=detector?'27':'53';pinInput.className='button-pin';pinInput.value=pin.pin||(detector?'':0);pinLabel.append(pinInput);wrap.append(pinLabel);
  const pullLabel=document.createElement('label');const pullLabelText=document.createElement('span');pullLabelText.textContent=t('buttons_pull_mode','Pull');pullLabel.append(pullLabelText);const pullSelect=document.createElement('select');pullSelect.className='button-pull';['up','down','none'].forEach(mode=>pullSelect.append(new Option(mode,mode)));pullSelect.value=pin.pull_mode||'up';pullLabel.append(pullSelect);wrap.append(pullLabel);
  const activeLowLabel=document.createElement('label');activeLowLabel.className='toggle';const activeLowInput=document.createElement('input');activeLowInput.type='checkbox';activeLowInput.className='button-active-low';activeLowInput.checked=pin.active_low!==false;activeLowLabel.append(activeLowInput);const activeLowSpan=document.createElement('span');activeLowSpan.setAttribute('data-i18n','buttons_active_low');activeLowSpan.textContent=t('buttons_active_low','Active Low');activeLowLabel.append(activeLowSpan);wrap.append(activeLowLabel);
  const debounceLabel=document.createElement('label');const debounceLabelText=document.createElement('span');debounceLabelText.textContent=t('buttons_debounce','Entprellzeit (ms)');debounceLabel.append(debounceLabelText);const debounceInput=document.createElement('input');debounceInput.type='number';debounceInput.min='0';debounceInput.max='2000';debounceInput.className='button-debounce';debounceInput.value=pin.debounce_ms||50;debounceLabel.append(debounceInput);wrap.append(debounceLabel);
  if(detector){const hint=document.createElement('p');hint.className='hint';hint.textContent=t('headphone_detector_hint','Manuelle Auswahl bleibt bis zum nächsten stabilen Ein-/Ausstecken erhalten. Separat von den Hardwaretasten aktivierbar.');wrap.append(hint);}
  const ledTitle=document.createElement('strong');ledTitle.className='button-led-title';ledTitle.textContent=t('buttons_led_title','Tastenbeleuchtung');wrap.append(ledTitle);
  const ledWrap=document.createElement('div'); if(detector){ledTitle.hidden=true;ledWrap.hidden=true;}if(detector)wrap.append(ledWrap);
  const ledControls=appendLEDControls(detector?ledWrap:wrap,detector?{}:pin.led||{},'button-led',()=>!detector&&enabledInput.checked);
  const syncButton=()=>{const active=enabledInput.checked;pinInput.disabled=!active;pullSelect.disabled=!active;activeLowInput.disabled=!active;debounceInput.disabled=!active;ledTitle.classList.toggle('disabled-label',!active);ledControls.sync()};
  enabledInput.addEventListener('change',syncButton);syncButton();
  grid.append(wrap)
 })
 updateHeadphoneButtonVisibility();
}
function readButtonsGrid(){
 const out={power_led:readPowerLED()};
 document.querySelectorAll('#buttons-grid [data-action]').forEach(row=>{
  const action=row.dataset.action;
  const buttonEnabled=row.querySelector('.button-enabled').checked;
  out[action]={
   disabled:!buttonEnabled,
   pin:Number(row.querySelector('.button-pin').value||0),
   pull_mode:row.querySelector('.button-pull').value,
   active_low:row.querySelector('.button-active-low').checked,
   debounce_ms:Number(row.querySelector('.button-debounce').value||50),
   led:{
    enabled:row.querySelector('.button-led-enabled').checked,
    pin:Number(row.querySelector('.button-led-pin').value||0),
    active_low:row.querySelector('.button-led-active-low').checked
   }
  }
 });
 return out
}
function renderParentalCameraApps(){
 const root=$('parental-camera-apps');if(!root)return;
 root.replaceChildren();
 if(!parentalCameraApps.length){
  const empty=document.createElement('p');empty.className='hint';
  empty.textContent=t('parental_camera_empty','Keine installierte Community-App mit Kameraberechtigung gefunden.');
  root.append(empty);return
 }
 for(const app of parentalCameraApps){
  const label=document.createElement('label');label.className='toggle parental-provider-option';
  const input=document.createElement('input');input.type='checkbox';input.name='parental_camera_'+app.id;
  input.dataset.parentalCameraApp=app.id;
  input.checked=parentalCameraApprovedApps.has(app.id);
  input.disabled=!field('parental_enabled').checked;
  input.addEventListener('change',()=>{
   if(input.checked)parentalCameraApprovedApps.add(app.id);
   else parentalCameraApprovedApps.delete(app.id);
  });
  const title=document.createElement('span');title.textContent=app.name||app.id;
  label.append(input,title);root.append(label)
 }
}
async function loadParentalCameraApps(){
 try{
  const data=await request('/api/admin/plugin-apps');
  updateParentalGameApps(data.apps||[]);
  updateCommunityHomeApps(data.apps||[]);
  parentalCameraApps=(data.apps||[]).filter(app=>app.enabled&&Array.isArray(app.permissions)&&app.permissions.includes('camera'));
  renderParentalCameraApps()
 }catch(error){
  const root=$('parental-camera-apps');
  if(root){root.replaceChildren();const note=document.createElement('p');note.className='hint';note.textContent=t('parental_camera_error','Kamera-Apps konnten nicht geladen werden: ')+error.message;root.append(note)}
 }
}
function updateParentalGameApps(apps){
 parentalGameApps=apps.map(app=>({id:app.id,name:app.name}));
 renderParentalGameApps()
}
document.addEventListener('community-apps-list-updated',event=>{updateParentalGameApps(event.detail||[]);updateCommunityHomeApps(event.detail||[])});
function renderParentalGameApps(){
 const root=$('parental-game-apps');if(!root)return;
 root.replaceChildren();
 const seen=new Set();
 for(const app of parentalGameApps){
  if(seen.has(app.id))continue;seen.add(app.id);
  const label=document.createElement('label');label.className='toggle parental-provider-option';
  const input=document.createElement('input');input.type='checkbox';
  input.dataset.parentalGameApp=app.id;
  input.checked=parentalGameUnrestrictedApps.has(app.id);
  input.disabled=!field('parental_enabled').checked||!field('parental_game_limits_enabled').checked;
  input.addEventListener('change',()=>{
   if(input.checked)parentalGameUnrestrictedApps.add(app.id);
   else parentalGameUnrestrictedApps.delete(app.id);
  });
  const title=document.createElement('span');title.textContent=app.name||app.id;
  label.append(input,title);root.append(label)
 }
}
function fillParentalSettings(parental={}){
 field('parental_enabled').checked=!!parental.enabled;
 parentalCameraApprovedApps=new Set(parental.camera_approved_apps||[]);
 parentalGameUnrestrictedApps=new Set(parental.game_unrestricted_apps||[]);
 field('parental_game_limits_enabled').checked=!!parental.game_limits_enabled;
 const gameLimits=parental.game_limits_minutes||{};
 PARENTAL_DAYS.forEach(day=>{const input=field('parental_game_limit_'+day);if(input)input.value=Number(gameLimits[day]||0)});
 renderParentalGameApps();
 void loadParentalCameraApps();
 field('parental_schedule_enabled').checked=!!parental.schedule_enabled;
 field('parental_allowed_start').value=parental.allowed_start||'06:00';
 field('parental_allowed_end').value=parental.allowed_end||'21:00';
 field('parental_daily_limits_enabled').checked=!!parental.daily_limits_enabled;
 const limits=parental.daily_limits_minutes||{};
 PARENTAL_DAYS.forEach(day=>{const input=field('parental_limit_'+day);if(input)input.value=Number(limits[day]||0)});
 field('parental_fade_out_seconds').value=Number(parental.fade_out_seconds||20);
 field('parental_limit_end').value=parental.limit_end||'';
 field('parental_limit_end_max').value=Number(parental.limit_end_max_minutes||30);
 field('parental_quiet_end').value=parental.quiet_end||'';
 field('parental_quiet_end_max').value=Number(parental.quiet_end_max_minutes||30);
 field('parental_day_start_hour').value=Number(parental.day_start_hour||0);
 const release=parental.sleep_release||{};
 field('parental_sleep_release_mode').value=release.mode||'manual';
 field('parental_sleep_release_hours').value=release.hours||8;
 field('parental_sleep_release_clock').value=release.clock||'07:00';
 PARENTAL_DAYS.forEach(day=>{field('parental_sleep_release_'+day).value=release.weekdays?.[day]||(['sat','sun'].includes(day)?'07:30':'06:30')});
 field('parental_block_output').checked=!!parental.block_output_selection;
 field('parental_block_offline').checked=!!parental.block_child_offline_changes;
 const blocked=new Set(parental.blocked_providers||[]);document.querySelectorAll('[data-parental-provider]').forEach(input=>{input.checked=blocked.has(input.dataset.parentalProvider)});
 parentalQuietWindows=(parental.quiet_windows||[]).map(window=>({
  name:String(window.name||''),enabled:window.enabled!==false,weekdays:Array.isArray(window.weekdays)?[...window.weekdays]:[],
  start:window.start||'20:00',end:window.end||'07:00'
 }));
 renderParentalQuietWindows();toggleParentalUI()
}
function parentalDayLabel(day){
 const fallback={mon:'Mo',tue:'Di',wed:'Mi',thu:'Do',fri:'Fr',sat:'Sa',sun:'So'};
 return t('weekday_'+day,fallback[day]||day)
}
function fillNightFade(minutes){
 const select=field('display_night_fade_minutes');if(!select)return;
 select.replaceChildren(...[...new Set([0,15,30,60,minutes])].sort((a,b)=>a-b).map(value=>{const option=document.createElement('option');option.value=value;option.textContent=value?t('display_night_fade_minutes','{n} Minuten').replace('{n}',value):t('display_night_fade_none','Sofort');return option}));
 select.value=String(minutes)
}
// The place is only taken over here; it is saved with the display settings.
function showNightPlace(data){
 const status=$('display-night-place-status');if(!status)return;
 if(!data?.place){status.textContent=t('display_night_place_none','Noch kein Ort gewählt. Bis dahin gelten die Uhrzeiten.');return}
 const text=data.sunset?t('display_night_place_times','{place}: heute Sonnenaufgang {sunrise}, Sonnenuntergang {sunset}'):data.sunset===''?t('display_night_place_polar','{place}: heute kein Sonnenauf- oder -untergang, es gelten die Uhrzeiten'):'{place}';
 status.textContent=text.replace('{sunrise}',data.sunrise||'').replace('{sunset}',data.sunset||'').replace('{place}',()=>data.place.name)
}
async function searchNightPlace(){
 const button=$('display-night-place-search'),input=$('display-night-place-name');
 if(!input.value.trim()){input.focus();return}
 button.disabled=true;
 try{
  const data=await request('/api/admin/display/night-place/search',{method:'POST',body:JSON.stringify({place:input.value.trim()})});
  displayNightPlace=data.place;showNightPlace(data);renderDisplayNightWindows();toggleDisplayPowerUI();
  field('display_night_fade_minutes').dispatchEvent(new Event('change',{bubbles:true}))
 }catch(e){message(e.message,true)}
 finally{button.disabled=false}
}
function renderDisplayNightWindows(){
 const root=$('display-night-windows');if(!root)return;root.replaceChildren();
 if(!displayNightWindows.length){const p=document.createElement('p');p.className='hint';p.textContent=t('display_night_empty','Noch kein Zeitfenster eingerichtet.');root.append(p);return}
 displayNightWindows.forEach((window,index)=>{
  const card=document.createElement('div');card.className='parental-quiet-row';
  const top=document.createElement('div');top.className='parental-quiet-head';
  const enabledLabel=document.createElement('label');enabledLabel.className='toggle';
  const enabled=document.createElement('input');enabled.type='checkbox';enabled.checked=window.enabled!==false;enabled.onchange=()=>{window.enabled=enabled.checked};
  const enabledText=document.createElement('span');enabledText.textContent=t('display_night_window_enabled','Aktiv');enabledLabel.append(enabled,enabledText);
  const remove=document.createElement('button');remove.type='button';remove.className='danger';remove.textContent=t('remove','Entfernen');remove.onclick=()=>{displayNightWindows.splice(index,1);renderDisplayNightWindows();toggleDisplayPowerUI()};
  top.append(enabledLabel,remove);card.append(top);
  const times=document.createElement('div');times.className='row-grid parental-time-grid';
  [['start','display_night_start','Von'],['end','display_night_end','Bis']].forEach(([key,label,fallback])=>{const l=document.createElement('label');const sp=document.createElement('span');sp.textContent=t(label,fallback);const input=document.createElement('input');input.type='time';input.step='60';input.value=window[key]||'';input.onchange=()=>window[key]=input.value;l.append(sp,input);times.append(l)});
  const sunLabel=document.createElement('label');sunLabel.className='toggle';
  const sun=document.createElement('input');sun.type='checkbox';sun.checked=!!window.sun;
  sun.onchange=()=>{window.sun=sun.checked;times.hidden=window.sun&&!!displayNightPlace;toggleDisplayPowerUI()};
  const sunText=document.createElement('span');sunText.textContent=t('display_night_sun','Von Sonnenuntergang bis Sonnenaufgang');sunLabel.append(sun,sunText);
  times.hidden=!!window.sun&&!!displayNightPlace;card.append(sunLabel,times);
  const days=document.createElement('div');days.className='parental-quiet-days';
  PARENTAL_DAYS.forEach(day=>{const label=document.createElement('label');const input=document.createElement('input');input.type='checkbox';input.checked=(window.weekdays||[]).includes(day);input.onchange=()=>{const selected=new Set(window.weekdays||[]);input.checked?selected.add(day):selected.delete(day);window.weekdays=PARENTAL_DAYS.filter(item=>selected.has(item))};const span=document.createElement('span');span.textContent=parentalDayLabel(day);label.append(input,span);days.append(label)});card.append(days);
  root.append(card)
 })
}
let screensaverPreviewState={segments:[],dx:1,dy:0,lastStep:0,turboSteps:0,hue:0,foodX:-1,foodY:-1,score:0,gameOverUntil:0};
function screensaverPreviewKey(x,y){return x+':'+y}
function screensaverPreviewSpawnFood(state,gw,gh){
 const occupied=new Set(state.segments.map(p=>screensaverPreviewKey(p.x,p.y)));
 for(let attempt=0;attempt<160;attempt++){
  const x=Math.floor(Math.random()*gw),y=Math.floor(Math.random()*gh);
  if(!occupied.has(screensaverPreviewKey(x,y))){state.foodX=x;state.foodY=y;return true}
 }
 for(let y=0;y<gh;y++)for(let x=0;x<gw;x++)if(!occupied.has(screensaverPreviewKey(x,y))){state.foodX=x;state.foodY=y;return true}
 state.foodX=-1;state.foodY=-1;return false
}
function screensaverPreviewResetState(){
 const canvas=$('screensaver-preview');
 const pixel=canvas?Math.max(3,Math.round(Number(field('screensaver_pixel_size')?.value||14)*canvas.width/800)):7;
 const gw=canvas?Math.max(4,Math.floor(canvas.width/pixel)):57,gh=canvas?Math.max(4,Math.floor(canvas.height/pixel)):34;
 const requested=Math.max(3,Math.min(80,Number(field('screensaver_length')?.value||26)));
 const len=Math.min(requested,Math.max(3,Math.floor(gw/2)-2)),startX=Math.max(1,Math.floor((gw-len)/2)),y=Math.floor(gh/2);
 const segments=[];for(let i=0;i<len;i++)segments.push({x:startX+i,y});
 screensaverPreviewState={segments,dx:1,dy:0,lastStep:0,turboSteps:0,hue:Math.random(),foodX:-1,foodY:-1,score:0,gameOverUntil:0};
 screensaverPreviewSpawnFood(screensaverPreviewState,gw,gh)
}
function resetScreensaverPreview(){screensaverPreviewResetState();drawScreensaverPreview()}
function screensaverPreviewColor(index,total){
 const mode=field('screensaver_color_mode')?.value||'rainbow';
 if(mode==='mono')return field('screensaver_color')?.value||'#55FFAA';
 if(mode==='theme')return index%2===0?'#ff4faf':'#55d6ff';
 if(mode==='neon'){const palette=['#ff37d1','#3cf6ff','#ffe84a','#63ff6b','#9b6cff'];return palette[index%palette.length]}
 const hue=((screensaverPreviewState.hue+(total-index)*0.045)%1)*360;
 return 'hsl('+hue.toFixed(0)+' 92% 58%)'
}
function drawScreensaverPreview(){
 const canvas=$('screensaver-preview');if(!canvas)return;
 const ctx=canvas.getContext('2d'),pixel=Math.max(3,Math.round(Number(field('screensaver_pixel_size')?.value||14)*canvas.width/800));
 ctx.imageSmoothingEnabled=false;ctx.fillStyle=field('screensaver_background')?.value||'#020305';ctx.fillRect(0,0,canvas.width,canvas.height);
 const state=screensaverPreviewState;
 if(state.foodX>=0&&state.foodY>=0){const inset=Math.max(1,Math.floor(pixel*.22));ctx.fillStyle='#fff';ctx.fillRect(state.foodX*pixel+inset,state.foodY*pixel+inset,Math.max(2,pixel-inset*2),Math.max(2,pixel-inset*2))}
 const seg=state.segments;
 for(let i=seg.length-1;i>=0;i--){const age=seg.length-1-i,alpha=Math.max(.22,1-age/Math.max(2,seg.length)*.72);ctx.globalAlpha=alpha;ctx.fillStyle=screensaverPreviewColor(i,seg.length);ctx.fillRect(seg[i].x*pixel+1,seg[i].y*pixel+1,Math.max(2,pixel-2),Math.max(2,pixel-2))}
 ctx.globalAlpha=1;
 if(state.gameOverUntil){ctx.fillStyle='rgba(0,0,0,.68)';ctx.fillRect(0,canvas.height/2-24,canvas.width,48);ctx.fillStyle='#fff';ctx.font='bold 16px monospace';ctx.textAlign='center';ctx.textBaseline='middle';ctx.fillText('GAME OVER · '+state.score,canvas.width/2,canvas.height/2)}
}
function screensaverPreviewArea(sx,sy,segments,gw,gh,tailMoves){
 const blocked=new Set(segments.slice(tailMoves?1:0).map(p=>screensaverPreviewKey(p.x,p.y)));blocked.delete(screensaverPreviewKey(sx,sy));
 const queue=[{x:sx,y:sy}],seen=new Set([screensaverPreviewKey(sx,sy)]),dirs=[[1,0],[-1,0],[0,1],[0,-1]];let count=0;
 while(queue.length&&count<260){const c=queue.shift();count++;for(const d of dirs){const x=c.x+d[0],y=c.y+d[1],k=screensaverPreviewKey(x,y);if(x<0||x>=gw||y<0||y>=gh||blocked.has(k)||seen.has(k))continue;seen.add(k);queue.push({x,y})}}
 return count
}
function screensaverPreviewMove(state,gw,gh){
 const head=state.segments[state.segments.length-1],dirs=[[1,0],[-1,0],[0,1],[0,-1]],choices=[];
 for(const d of dirs){if(d[0]===-state.dx&&d[1]===-state.dy)continue;const nx=head.x+d[0],ny=head.y+d[1];if(nx<0||nx>=gw||ny<0||ny>=gh)continue;const eating=nx===state.foodX&&ny===state.foodY,start=eating?0:1;let hit=false;for(let i=start;i<state.segments.length;i++)if(state.segments[i].x===nx&&state.segments[i].y===ny){hit=true;break}if(hit)continue;const area=screensaverPreviewArea(nx,ny,state.segments,gw,gh,!eating),dist=state.foodX>=0?Math.abs(state.foodX-nx)+Math.abs(state.foodY-ny):0,straight=d[0]===state.dx&&d[1]===state.dy?6:0;choices.push({dx:d[0],dy:d[1],nx,ny,eating,score:area*5-dist*2+straight+Math.random()*3})}
 choices.sort((a,b)=>b.score-a.score);return choices[0]||null
}
function screensaverPreviewStep(now){
 const canvas=$('screensaver-preview');if(!canvas||canvas.offsetParent===null)return;
 const state=screensaverPreviewState,pixel=Math.max(3,Math.round(Number(field('screensaver_pixel_size')?.value||14)*canvas.width/800));
 const gw=Math.max(4,Math.floor(canvas.width/pixel)),gh=Math.max(4,Math.floor(canvas.height/pixel)),base=Math.max(40,Number(field('screensaver_speed_ms')?.value||125)),turbo=!!field('screensaver_turbo_enabled')?.checked,currentDelay=state.turboSteps>0?Math.max(25,base*.28):base;
 if(now-state.lastStep<currentDelay){drawScreensaverPreview();return}state.lastStep=now;
 if(state.gameOverUntil){if(Date.now()>=state.gameOverUntil)screensaverPreviewResetState();drawScreensaverPreview();return}
 if(!state.segments.length){screensaverPreviewResetState();drawScreensaverPreview();return}
 const move=screensaverPreviewMove(state,gw,gh);if(!move){state.gameOverUntil=Date.now()+1150;state.turboSteps=0;drawScreensaverPreview();return}
 state.dx=move.dx;state.dy=move.dy;state.segments.push({x:move.nx,y:move.ny});
 if(move.eating){state.score++;screensaverPreviewSpawnFood(state,gw,gh)}else state.segments.shift();
 if(state.turboSteps>0)state.turboSteps--;else if(turbo&&Math.random()*100<Math.max(1,Number(field('screensaver_turbo_chance')?.value||4)))state.turboSteps=7+Math.floor(Math.random()*10);
 state.hue=(state.hue+.006)%1;drawScreensaverPreview()
}
// The preview only animates while its canvas is actually on screen (visible
// admin tab + scrolled into view); otherwise no timer exists at all.
{
 let previewTimer=null;
 const stopPreview=()=>{if(previewTimer!==null){clearInterval(previewTimer);previewTimer=null}};
 const startPreview=()=>{if(previewTimer===null&&!document.hidden)previewTimer=setInterval(()=>screensaverPreviewStep(performance.now()),30)};
 const canvas=$('screensaver-preview');
 if(canvas&&'IntersectionObserver' in window){
  let onScreen=false;
  new IntersectionObserver(entries=>{onScreen=entries[entries.length-1].isIntersecting;onScreen?startPreview():stopPreview()}).observe(canvas);
  document.addEventListener('visibilitychange',()=>{document.hidden?stopPreview():onScreen&&startPreview()})
 }else if(canvas){startPreview()}
}

const IDLE_ACTIONS=['dim','screensaver','off','standby','shutdown'];
function idleActionLabel(action){
 return {dim:t('display_idle_dim','Display dimmen'),screensaver:t('display_idle_screensaver','Bildschirmschoner'),off:t('display_idle_off','Display ausschalten'),standby:t('idle_action_standby','Standby'),shutdown:t('idle_action_shutdown','Ausschalten')}[action]||action;
}
function idleSplitSeconds(seconds){
 if(seconds>=3600&&seconds%3600===0)return [seconds/3600,3600];
 if(seconds>=60&&seconds%60===0)return [seconds/60,60];
 return [seconds,1];
}
function renderIdleSequences(){
 ['playing','stopped'].forEach(kind=>{
  const root=$('idle-steps-'+kind);if(!root)return;root.replaceChildren();
  const steps=idleSequences[kind];const actions=kind==='playing'?IDLE_ACTIONS.slice(0,3):IDLE_ACTIONS;
  if(!steps.length){const p=document.createElement('p');p.className='hint';p.textContent=t('idle_no_steps','Keine Stufe: Display bleibt an.');root.append(p)}
  steps.forEach((step,index)=>{
   const row=document.createElement('div');row.className='idle-step';
   const lead=document.createElement('span');lead.textContent=index===0?t('idle_after_first','Nach'):t('idle_after_next','dann nach weiteren');
   const [amount,unit]=idleSplitSeconds(Number(step.after_seconds)||60);
   const value=document.createElement('input');value.type='number';value.min='1';value.max='1440';value.value=amount;value.setAttribute('aria-label',t('idle_duration','Dauer'));
   const units=document.createElement('select');units.setAttribute('aria-label',t('idle_unit','Einheit'));
   [[1,t('unit_seconds','Sekunden')],[60,t('unit_minutes','Minuten')],[3600,t('unit_hours','Stunden')]].forEach(([factor,label])=>{const o=document.createElement('option');o.value=factor;o.textContent=label;units.append(o)});units.value=String(unit);
   const update=()=>{step.after_seconds=Math.max(10,Math.min(86400,Math.round(Number(value.value||0)*Number(units.value))))};
   value.oninput=update;units.onchange=update;
   const action=document.createElement('select');action.setAttribute('aria-label',t('idle_action','Aktion'));
   actions.forEach(name=>{const o=document.createElement('option');o.value=name;o.textContent=idleActionLabel(name);action.append(o)});
   action.value=actions.includes(step.action)?step.action:actions[0];step.action=action.value;
   action.onchange=()=>{step.action=action.value;toggleDisplayPowerUI()};
   const remove=document.createElement('button');remove.type='button';remove.className='danger';remove.textContent='✕';remove.title=t('remove','Entfernen');remove.setAttribute('aria-label',t('remove','Entfernen'));
   remove.onclick=()=>{steps.splice(index,1);renderIdleSequences();toggleDisplayPowerUI()};
   row.append(lead,value,units,action,remove);root.append(row);
  });
  const add=$('idle-add-'+kind);if(add)add.disabled=steps.length>=5;
 });
}
function addIdleStep(kind){
 const steps=idleSequences[kind];const actions=kind==='playing'?IDLE_ACTIONS.slice(0,3):IDLE_ACTIONS;
 const deepest=steps.reduce((depth,step)=>Math.max(depth,actions.indexOf(step.action)),-1);
 if(deepest>=actions.length-1||steps.length>=5)return;
 // A screensaver can be followed by dimming without replacing the saver.
 const next=steps.length&&steps[steps.length-1].action==='screensaver'&&!steps.some(step=>step.action==='dim')
  ?'dim':actions[deepest<0?1:deepest+1];
 steps.push({after_seconds:next==='standby'||next==='shutdown'?1800:300,action:next});
 renderIdleSequences();toggleDisplayPowerUI();
}
function toggleDisplayPowerUI(){
 const used=new Set([...idleSequences.playing,...idleSequences.stopped].map(step=>step.action));
 const screensaver=used.has('screensaver');const dimmed=screensaver||used.has('dim');
 if(field('display_idle_brightness'))field('display_idle_brightness').disabled=!dimmed;
 if($('display-idle-brightness-row'))$('display-idle-brightness-row').hidden=!dimmed;
 if($('screensaver-settings'))$('screensaver-settings').hidden=!screensaver;
 const galleryMode=field('screensaver_style')?.value==='photo-gallery';
 if($('screensaver-gallery-config'))$('screensaver-gallery-config').hidden=!screensaver||!galleryMode;
 if($('screensaver-worm-config'))$('screensaver-worm-config').hidden=galleryMode;
 if($('screensaver-color-row'))$('screensaver-color-row').hidden=field('screensaver_color_mode')?.value!=='mono';
 document.querySelectorAll('#screensaver-settings input,#screensaver-settings select').forEach(control=>{control.disabled=!screensaver});
 if(screensaver&&!galleryMode)resetScreensaverPreview();
 const night=!!field('display_night_enabled')?.checked;
 if(field('display_night_brightness'))field('display_night_brightness').disabled=!night;
 if($('display-night-brightness-row'))$('display-night-brightness-row').hidden=!night;
 if($('display-add-night-window'))$('display-add-night-window').disabled=!night;
 if($('display-night-more'))$('display-night-more').hidden=!night;
 if($('display-night-place'))$('display-night-place').hidden=!displayNightWindows.some(window=>window.sun);
 document.querySelectorAll('#display-night-windows input,#display-night-windows button').forEach(control=>{control.disabled=!night})
}
function renderParentalQuietWindows(){renderQuietWindowEditor($('parental-quiet-windows'),parentalQuietWindows,toggleParentalUI)}
function renderQuietWindowEditor(root,windows,onChange){
 if(!root)return;root.replaceChildren();
 if(!windows.length){const p=document.createElement('p');p.className='hint';p.textContent=t('parental_quiet_empty','Noch keine Ruhezeit eingerichtet.');root.append(p);return}
 windows.forEach((window,index)=>{
  const card=document.createElement('div');card.className='parental-quiet-row';
  const top=document.createElement('div');top.className='parental-quiet-head';
  const enabledLabel=document.createElement('label');enabledLabel.className='toggle';
  const enabled=document.createElement('input');enabled.type='checkbox';enabled.checked=window.enabled!==false;enabled.onchange=()=>{window.enabled=enabled.checked;onChange()};
  const enabledText=document.createElement('span');enabledText.textContent=t('parental_quiet_enabled','Aktiv');enabledLabel.append(enabled,enabledText);
  const remove=document.createElement('button');remove.type='button';remove.className='danger';remove.textContent=t('remove','Entfernen');remove.onclick=()=>{windows.splice(index,1);renderQuietWindowEditor(root,windows,onChange);onChange()};
  top.append(enabledLabel,remove);card.append(top);
  const nameLabel=document.createElement('label');const nameText=document.createElement('span');nameText.textContent=t('parental_quiet_name','Name');const name=document.createElement('input');name.type='text';name.maxLength=80;name.value=window.name;name.placeholder=t('parental_quiet_name_placeholder','z. B. Schulnacht');name.oninput=()=>window.name=name.value;nameLabel.append(nameText,name);card.append(nameLabel);
  const times=document.createElement('div');times.className='row-grid parental-time-grid';
  [['start','parental_quiet_start','Von'],['end','parental_quiet_end','Bis']].forEach(([key,label,fallback])=>{const l=document.createElement('label');const sp=document.createElement('span');sp.textContent=t(label,fallback);const input=document.createElement('input');input.type='time';input.step='60';input.value=window[key]||'';input.onchange=()=>window[key]=input.value;l.append(sp,input);times.append(l)});card.append(times);
  const days=document.createElement('div');days.className='parental-quiet-days';
  PARENTAL_DAYS.forEach(day=>{const label=document.createElement('label');const input=document.createElement('input');input.type='checkbox';input.checked=(window.weekdays||[]).includes(day);input.onchange=()=>{const selected=new Set(window.weekdays||[]);input.checked?selected.add(day):selected.delete(day);window.weekdays=PARENTAL_DAYS.filter(item=>selected.has(item))};const span=document.createElement('span');span.textContent=parentalDayLabel(day);label.append(input,span);days.append(label)});card.append(days);
  root.append(card)
 })
}
function readParentalLimits(){
 const limits={};PARENTAL_DAYS.forEach(day=>{limits[day]=Number(field('parental_limit_'+day)?.value||0)});return limits
}
function readParentalGameLimits(){
 const limits={};PARENTAL_DAYS.forEach(day=>{limits[day]=Number(field('parental_game_limit_'+day)?.value||0)});return limits
}
function parentalDuration(seconds){
 seconds=Math.max(0,Number(seconds)||0);const minutes=Math.floor(seconds/60),hours=Math.floor(minutes/60),mins=minutes%60;
 if(hours)return hours+' h '+mins+' min';return minutes+' min'
}
function renderParentalHistory(state){
 const root=$('parental-history');if(!root)return;root.replaceChildren();
 const history=state?.history||[];if(!history.length)return;
 const title=document.createElement('strong');title.textContent=t('parental_history_title','Hörzeit – letzte 7 Tage');root.append(title);
 const list=document.createElement('div');list.className='parental-history-grid';
 history.forEach(day=>{const row=document.createElement('div');const date=document.createElement('span');const d=new Date(day.date+'T12:00:00');date.textContent=Number.isNaN(d.getTime())?day.date:d.toLocaleDateString(locale||undefined,{weekday:'short',day:'2-digit',month:'2-digit'});const usage=document.createElement('strong');usage.textContent=parentalDuration(day.listening_seconds)+(day.limit_minutes?' / '+day.limit_minutes+' min':'');row.append(date,usage);list.append(row)});
 root.append(list);
 const games=document.createElement('strong');games.textContent=t('parental_games_history_title','App-Zeit – letzte 7 Tage');root.append(games);
 const gameList=document.createElement('div');gameList.className='parental-history-grid';
 history.forEach(day=>{const row=document.createElement('div');const date=document.createElement('span');const d=new Date(day.date+'T12:00:00');date.textContent=Number.isNaN(d.getTime())?day.date:d.toLocaleDateString(locale||undefined,{weekday:'short',day:'2-digit',month:'2-digit'});const usage=document.createElement('strong');usage.textContent=parentalDuration(day.game_seconds)+(day.game_limit_minutes?' / '+(day.game_limit_minutes+Number(day.game_extension_minutes||0))+' min':'');row.append(date,usage);gameList.append(row)});
 root.append(gameList)
}
async function runParentalAction(action,minutes=0,extra={}){
 try{const state=await request('/api/parental-control/action',{method:'POST',body:JSON.stringify({action,minutes,...extra})});renderParentalStatus(state);renderParentalHistory(state);message(t('parental_action_saved','Elternsteuerung aktualisiert.'))}
 catch(error){message(error.message,true)}
}
async function createParentPairingCode(){
 const button=$('parental-parent-pairing');if(!button)return;button.disabled=true;
 try{
  const data=await request('/api/admin/app/pairing-code?scope=parent',{method:'POST',body:'{}'}),code=String(data.code||'');
  const root=$('parental-parent-pairing-result');root.replaceChildren();
  const label=document.createElement('small');label.textContent=t('parental_parent_code','Eltern-Verbindungscode');
  const value=document.createElement('strong');value.className='app-pairing-code';value.textContent=code.replace(/(\d{3})(\d{3})/,'$1 $2');
  const expiry=document.createElement('small');expiry.textContent=t('app_pairing_expires','Gültig bis {time}.').replace('{time}',new Date(data.expires_at).toLocaleTimeString([], {hour:'2-digit',minute:'2-digit'}));
  const link=document.createElement('a');link.className='button-link';link.textContent=t('app_pairing_open','Lokale App dieser Box öffnen');link.href=appPairingLocalURL(code);
  const central=document.createElement('a');central.className='button-link';central.textContent=t('app_pairing_open_central','Zentrale MuPiBox-App öffnen');central.href='https://app.mupibox.de/#pair='+appPairPayload(code);
  root.append(label,value,expiry,link,central);root.hidden=false
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
function toggleParentalUI(){
 syncProfileAccess();
 const master=field('parental_enabled');
 const alreadyEnabled=!!settings?.parental_control?.enabled;
 const needsPassword=!authState.protected&&!alreadyEnabled;
 if(master)master.disabled=needsPassword;
 if($('parental-password-warning'))$('parental-password-warning').hidden=!needsPassword;
 const enabled=!!master?.checked;
 const schedule=enabled&&!!field('parental_schedule_enabled')?.checked;
 const daily=enabled&&!!field('parental_daily_limits_enabled')?.checked;
 const gameDaily=enabled&&!!field('parental_game_limits_enabled')?.checked;
 if(field('parental_game_limits_enabled'))field('parental_game_limits_enabled').disabled=!enabled;
 PARENTAL_DAYS.forEach(day=>{const input=field('parental_game_limit_'+day);if(input)input.disabled=!gameDaily});
 document.querySelectorAll('[data-parental-game-app]').forEach(input=>{input.disabled=!gameDaily});
 if(field('parental_schedule_enabled'))field('parental_schedule_enabled').disabled=!enabled;
 if(field('parental_allowed_start'))field('parental_allowed_start').disabled=!schedule;
 if(field('parental_allowed_end'))field('parental_allowed_end').disabled=!schedule;
 if(field('parental_daily_limits_enabled'))field('parental_daily_limits_enabled').disabled=!enabled;
 PARENTAL_DAYS.forEach(day=>{const input=field('parental_limit_'+day);if(input)input.disabled=!daily});
 if(field('parental_fade_out_seconds'))field('parental_fade_out_seconds').disabled=!enabled;
 ['day_start_hour','limit_end','limit_end_max','quiet_end','quiet_end_max'].forEach(name=>{const input=field('parental_'+name);if(input)input.disabled=!enabled});
 toggleSleepReleaseUI(enabled);
 document.querySelectorAll('#parental-quiet-windows input,#parental-quiet-windows button').forEach(input=>{input.disabled=!enabled});
 if($('parental-add-quiet'))$('parental-add-quiet').disabled=!enabled;
 document.querySelectorAll('[data-parental-provider]').forEach(input=>{input.disabled=!enabled});
 document.querySelectorAll('[data-parental-camera-app]').forEach(input=>{input.disabled=!enabled});
 if(field('parental_block_output'))field('parental_block_output').disabled=!enabled;
 if(field('parental_block_offline'))field('parental_block_offline').disabled=!enabled;
 document.querySelectorAll('.parental-live-actions button,#parental-sleep-minutes,#parental-sleep-action,.parental-sleep-actions button').forEach(control=>{control.disabled=!enabled});
 // The parents' pairing entry is only offered once parental controls have
 // actually been saved as enabled, never for an unsaved checkbox change.
 const parentApp=$('parental-parent-app-settings');
 if(parentApp){
  const available=!!settings?.parental_control?.enabled;
  parentApp.dataset.unavailable=available?'0':'1';
  parentApp.hidden=!available||$('box-view')?.dataset.activeSubview!=='app';
 }
 if($('parental-parent-pairing'))$('parental-parent-pairing').disabled=!authState.protected||!settings?.parental_control?.enabled;
}
function readSleepRelease(){
 const mode=field('parental_sleep_release_mode').value;
 if(mode==='duration')return {mode,hours:Number(field('parental_sleep_release_hours').value)};
 if(mode==='clock')return {mode,clock:field('parental_sleep_release_clock').value};
 if(mode==='weekday')return {mode,weekdays:Object.fromEntries(PARENTAL_DAYS.map(day=>[day,field('parental_sleep_release_'+day).value]))};
 return {mode:'manual'};
}
function toggleSleepReleaseUI(enabled){
 const mode=field('parental_sleep_release_mode').value;
 field('parental_sleep_release_mode').disabled=!enabled;
 for(const key of ['duration','clock','weekday']){
  const row=$('parental-sleep-release-'+key);row.hidden=mode!==key;
  row.querySelectorAll('input').forEach(input=>{input.disabled=!enabled||mode!==key});
 }
}
function parentalReasonLabel(reason,name=''){
 const labels={outside_allowed_hours:['parental_reason_schedule','Außerhalb des erlaubten Zeitfensters'],quiet_window:['parental_reason_quiet','Ruhezeit'],quiet_now:['parental_reason_quiet_now','Sofortsperre'],daily_limit:['parental_reason_limit','Tageslimit erreicht'],sleep_timer:['parental_reason_sleep','Schlaf-Timer abgelaufen']};
 const entry=labels[reason];return entry?t(entry[0],entry[1])+(name?' · '+name:''):t('parental_reason_none','Keine Sperre aktiv')
}
function renderParentalGameUsage(state){
 const root=$('parental-games-today-status');if(!root)return;
 const used=parentalDuration(state?.game_seconds_today||0);
 const limit=Number(state?.game_limit_minutes||0);
 const extra=Number(state?.game_extension_minutes||0);
 root.textContent=t('parental_games_used_today','App-Zeit heute')+': '+used+
   (state?.game_limits_enabled&&limit>0?' / '+(limit+extra)+' min':'');
}
// The sleep timer, and a power-off timer set in Home Assistant.
function runningSleepTimers(state){
 const sleep=Number(state?.sleep_timer_remaining_seconds||0),off=Number(state?.poweroff_timer_remaining_seconds||0),action=state?.sleep_timer_action||'stop',timers=[];
 if(sleep>0)timers.push({action,seconds:sleep});
 if(off>0&&!(sleep>0&&action==='poweroff'&&Math.abs(off-sleep)<=2))timers.push({action:'poweroff',seconds:off});
 return timers.sort((a,b)=>a.seconds-b.seconds);
}
function renderParentalStatus(state){
 renderParentalGameUsage(state);
 const root=$('parental-live-status');if(!root)return;
 const enabled=!!state?.enabled,locked=!!state?.locked;
 const stateText=!enabled?t('parental_status_off','Deaktiviert'):locked?t('parental_status_locked','Gesperrt'):t('parental_status_open','Freigegeben');
 let next='—';
 if(state?.next_change){const date=new Date(state.next_change);if(!Number.isNaN(date.getTime()))next=date.toLocaleString(locale||undefined,{weekday:'short',hour:'2-digit',minute:'2-digit'})}
 const today=parentalDuration(state?.listening_seconds_today||0)+(state?.daily_limit_minutes?' / '+(Number(state.daily_limit_minutes)+Number(state.daily_extension_minutes||0))+' min':'');
 root.replaceChildren(
  statusItem(t('parental_status_state','Status'),stateText),
  statusItem(t('parental_status_reason','Regel'),enabled?parentalReasonLabel(state?.reason,state?.active_quiet_window):'—'),
  statusItem(t('parental_status_today','Heute gehört'),today),
  statusItem(t('parental_status_remaining','Verbleibend'),state?.daily_limit_minutes?parentalDuration(state?.remaining_seconds_today||0):'—'),
  statusItem(t('parental_status_next','Nächste Änderung'),next)
 );
 for(const timer of runningSleepTimers(state))root.append(statusItem(t('parental_sleep_timer','Sleep timer'),t('sleep_action_'+timer.action,timer.action)+' · '+Math.ceil(timer.seconds/60)+' min'));
 if(state?.sleep_release_at){
  const release=new Date(state.sleep_release_at);
  if(!Number.isNaN(release.getTime()))root.append(statusItem(t('parental_sleep_release_at','Schlaf-Timer-Freigabe'),release.toLocaleString(locale||undefined,{weekday:'short',hour:'2-digit',minute:'2-digit'})));
 }
 if(state?.photos)root.append(statusItem(t('parent_photos_today','Photo time today'),parentalDuration(state.photos.used_seconds_today||0)+(state.photos.limited?' / '+(Number(state.photos.limit_minutes)+Number(state.photos.extension_minutes||0))+' min':'')));
 if(state?.profile_name)root.append(statusItem(t('parent_profiles_active','Active profile'),state.profile_name));
 root.classList.toggle('parental-locked',enabled&&locked)
}
let parentProfileData=null,parentProfileBusy=false,parentProfileNavigation=null;
function syncProfileAccess(){
 const allowed=authState.protected&&authState.authenticated;
 $('parent-profile-settings').disabled=!allowed;
 $('profile-password-warning').hidden=authState.protected;
 if(!allowed){parentProfileData=null;$('parent-profile-select').replaceChildren();$('parent-profile-name').value='';$('parent-profile-new-name').value='';$('parent-touch-pin').value='';}
}
$('profile-open-security').onclick=()=>navigateAdmin('box','security');
$('open-user-profiles').onclick=()=>navigateAdmin('profiles');
function newLocalProfileID(){
 return 'p-'+Array.from(crypto.getRandomValues(new Uint8Array(12)),n=>n.toString(16).padStart(2,'0')).join('');
}

function renderParentProfileSettings(data){
 const select=$('parent-profile-select'),previous=parentProfileData===null?null:select.value;parentProfileData=data;
 select.replaceChildren();const base=document.createElement('option');base.value='';base.textContent=t('parent_profiles_box','Box-wide mode');select.append(base);
 for(const profile of data.profiles||[]){const option=document.createElement('option');option.value=profile.id;option.textContent=profile.name+(profile.id===data.active?' *':'');select.append(option)}
 select.value=[...select.options].some(o=>o.value===previous)?previous:(data.active||'');renderParentProfileFields();announceProfile()
 const copy=$('parent-profile-create-library'),chosen=copy.value;
 [...copy.options].filter(o=>o.dataset.child).forEach(o=>o.remove());
 for(const profile of data.profiles||[]){const option=document.createElement('option');option.value=profile.id;option.dataset.child='1';option.textContent=t('children_start_like','Eigene: wie {name}').replace('{name}',profile.name);copy.append(option)}
 copy.value=[...copy.options].some(o=>o.value===chosen)?chosen:'';
}
function announceProfile(){
 document.dispatchEvent(new CustomEvent('mupibox-profile-selected',{detail:{id:$('parent-profile-select').value,ids:(parentProfileData?.profiles||[]).map(p=>p.id)}}));
}
function renderParentProfileFields(){
 const selected=parentProfileData?.profiles?.find(p=>p.id===$('parent-profile-select').value),day=$('parent-profile-day').value;
 $('parent-profile-name').value=selected?.name||'';
 $('parent-profile-name').disabled=!selected;
 $('parent-profile-save').disabled=!selected;
 $('parent-profile-delete').disabled=!selected||selected.id===parentProfileData?.active;
 $('parent-profile-export').disabled=!selected||selected.id===parentProfileData?.active;
 $('parent-profile-import').disabled=(parentProfileData?.profiles?.length||0)>=(parentProfileData?.max_profiles||8);
 $('parent-profile-activate').disabled=($('parent-profile-select').value===(parentProfileData?.active||''));
 const count=parentProfileData?.profiles?.length||0,max=parentProfileData?.max_profiles||8;
 $('parent-profile-count').textContent=count+' / '+max;
 $('parent-profile-create').disabled=count>=max;
 $('parent-profile-new-name').disabled=count>=max;
 $('parent-profile-listen').value=selected?.listening_limits?.[day]??0;$('parent-profile-game').value=selected?.game_limits?.[day]??0;
 const photos=selected?.photos||parentProfileData?.box_photos||{};
 renderParentLibraryRows(selected);
 renderParentSpotifyChoices(selected);
 renderParentQuietWindows(selected);
 $('parent-profile-audible').hidden=!selected;
 $('parent-profile-audible-mode').value=selected?.audible_shared_progress?'shared':'local';
 $('parent-profile-audible-mode').disabled=!selected||selected.id===parentProfileData?.active;
 $('parent-profile-audible-save').disabled=!selected||selected.id===parentProfileData?.active;
 $('parent-profile-appearance').hidden=!selected;
 const themeSelect=$('parent-profile-theme'),inherit=document.createElement('option');
 inherit.value='';inherit.textContent=t('parent_profiles_box','Box-wide mode');
 themeSelect.replaceChildren(inherit);
 for(const option of document.querySelectorAll('select[name="theme"] option'))themeSelect.append(option.cloneNode(true));
 themeSelect.value=selected?.appearance?.theme||'';
 $('parent-profile-brightness').value=selected?.appearance?.brightness||0;
 $('parent-profile-clock').value=selected?.appearance?.clock_format||'';
 $('parent-profile-volume').value=selected?.appearance?.volume_percent??'';
 $('parent-touch-mode').value=parentProfileData?.touch_mode||'off';
 $('parent-touch-pin').value='';
 $('parent-touch-pin-status').textContent=selected?.pin_set?t('parent_touch_pin_set','PIN configured'):t('parent_touch_pin_unset','No PIN configured');
 $('parent-touch-pin').disabled=!selected;$('parent-touch-pin-save').disabled=!selected;$('parent-touch-pin-clear').disabled=!selected;
 $('parent-profile-photo-mode').value=photos.independent?'independent':photos.shared?'shared':'off';$('parent-profile-photo-limit').value=photos.limits?.[day]??0;
}
$('parent-profile-audible-save').onclick=()=>{
 const id=$('parent-profile-select').value,shared=$('parent-profile-audible-mode').value==='shared';
 if(!id||id===parentProfileData?.active)return;
 if(shared&&!window.confirm(t('profile_audible_progress_confirm','Allow this profile to read and update the shared Audible account position?')))return;
 void loadParentProfiles({action:'audible_progress',id,audible_shared_progress:shared})
};
$('parent-profile-appearance-save').onclick=()=>{
 const id=$('parent-profile-select').value,brightness=Number($('parent-profile-brightness').value);
 const raw=$('parent-profile-volume').value,volume_percent=raw===''?null:Number(raw);
 if(!id||!Number.isInteger(brightness)||brightness<0||brightness>100||(volume_percent!==null&&(!Number.isInteger(volume_percent)||volume_percent<0||volume_percent>100)))return;
 void loadParentProfiles({action:'appearance',id,appearance:{theme:$('parent-profile-theme').value,brightness,clock_format:$('parent-profile-clock').value,volume_percent}})
};
$('parent-touch-save').onclick=()=>loadParentProfiles({action:'touch_mode',touch_mode:$('parent-touch-mode').value});
$('parent-touch-pin-save').onclick=()=>{
 const id=$('parent-profile-select').value,pin=$('parent-touch-pin').value;
 if(!id||!/^\d{4}$/.test(pin))return;
 $('parent-touch-pin').value='';
 void loadParentProfiles({action:'pin',id,pin})
};
$('parent-touch-pin-clear').onclick=()=>{
 const id=$('parent-profile-select').value;if(id&&window.confirm(t('parent_touch_pin_clear','Remove PIN')))void loadParentProfiles({action:'pin',id,pin:''})
};
let parentProfileQuietDraft=[];
function renderParentQuietWindows(profile){
 $('parent-profile-quiet').hidden=!profile;
 parentProfileQuietDraft=(profile?.quiet_windows||[]).map(w=>({...w,weekdays:[...(w.weekdays||[])]}));
 renderQuietWindowEditor($('parent-profile-quiet-windows'),parentProfileQuietDraft,()=>{});
}
$('parent-profile-quiet-add').onclick=()=>{
 if(parentProfileQuietDraft.length>=14)return;
 parentProfileQuietDraft.push({name:t('parental_quiet_name_placeholder','Quiet time'),enabled:true,weekdays:[...PARENTAL_DAYS],start:'20:00',end:'07:00'});
 renderQuietWindowEditor($('parent-profile-quiet-windows'),parentProfileQuietDraft,()=>{});
};
$('parent-profile-quiet-save').onclick=()=>{
 const id=$('parent-profile-select').value;if(!id)return;
 void loadParentProfiles({action:'quiet_windows',id,quiet_windows:parentProfileQuietDraft.map(w=>({...w,name:w.name.trim()}))});
};
function renderParentLibraryRows(profile){
 const panel=$('parent-profile-library'),root=$('parent-library-rows');
 panel.hidden=!profile;root.replaceChildren();if(!profile)return;
 $('parent-library-restricted').checked=!!profile.library_restricted;
 const selected=new Set(profile.library_rows||[]);
 for(const category of parentProfileNavigation?.categories||[]){
  const group=document.createElement('fieldset'),legend=document.createElement('legend');
  legend.textContent=category.labels?.[locale]||category.labels?.de||category.labels?.en||category.id;group.append(legend);
  for(const row of category.rows||[]){
   const label=document.createElement('label'),input=document.createElement('input'),span=document.createElement('span');
   label.className='toggle';input.type='checkbox';input.value=row.id;input.checked=selected.has(row.id)||!profile.library_restricted;
   span.textContent=row.labels?.[locale]||row.labels?.de||row.labels?.en||row.id;label.append(input,span);group.append(label);
  }root.append(group);
 }
}
$('parent-library-save').onclick=()=>{
 const id=$('parent-profile-select').value;if(!id)return;
 const library_rows=[...$('parent-library-rows').querySelectorAll('input:checked')].map(e=>e.value);
 void loadParentProfiles({action:'library',id,library_restricted:$('parent-library-restricted').checked,library_rows})
};
let parentSpotifyCatalog=null,parentSpotifyRequest=0,parentSpotifySelection=new Set();
function renderParentSpotifyChoices(profile){
 const panel=$('parent-spotify-library'),root=$('parent-spotify-choices');
 panel.hidden=!profile;root.replaceChildren();if(!profile)return;
 $('parent-spotify-restricted').checked=!!profile.spotify_restricted;
 parentSpotifySelection=new Set(profile.spotify_items||[]);
 $('parent-spotify-save').disabled=parentSpotifyCatalog===null;
 $('parent-spotify-filter').hidden=parentSpotifyCatalog===null;
 if(parentSpotifyCatalog===null)return;
 for(const item of parentSpotifyCatalog){
  const label=document.createElement('label'),input=document.createElement('input'),span=document.createElement('span');
  label.className='toggle';input.type='checkbox';input.value=item.id;
  input.checked=parentSpotifySelection.has(item.id)||!profile.spotify_restricted;
  if(input.checked)parentSpotifySelection.add(item.id);
  input.onchange=()=>{if(input.checked)parentSpotifySelection.add(item.id);else parentSpotifySelection.delete(item.id)};
  span.textContent=item.title+' · '+item.kind+' · '+item.row;
  label.append(input,span);root.append(label)
 }
 filterParentSpotifyChoices();
}
function filterParentSpotifyChoices(){
 const term=$('parent-spotify-filter').value.trim().toLocaleLowerCase();
 for(const child of $('parent-spotify-choices').children)child.hidden=!!term&&!child.textContent.toLocaleLowerCase().includes(term);
}
$('parent-spotify-filter').oninput=filterParentSpotifyChoices;
$('parent-spotify-load').onclick=async()=>{
 const generation=++parentSpotifyRequest;
 try{
  const result=await request('/api/admin/parental/spotify-items');
  if(generation!==parentSpotifyRequest)return;
  parentSpotifyCatalog=result.items||[];
  renderParentSpotifyChoices(parentProfileData?.profiles?.find(p=>p.id===$('parent-profile-select').value));
  $('parent-spotify-result').textContent='';
 }catch(e){$('parent-spotify-result').textContent=e.message}
};
$('parent-spotify-save').onclick=()=>{
 const id=$('parent-profile-select').value;if(!id||parentSpotifyCatalog===null)return;
 const valid=new Set(parentSpotifyCatalog.map(x=>x.id)),spotify_items=[...parentSpotifySelection].filter(x=>valid.has(x));
 const spotify_restricted=$('parent-spotify-restricted').checked;
 if(spotify_restricted&&spotify_items.length>2000){$('parent-spotify-result').textContent=t('parent_spotify_limit','Maximum 2000 selected items');return}
 void loadParentProfiles({action:'spotify_library',id,spotify_restricted,spotify_items:spotify_restricted?spotify_items:[]});
};
async function loadParentProfiles(action){
 if(parentProfileBusy||!authState.protected||!authState.authenticated)return;
 parentProfileBusy=true;const out=$('parent-profile-result');
 try{
  const result=await request('/api/admin/parental/profiles',action?{method:'POST',body:JSON.stringify(action)}:{});
 try{parentProfileNavigation=await request('/api/admin/navigation')}catch{parentProfileNavigation=null}
  if(!authState.protected||!authState.authenticated){syncProfileAccess();return}
  renderParentProfileSettings(result);
  if(action?.action==='create'){$('parent-profile-select').value=action.id;$('parent-profile-new-name').value='';renderParentProfileFields()}
  void loadParentTiles();out.textContent=action?t('parent_profiles_saved','Saved'):'';
  if(action)void loadParentalStatus();
 }catch(e){out.textContent=e.message}
 finally{parentProfileBusy=false}
}
$('parent-profile-select').onchange=()=>{renderParentProfileFields();announceProfile();void loadParentTiles()};
$('parent-profile-day').onchange=renderParentProfileFields;
$('parent-profile-refresh').onclick=()=>loadParentProfiles();
$('parent-profile-activate').onclick=()=>loadParentProfiles({action:'select',id:$('parent-profile-select').value});
$('parent-profile-save').onclick=()=>{const id=$('parent-profile-select').value,name=$('parent-profile-name').value.trim();if(id&&name)void loadParentProfiles({action:'rename',id,name})};
$('parent-profile-create').onclick=async()=>{
 const name=$('parent-profile-new-name').value.trim(),library=$('parent-profile-create-library').value;if(!name)return;
 if(!library){void loadParentProfiles({action:'create',id:newLocalProfileID(),name});return}
 try{
  const id=await globalThis.mupiboxCreateChild(name,library);
  await loadParentProfiles();$('parent-profile-select').value=id;$('parent-profile-new-name').value='';renderParentProfileFields();announceProfile();
 }catch(error){$('parent-profile-result').textContent=error.message}
};
$('parent-profile-export').onclick=async()=>{
 if(parentProfileBusy||!authState.protected||!authState.authenticated)return;
 const id=$('parent-profile-select').value,out=$('parent-profile-result');
 if(!id||id===parentProfileData?.active)return;
 parentProfileBusy=true;
 try{
  const archive=await request('/api/admin/parental/profiles/'+encodeURIComponent(id)+'/archive');
  if(archive.excluded_references>0&&!window.confirm(t('profile_archive_excluded','Some media references cannot be exported. Continue?')+' ('+archive.excluded_references+')'))return;
  const blob=new Blob([JSON.stringify(archive)],{type:'application/json'});
  const objectURL=URL.createObjectURL(blob),link=document.createElement('a');
  link.href=objectURL;link.download='mupibox-profile.json';document.body.append(link);link.click();link.remove();
  setTimeout(()=>URL.revokeObjectURL(objectURL),1000);
  out.textContent=t('profile_archive_exported','Profile exported.');
 }catch(e){out.textContent=e.message}
 finally{parentProfileBusy=false}
};
$('parent-profile-import').onclick=()=>{if(!parentProfileBusy&&authState.protected&&authState.authenticated)$('parent-profile-archive-file').click()};
$('parent-profile-archive-file').onchange=async()=>{
 const file=$('parent-profile-archive-file').files?.[0],out=$('parent-profile-result');
 $('parent-profile-archive-file').value='';
 if(!file||parentProfileBusy||!authState.protected||!authState.authenticated)return;
 parentProfileBusy=true;let restoredID='';
 try{
  if(file.size>16*1024*1024)throw Error(t('profile_archive_too_large','Profile file exceeds 16 MiB.'));
  const archive=JSON.parse(await file.text());
  if(archive?.schema!==1||typeof archive.profile?.name!=='string')throw Error(t('profile_archive_invalid','Invalid profile file.'));
  if(archive.excluded_references>0&&!window.confirm(t('profile_archive_excluded','Some media references cannot be exported. Continue?')+' ('+archive.excluded_references+')'))return;
  const name=window.prompt(t('profile_archive_new_name','Name of the new profile'),archive.profile.name);
  if(name===null||!name.trim())return;
  let pin='';
  if(archive.pin_required){
   pin=window.prompt(t('profile_archive_new_pin','Set a new four-digit PIN for this profile.'));
   if(pin===null)return;
   if(!/^\d{4}$/.test(pin))throw Error(t('profile_archive_new_pin','Set a new four-digit PIN for this profile.'));
  }
  const usesSpotify=[...(archive.data?.progress||[]),...(archive.data?.history||[])].some(x=>x.provider==='spotify');
  const mapSpotify=usesSpotify&&window.confirm(t('profile_archive_spotify','Map the archived Spotify positions to the currently connected account?'));
  if(usesSpotify&&!mapSpotify)return;
  const id=newLocalProfileID();
  await request('/api/admin/parental/profiles/restore',{method:'POST',body:JSON.stringify({id,name:name.trim(),pin,map_spotify:mapSpotify,archive})});
  restoredID=id;
 }catch(e){out.textContent=e.message}
 finally{parentProfileBusy=false}
 if(restoredID){
  await loadParentProfiles();
  $('parent-profile-select').value=restoredID;renderParentProfileFields();void loadParentTiles();
  out.textContent=t('profile_archive_restored','Profile restored. Check media access and settings before activating it.');
 }
};
$('parent-profile-delete').onclick=()=>{const id=$('parent-profile-select').value;if(id&&window.confirm(t('children_delete_confirm','Dieses Kind entfernen? Es bleibt 30 Tage im Papierkorb.')))void loadParentProfiles({action:'delete',id})};
for(const [kind,game] of [['listen',false],['game',true]])$('parent-profile-limit-'+kind).onclick=()=>{const id=$('parent-profile-select').value;if(!id)return;const value=$('parent-profile-'+kind).value;const minutes=Number(value);if(value===''||!Number.isInteger(minutes)||minutes<0||minutes>1440)return;void loadParentProfiles({action:'limit',id,weekday:$('parent-profile-day').value,minutes,game})};
let parentTileRequest=0,parentTileRules=[],parentTileBusy=false;
function renderParentTileSelection(){
 const id=$('parent-tile-select').value,rule=parentTileRules.find(r=>r.id===id);
 $('parent-tile-limit').value=rule?.limit_minutes??0;
 $('parent-tile-save').disabled=parentTileBusy||!id;
 $('parent-tile-extend').disabled=parentTileBusy||!rule;
 $('parent-tile-free').disabled=parentTileBusy||!rule;
}
async function loadParentTiles(){
 if(!authState.protected||!authState.authenticated)return;
 const generation=++parentTileRequest,profile=$('parent-profile-select').value||'box',select=$('parent-tile-select'),out=$('parent-tile-result');
 const previous=select.value;select.replaceChildren();parentTileRules=[];renderParentTileSelection();$('parent-tile-rules').replaceChildren();out.textContent='';
 try{
  const data=await request('/api/admin/parental/tiles?profile='+encodeURIComponent(profile));
  if(generation!==parentTileRequest||profile!==($('parent-profile-select').value||'box'))return;
  parentTileRules=data.rules||[];const items=new Map((data.choices||[]).map(r=>[r.id,r]));
  for(const rule of parentTileRules)items.set(rule.id,rule);
  for(const item of [...items.values()].sort((a,b)=>a.title.localeCompare(b.title,locale))){const option=document.createElement('option');option.value=item.id;option.textContent=item.title+' ('+item.kind+')';select.append(option)}
  if(items.has(previous))select.value=previous;
  for(const rule of parentTileRules){const line=document.createElement('p');line.textContent=rule.title+': '+Math.floor(rule.used_seconds_today/60)+' / '+(rule.limit_minutes+rule.extension_minutes)+' min'+(rule.free_today?' · '+t('parent_tiles_free','Free today'):rule.locked?' · '+t('parent_tiles_locked','Locked'):'')+' · '+rule.id;$('parent-tile-rules').append(line)}
  renderParentTileSelection();
 }catch(e){if(generation===parentTileRequest)out.textContent=e.message}
}
async function saveParentTile(action){
 if(parentTileBusy||!authState.protected||!authState.authenticated)return;
 const id=$('parent-tile-select').value,profile=$('parent-profile-select').value||'box',raw=$('parent-tile-limit').value,minutes=action==='extend'?10:Number(raw);
 if(!id||(action==='limit'&&(raw===''||!Number.isInteger(minutes)||minutes<0||minutes>1440)))return;
 if(action==='free'&&!window.confirm(t('parent_tiles_free','Free today')))return;
 parentTileBusy=true;renderParentTileSelection();
 try{await request('/api/admin/parental/tiles',{method:'POST',body:JSON.stringify({id,profile,action,minutes})});await loadParentTiles();void loadParentalStatus()}
 catch(e){$('parent-tile-result').textContent=e.message}
 finally{parentTileBusy=false;renderParentTileSelection()}
}
$('parent-tile-select').onchange=renderParentTileSelection;
$('parent-tile-save').onclick=()=>saveParentTile('limit');
$('parent-tile-extend').onclick=()=>saveParentTile('extend');
$('parent-tile-free').onclick=()=>saveParentTile('free');
$('parent-tile-refresh').onclick=loadParentTiles;
async function saveParentPhoto(action){
 if(parentProfileBusy||!authState.protected||!authState.authenticated)return;
 parentProfileBusy=true;const out=$('parent-profile-result');
 try{
  await request('/api/admin/parental/photos',{method:'POST',body:JSON.stringify({...action,id:$('parent-profile-select').value||'box'})});
  renderParentProfileSettings(await request('/api/admin/parental/profiles'));
  out.textContent=t('parent_profiles_saved','Saved');void loadParentalStatus()
 }catch(e){out.textContent=e.message}
 finally{parentProfileBusy=false}
}
$('parent-photo-mode-save').onclick=()=>saveParentPhoto({action:'mode',independent:$('parent-profile-photo-mode').value==='independent',shared:$('parent-profile-photo-mode').value==='shared'});
$('parent-photo-limit-save').onclick=()=>{const raw=$('parent-profile-photo-limit').value,n=Number(raw);if(raw!==''&&Number.isInteger(n)&&n>=0&&n<=1440)void saveParentPhoto({action:'limit',weekday:$('parent-profile-day').value,minutes:n})};
$('parent-photo-extend').onclick=()=>saveParentPhoto({action:'extend',minutes:10});
$('parent-photo-free').onclick=()=>{if(window.confirm(t('parent_photos_free','Photo time free today')))void saveParentPhoto({action:'free'})};
$('parent-photo-reset').onclick=()=>{if(window.confirm(t('parent_photos_reset','Reset photo time today')))void saveParentPhoto({action:'reset'})};
async function loadTouchSleepSettings(saved=false){
 if(!authState.protected||!authState.authenticated)return;
 // A status refresh must not overwrite what was changed but not saved yet.
 if(!saved&&typeof adminDirtyScopes!=='undefined'&&adminDirtyScopes.has('own:touch-sleep-save'))return;
 try {
  const state=await request('/api/admin/parental/touch-sleep');
  $('touch-sleep-enabled').checked=!!state.enabled;
  $('touch-sleep-default-action').value=state.default_action||'stop';
  $('touch-sleep-remember').checked=!!state.remember_action;
  $('touch-sleep-fade').checked=state.fade_out!==false;
  // Offer only what this box can do. A saved default stays visible.
  const possible=state.actions||['stop'];
  for(const option of $('parental-sleep-action').options)option.disabled=option.hidden=!possible.includes(option.value);
  for(const option of $('touch-sleep-default-action').options)option.disabled=option.hidden=!possible.includes(option.value)&&option.value!==state.default_action;
  if($('parental-sleep-action').selectedOptions[0]?.disabled)$('parental-sleep-action').value='stop';
  $('touch-sleep-status').textContent=state.pin_required?t('touch_sleep_pin_on','PIN active'):t('touch_sleep_pin_off','No PIN configured');
 } catch(error) { $('touch-sleep-status').textContent=error.message }
}
async function saveTouchSleepSettings(){
 const input=$('touch-sleep-pin'),clear=$('touch-sleep-clear');
 const data={enabled:$('touch-sleep-enabled').checked,default_action:$('touch-sleep-default-action').value,remember_action:$('touch-sleep-remember').checked,fade_out:$('touch-sleep-fade').checked};
 if(clear.checked)data.pin='';else if(input.value)data.pin=input.value;
 try{await request('/api/admin/parental/touch-sleep',{method:'POST',body:JSON.stringify(data)});input.value='';clear.checked=false;await loadTouchSleepSettings(true);adminOwnSaved('touch-sleep-save');return true}
 catch(error){$('touch-sleep-status').textContent=error.message;return false}
}
$('touch-sleep-save').addEventListener('click',()=>void saveTouchSleepSettings());
async function loadParentalStatus(){
 void loadTouchSleepSettings();
 void window.loadAlarms?.();
 try{
  let state=await request('/api/parental-control');renderParentalStatus(state);
  if(authState.protected&&authState.authenticated){try{state=await request('/api/parental-control/parent');renderParentalStatus(state);renderParentalHistory(state)}catch{}}
 }
 catch(error){const root=$('parental-live-status');if(root)root.replaceChildren(statusItem(t('parental_status_state','Status'),t('error','Fehler')))}
}
function renderHomeAssistantDiscoveryStatus(state){
 const root=$('ha-discovery-status'),error=$('ha-discovery-error');if(!root||!error)return;
 const active=!!state?.active,enabled=!!state?.enabled;
 const stateText=active?t('ha_discovery_active','Aktiv und im Netzwerk sichtbar'):enabled?t('ha_discovery_inactive','Aktiviert, aber derzeit nicht veröffentlicht'):t('ha_discovery_disabled','Deaktiviert');
 root.replaceChildren(
  statusItem(t('ha_discovery_state','Discovery-Status'),stateText),
  statusItem(t('ha_discovery_service','mDNS-Service'),state?.service||'_mupibox._tcp.local.'),
  statusItem(t('ha_discovery_instance','Anzeigename'),state?.instance||'—'),
  statusItem(t('ha_discovery_port','API-Port'),state?.port||'—'),
  statusItem(t('ha_discovery_box_id','Box-ID'),state?.box_id||'—'),
  statusItem(t('ha_discovery_api_version','API-Version'),state?.api_version||'—')
 );
 error.hidden=!state?.last_error;
 error.textContent=state?.last_error||'';
}
async function loadHomeAssistantDiscoveryStatus(){
 try{renderHomeAssistantDiscoveryStatus(await request('/api/admin/smart-home'))}
 catch(error){const root=$('ha-discovery-status');if(root)root.replaceChildren(statusItem(t('ha_discovery_state','Discovery-Status'),t('ha_discovery_unavailable','Nicht verfügbar')));const warning=$('ha-discovery-error');if(warning){warning.hidden=false;warning.textContent=error.message}}
}
async function loadFanPWMStatus(){
 const text=$('fan-pwm-status'),button=$('fan-pwm-activate'),disable=$('fan-pwm-deactivate'),reboot=$('fan-pwm-reboot');
 if(!text||!button||!reboot)return;
 try {
  const data=await request('/api/admin/fan/pwm');
  const pin=Number(data.fan_pin||0),led=Number(data.led_pin||0);
  const pins=led?('GPIO'+pin+' / LED GPIO'+led):('GPIO'+pin);
  text.textContent=!data.configured&&data.active?t('fan_pwm_remove_pending','Hardware-PWM wird nach dem Neustart deaktiviert.')+' · '+pins
   :!data.supported?t('fan_pwm_unsupported','Hardware-PWM wird auf diesem Board nicht automatisch eingerichtet.')
   :data.active?t('fan_pwm_active','Hardware-PWM aktiv')+' · '+pins
   :data.reboot_required?t('fan_pwm_pending','PWM-Overlay konfiguriert, aber noch nicht aktiv.')+' · '+pins
   :data.configured?t('fan_pwm_configured','PWM-Overlay vorhanden; PWM-Kanal noch nicht verfügbar.')+' · '+pins
   :data.reason?data.reason
   :t('fan_pwm_software','Software-PWM aktiv; Hardware-Overlay fehlt.')+' · '+pins;
  button.hidden=!data.can_enable;
  button.disabled=!data.can_enable;
  disable.hidden=!data.can_disable;
  disable.disabled=!data.can_disable;
  reboot.textContent=(!data.configured&&data.active)
    ?t('fan_pwm_reboot_disable','Neustart erforderlich: Bis dahin bleibt Hardware-PWM aktiv. Danach wird Software-PWM verwendet.')
    :t('fan_pwm_reboot','Neustart erforderlich: Danach wird die geänderte PWM-Konfiguration aktiv.');
  reboot.hidden=!data.reboot_required;
 } catch(error){
  text.textContent=error.message||String(error);
  button.hidden=true;disable.hidden=true;reboot.hidden=true
 }
}
async function activateFanPWM(){
 const button=$('fan-pwm-activate');
 if(!window.confirm(t('fan_pwm_confirm','Hardware-PWM für GPIO12/13 in config.txt einrichten? Dafür ist anschließend ein Neustart erforderlich.')))return;
 button.disabled=true;
 try{
  const result=await request('/api/admin/fan/pwm',{method:'POST',body:'{}'});
  await loadFanPWMStatus();
  if(result.reboot_required)message(t('fan_pwm_saved','Hardware-PWM ist für den nächsten Neustart vorbereitet. Bis dahin läuft Software-PWM weiter.'));
  else message(t('fan_pwm_already','PWM-Overlay ist bereits korrekt eingerichtet.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
async function deactivateFanPWM(){
 const button=$('fan-pwm-deactivate');
 if(!window.confirm(t('fan_pwm_disable_confirm','Den von MuPiBox eingerichteten Hardware-PWM-Eintrag entfernen? GPIO12/13 werden erst nach einem Neustart auf Software-PWM zurückgestellt.')))return;
 button.disabled=true;
 try{
  const result=await request('/api/admin/fan/pwm',{method:'DELETE'});
  await loadFanPWMStatus();
  message(result.reboot_required
    ?t('fan_pwm_disabled_pending','Hardware-PWM für den nächsten Neustart deaktiviert. Die aktuellen Ausgänge laufen bis zum Neustart weiter.')
    :t('fan_pwm_disabled','Hardware-PWM-Eintrag wurde entfernt.'));
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
$('fan-pwm-deactivate').onclick=deactivateFanPWM;
$('fan-pwm-activate').onclick=activateFanPWM;
async function loadFanStatus(){
 void loadFanPWMStatus();
 const cpu=$('fan-cpu-temperature'),hat=$('fan-hat-temperature'),duty=$('fan-duty'),error=$('fan-error');
 if(!cpu||!hat||!duty||!error)return;
 try{
  const state=await request('/api/admin/fan/status');
  if(!state.running){
   cpu.textContent='—';hat.textContent='—';
   duty.textContent=t('fan_status_off','Nicht aktiv');
   error.hidden=true;
   return
  }
  const cpuValue=Number(state.cpu_temperature_c),hatValue=Number(state.hat_temperature_c);
  cpu.textContent=Number.isFinite(cpuValue)?cpuValue.toFixed(1)+' °C':'—';
  hat.textContent=state.hat_temperature_c!==undefined&&Number.isFinite(hatValue)?hatValue.toFixed(1)+' °C':'—';
  duty.textContent=Number(state.duty_percent||0)+' %';
  error.textContent=state.last_error||'';
  error.hidden=!state.last_error
 }catch(fetchError){
  cpu.textContent='—';hat.textContent='—';duty.textContent='—';
  error.textContent=fetchError.message||String(fetchError);
  error.hidden=false
 }
}

const MUPIHAT_INPUT_LIMITS=[{ma:1790,key:'safe',label:'Safe'},{ma:2200,key:'medium',label:'Medium'},{ma:2700,key:'high',label:'High'}];
function fillInputLimitSelect(){
 const select=field('mupihat_current');
 select.replaceChildren(...MUPIHAT_INPUT_LIMITS.map(item=>new Option(t('mupihat_limit_'+item.key,item.label)+' · '+item.ma+' mA',String(item.ma))))
}
function updateInputLimitHint(){
 const item=MUPIHAT_INPUT_LIMITS.find(entry=>entry.ma===Number(field('mupihat_current').value));
 const hint=$('mupihat-input-limit-profile-hint');
 if(hint)hint.textContent=item?t('mupihat_limit_'+item.key+'_hint',''):'';
 const note=$('mupihat-input-limit-usbc');
 if(note)note.hidden=field('mupihat_battery').value!=='USB-C mode (no battery)'
}
function renderInputLimitStatus(status){
 const grid=$('mupihat-input-limit-status'),error=$('mupihat-input-limit-error');
 if(!grid)return;
 if(!status||status.enabled===false||!status.hardware_available){grid.replaceChildren();if(error)error.hidden=true;return}
 const ma=value=>value!==undefined&&value!==null?value+' mA':'—';
 const target=status.input_current_target_ma||0;
 const readback=status.input_current_limit_ma;
 const match=target>0&&readback===target;
 const signed=value=>value===undefined||value===null?'—':(value>0?'+':'')+value+' mA';
 grid.replaceChildren(
  statusItem(t('mupihat_limit_configured','Konfiguriertes Eingangsstromlimit'),target>0?ma(target):t('mupihat_limit_not_applied','Nicht angewendet')),
  statusItem(t('mupihat_limit_readback','Vom BQ25792 gelesen (IINDPM)'),ma(readback)+(target>0?(match?' ✓':' ⚠'):'')),
  statusItem(t('mupihat_limit_regulating','Limit erreicht (Regelung aktiv)'),status.input_current_regulating?t('yes','Ja'):t('no','Nein')),
  statusItem(t('mupihat_input_current','Eingangsstrom'),ma(status.input_current_ma)),
  statusItem(t('mupihat_input_voltage','Eingangsspannung'),status.input_voltage_mv?(status.input_voltage_mv/1000).toFixed(2)+' V':'—'),
  statusItem(t('mupihat_battery_current','Lade-/Entladestrom'),signed(status.battery_current_ma)),
  statusItem(t('mupihat_ichg','Ladestromlimit (ICHG)'),ma(status.charge_current_limit_ma))
 );
 if(error){
  error.hidden=!status.input_current_limit_error;
  error.textContent=status.input_current_limit_error?t('mupihat_limit_error','Limit konnte nicht gesetzt werden')+': '+status.input_current_limit_error:''
 }
}
function fillBatteryProfile(){
 const selected=field('mupihat_battery').value;
 const profile=settings?.mupihat?.battery_profiles?.find(item=>item.name===selected);
 if(profile){field('battery_v100').value=profile.v_100;field('battery_v75').value=profile.v_75;field('battery_v50').value=profile.v_50;field('battery_v25').value=profile.v_25;field('battery_v0').value=profile.v_0;field('battery_warning').value=profile.warning;field('battery_shutdown').value=profile.shutdown}
 const noBattery=selected==='USB-C mode (no battery)';
 const custom=selected==='Custom';
 $('mupihat-battery-thresholds').hidden=!custom;
 $('mupihat-no-battery-hint').hidden=!noBattery;
 $('mupihat-predefined-battery-hint').hidden=noBattery||custom;
 $('mupihat-battery-alerts').hidden=noBattery;
 updateInputLimitHint()
}
function toggleMuPiHATUI(){
 const enabled=field('mupihat_enabled').checked;
 $('mupihat-settings').hidden=!enabled;
 toggleOnOffShimUI();
 if(enabled&&document.querySelector('[data-admin-view="hardware"]')&&!document.querySelector('[data-admin-view="hardware"]').hidden)startMuPiHATPolling();
 else stopMuPiHATPolling()
}
function setBatteryIconStyle(style){
 const wanted=['modern','round','retro'].includes(style)?style:'modern';
 document.querySelectorAll('input[name="battery_icon_style"]').forEach(input=>{input.checked=input.value===wanted})
}
function readBatteryIconStyle(){
 return document.querySelector('input[name="battery_icon_style"]:checked')?.value||'modern'
}
function readBatteryProfiles(){const profiles=[...(settings?.mupihat?.battery_profiles||[])];const selected=field('mupihat_battery').value;if(selected!=='Custom')return profiles;const index=profiles.findIndex(item=>item.name===selected);const updated={name:selected,v_100:Number(field('battery_v100').value),v_75:Number(field('battery_v75').value),v_50:Number(field('battery_v50').value),v_25:Number(field('battery_v25').value),v_0:Number(field('battery_v0').value),warning:Number(field('battery_warning').value),shutdown:Number(field('battery_shutdown').value)};if(index>=0)profiles[index]=updated;else profiles.push(updated);return profiles}
function toggleSamba(){const enabled=field('samba_enabled').checked;const guest=field('samba_mode').value==='guest';field('samba_mode').disabled=!enabled;field('samba_share_name').disabled=!enabled;field('samba_workgroup').disabled=!enabled;field('samba_password').disabled=!enabled||guest;if($('samba-guest-warning'))$('samba-guest-warning').hidden=!enabled||!guest}
function renderSambaStatus(){if(!$('samba-state'))return;const state=sambaStatus||{};let text=!state.installed?t('samba_not_installed','Samba ist noch nicht installiert. Bitte den DietPi-Installer erneut ausführen.'):state.active?t('samba_active','Freigabe ist aktiv.'):t('samba_inactive','Freigabe ist deaktiviert und startet nicht mit dem System.');if(state.active){text+=' · '+(state.discovery_active?t('samba_discovery_active','Windows-Netzwerkerkennung aktiv.'):state.discovery_installed?t('samba_discovery_inactive','Windows-Netzwerkerkennung ist installiert, aber nicht aktiv.'):t('samba_discovery_missing','Windows-Netzwerkerkennung fehlt; MuPiBox erscheint eventuell nicht automatisch unter Netzwerk.'))}$('samba-state').textContent=text;const row=$('samba-unc-row'),link=$('samba-unc-link');if(row&&link){const visible=!!(state.active&&state.unc_path);row.hidden=!visible;if(visible){link.textContent=state.unc_path;link.href=state.file_url||'#';link.title=state.unc_path}}}
async function copySambaUNC(){
 const path=sambaStatus?.unc_path||'';
 if(!path)return;
 try{
  if(navigator.clipboard&&window.isSecureContext)await navigator.clipboard.writeText(path);
  else{
   const area=document.createElement('textarea');area.value=path;area.style.position='fixed';area.style.opacity='0';document.body.append(area);area.select();
   if(!document.execCommand('copy'))throw new Error('copy failed');
   area.remove()
  }
  message(t('samba_unc_copied','UNC-Pfad kopiert.'))
 }catch(error){message(t('samba_unc_copy_failed','UNC-Pfad konnte nicht automatisch kopiert werden.'),true)}
}
$('copy-samba-unc').onclick=copySambaUNC;
function splashSource(display){const mode=display?.splash_mode||'theme';return mode==='theme'&&display?.splash_random?'random':mode}
function toggleSplashSourceUI(){
 const mode=field('splash_mode')?.value||'theme';
 const custom=$('splash-custom-controls'),designer=$('splash-designer'),divider=$('splash-designer-divider');
 if(custom)custom.hidden=mode!=='custom';
 if(designer)designer.hidden=mode!=='designer';
 if(divider)divider.hidden=mode!=='designer'
}
function renderSplashStatus(){
 if(!splashStatus)return;
 const preview=$('splash-preview');
 if(preview)preview.src=(splashStatus.preview_url||'/api/admin/splash/image')+'?t='+Date.now();
 if($('splash-status')){
  let source=t('splash_effective_theme','Aktiv: Theme-Splash');
  if(splashStatus.effective==='custom')source=t('splash_effective_custom','Aktiv: eigenes Bild');
  else if(splashStatus.effective==='random')source=t('splash_effective_random','Aktiv: bei jedem Start ein anderes Bild. Hier siehst du das nächste.');
  else if(splashStatus.effective==='designer')source=t('splash_effective_designer','Aktiv: gestalteter Splash');
  $('splash-status').textContent=source;
 }
 if($('splash-remove'))$('splash-remove').hidden=!splashStatus.custom_exists;
 toggleSplashSourceUI()
}
async function loadSplashStatus(){
 try{splashStatus=await request('/api/admin/splash');renderSplashStatus()}
 catch(error){message(error.message,true)}
}
async function uploadSplash(){
 const file=$('splash-file').files?.[0];
 if(!file){message(t('splash_select_file','Bitte zuerst ein JPEG- oder PNG-Bild auswählen.'),true);return}
 const button=$('splash-upload');button.disabled=true;
 try{
  const form=new FormData();form.append('splash',file);
  splashStatus=await request('/api/admin/splash/custom',{method:'POST',body:form});
  settings.display.splash_mode='custom';settings.display.splash_random=false;field('splash_mode').value='custom';$('splash-file').value='';
  toggleSplashSourceUI();renderSplashStatus();message(t('splash_uploaded','Splashscreen gespeichert.'))
 }catch(error){message(imageUploadErrorMessage(error),true)}
 finally{button.disabled=false}
}
async function removeSplash(){
 const button=$('splash-remove');button.disabled=true;
 try{
  splashStatus=await request('/api/admin/splash/custom',{method:'DELETE'});
  settings.display.splash_mode='theme';settings.display.splash_random=false;field('splash_mode').value='theme';
  toggleSplashSourceUI();renderSplashStatus();message(t('splash_removed','Eigenes Splash-Bild entfernt.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
$('splash-upload').onclick=()=>queueSettingsMutation(uploadSplash);
$('splash-remove').onclick=()=>queueSettingsMutation(removeSplash);

function appBackgroundApplyPayload(payload){
 appBackgroundMeta={
  backgrounds:payload?.backgrounds||[],
  customExists:!!payload?.custom_exists,
  customURL:payload?.custom_url||'/api/background/custom',
  previewNonce:Date.now()
 }
}
function renderAppBackgroundGallery(){
 const root=$('app-background-grid');
 if(!root)return;
 root.replaceChildren();
 const selected=field('app_background_id')?.value||'';
 (appBackgroundMeta.backgrounds||[]).forEach(item=>{
  const button=document.createElement('button');button.type='button';button.className='splash-template-choice app-background-choice';
  button.setAttribute('aria-pressed',item.id===selected?'true':'false');
  const image=document.createElement('img');image.src=item.url;image.alt='';image.loading='lazy';
  const caption=document.createElement('span');caption.textContent=item.name||item.id;
  button.append(image,caption);
  button.addEventListener('click',()=>{
   field('app_background_source').value='library';
   field('app_background_id').value=item.id;
   toggleAppBackgroundUI();
   renderAppBackgroundGallery()
  });
  root.append(button)
 })
}
function renderAppBackgroundCustom(){
 const status=$('app-background-custom-status'),remove=$('app-background-remove');
 if(status)status.textContent=appBackgroundMeta.customExists?t('app_background_custom_ready','Eigenes Hintergrundbild ist gespeichert.'):t('app_background_custom_missing','Noch kein eigenes Hintergrundbild hochgeladen.');
 if(remove)remove.hidden=!appBackgroundMeta.customExists
}
function appBackgroundSelectedURL(){
 const source=field('app_background_source')?.value||'theme';
 if(source==='library'){
  const id=field('app_background_id')?.value||'';
  return appBackgroundMeta.backgrounds.find(item=>item.id===id)?.url||''
 }
 if(source==='custom'&&appBackgroundMeta.customExists)return appBackgroundMeta.customURL+'?t='+(appBackgroundMeta.previewNonce||0);
 return ''
}
function renderAppBackgroundPreview(){
 const source=field('app_background_source')?.value||'theme';
 const wrap=$('app-background-preview-wrap'),themeNote=$('app-background-theme-note'),image=$('app-background-live-image'),overlay=$('app-background-live-adjust');
 if(themeNote)themeNote.hidden=source!=='theme';
 if(wrap)wrap.hidden=source==='theme';
 if(source==='theme')return;
 const url=appBackgroundSelectedURL();
 if(image){
  image.hidden=!url;
  if(url&&image.src!==new URL(url,location.href).href)image.src=url
 }
 const value=Math.max(-80,Math.min(80,Number(field('app_background_adjustment')?.value||0)));
 if(overlay){
  const alpha=Math.abs(value)/100;
  overlay.style.background=value<0?'rgba(0,0,0,'+alpha+')':value>0?'rgba(255,255,255,'+alpha+')':'transparent'
 }
 const label=$('app-background-adjustment-value');
 if(label){
  if(value===0)label.textContent=t('app_background_adjustment_neutral','Neutral');
  else if(value<0)label.textContent=t('app_background_adjustment_darker','{n} % dunkler').replace('{n}',Math.abs(value));
  else label.textContent=t('app_background_adjustment_brighter','{n} % heller').replace('{n}',value)
 }
}
function toggleAppBackgroundUI(){
 const source=field('app_background_source')?.value||'theme';
 const library=$('app-background-library-wrap'),custom=$('app-background-custom-wrap');
 if(library)library.hidden=source!=='library';
 if(custom)custom.hidden=source!=='custom';
 if(source==='library'&&!field('app_background_id').value&&appBackgroundMeta.backgrounds.length){
  field('app_background_id').value=appBackgroundMeta.backgrounds[0].id
 }
 renderAppBackgroundGallery();
 renderAppBackgroundCustom();
 renderAppBackgroundPreview()
}
async function loadAppBackgrounds(){
 try{
  const payload=await request('/api/admin/backgrounds');
  appBackgroundApplyPayload(payload);
  toggleAppBackgroundUI()
 }catch(error){message(error.message,true)}
}
async function uploadAppBackground(){
 const file=$('app-background-file')?.files?.[0];
 if(!file){message(t('app_background_select_file','Bitte zuerst ein JPEG- oder PNG-Bild auswählen.'),true);return}
 const button=$('app-background-upload');button.disabled=true;
 try{
  const form=new FormData();form.append('background',file);
  const payload=await request('/api/admin/background/custom',{method:'POST',body:form});
  appBackgroundApplyPayload(payload);
  field('app_background_source').value='custom';
  field('app_background_id').value='';
  field('app_background_adjustment').value='0';
  $('app-background-file').value='';
  toggleAppBackgroundUI();
  await persistSettingsScope('app-background',null,false);
  message(t('app_background_uploaded','Eigenes Hintergrundbild hochgeladen und aktiviert.'))
 }catch(error){message(imageUploadErrorMessage(error),true)}
 finally{button.disabled=false}
}
async function removeAppBackground(){
 const button=$('app-background-remove');button.disabled=true;
 try{
  const payload=await request('/api/admin/background/custom',{method:'DELETE'});
  appBackgroundApplyPayload(payload);
  if(field('app_background_source').value==='custom'){
   field('app_background_source').value='theme';
   field('app_background_id').value='';
   field('app_background_adjustment').value='0';
   await persistSettingsScope('app-background',null,false)
  }
  toggleAppBackgroundUI();
  message(t('app_background_removed','Eigenes Hintergrundbild entfernt.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
async function resetAppBackground(){
 const button=$('app-background-reset');button.disabled=true;
 try{
  field('app_background_source').value='theme';
  field('app_background_id').value='';
  field('app_background_adjustment').value='0';
  toggleAppBackgroundUI();
  await persistSettingsScope('app-background',null,false);
  message(t('app_background_reset_done','Anwendungshintergrund auf Standard zurückgesetzt.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
$('app-background-upload')?.addEventListener('click',uploadAppBackground);
$('app-background-remove')?.addEventListener('click',removeAppBackground);
$('app-background-reset')?.addEventListener('click',resetAppBackground);

function splashDesignerTemplateLabel(id){
 const option=Array.from(field('theme')?.options||[]).find(item=>item.value===id);
 return option?.textContent||id
}
function splashDesignerFont(id){return splashDesignerMeta.fonts.find(font=>font.id===id)||{id:'comic-neue',family:'Comic Neue',url:''}}
function splashDesignerCurrentTheme(){return field('theme')?.value||splashDesignerMeta.currentTheme||'modern-dark'}
function splashDesignerTemplateURL(id){const lookup=id==='custom'?'modern-dark':id;return splashDesignerMeta.templates.find(item=>item.id===lookup)?.url||''}
function splashDesignerBackgroundURL(){
 const background=splashDesignerState?.background||{};
 if(background.source==='upload'&&splashDesignerMeta.backgroundExists)return splashDesignerMeta.backgroundURL+'?t='+Date.now();
 if(background.source==='template')return splashDesignerTemplateURL(background.template_id);
 return splashDesignerTemplateURL(splashDesignerCurrentTheme())
}
async function loadSplashDesignerFonts(){
 if(!window.FontFace||!document.fonts)return;
 await Promise.allSettled(splashDesignerMeta.fonts.map(async font=>{
  if(!font.url)return;
  const face=new FontFace(font.family,'url("'+font.url+'")');
  const loaded=await face.load();
  document.fonts.add(loaded)
 }))
}
function splashDesignerApplyPayload(payload){
 splashDesignerState=payload?.config||null;
 splashDesignerMeta={
  templates:payload?.templates||[],
  fonts:payload?.fonts||[],
  currentTheme:payload?.current_theme||'modern-dark',
  backgroundURL:payload?.background_url||'/api/admin/splash/designer/background',
  backgroundExists:!!payload?.background_exists
 }
}
function splashDesignerImage(url){
 return new Promise((resolve,reject)=>{
  if(!url){reject(new Error('missing background'));return}
  const img=new Image();
  img.onload=()=>resolve(img);
  img.onerror=()=>reject(new Error('background image could not be loaded'));
  img.src=url
 })
}
async function refreshSplashDesignerBackground(){
 const token=Date.now()+Math.random();
 refreshSplashDesignerBackground.token=token;
 try{
  const image=await splashDesignerImage(splashDesignerBackgroundURL());
  if(refreshSplashDesignerBackground.token!==token)return;
  splashDesignerBackgroundImage=image
 }catch(error){
  if(refreshSplashDesignerBackground.token!==token)return;
  splashDesignerBackgroundImage=null
 }
 renderSplashDesignerCanvas()
}
function splashDesignerDrawCover(ctx,img){
 const iw=img.naturalWidth||img.width,ih=img.naturalHeight||img.height;
 if(!iw||!ih)return;
 const scale=Math.max(SPLASH_DESIGN_WIDTH/iw,SPLASH_DESIGN_HEIGHT/ih);
 const w=iw*scale,h=ih*scale;
 ctx.drawImage(img,(SPLASH_DESIGN_WIDTH-w)/2,(SPLASH_DESIGN_HEIGHT-h)/2,w,h)
}
function splashDesignerTextMetrics(ctx,text){
 const lines=String(text.text||'').split(/\r?\n/).slice(0,3);
 const lineHeight=Math.round(text.size*1.16);
 let width=0;
 lines.forEach(line=>{width=Math.max(width,ctx.measureText(line||' ').width)});
 const height=Math.max(lineHeight,lines.length*lineHeight);
 let left=text.x;
 if(text.align==='center')left=text.x-width/2;
 else if(text.align==='right')left=text.x-width;
 return {lines,lineHeight,width,height,left,top:text.y-height/2}
}
function splashDesignerSetFont(ctx,text){
 const meta=splashDesignerFont(text.font);
 const style=text.italic?'italic ':'';
 const weight=text.bold?'700 ':'400 ';
 ctx.font=style+weight+text.size+'px "'+meta.family+'", sans-serif';
 ctx.textAlign=text.align||'center';
 ctx.textBaseline='middle'
}
function renderSplashDesignerCanvas(showSelection=true){
 const canvas=$('splash-designer-canvas');
 if(!canvas||!splashDesignerState)return;
 const ctx=canvas.getContext('2d');
 ctx.clearRect(0,0,SPLASH_DESIGN_WIDTH,SPLASH_DESIGN_HEIGHT);
 if(splashDesignerBackgroundImage)splashDesignerDrawCover(ctx,splashDesignerBackgroundImage);
 else{
  const gradient=ctx.createLinearGradient(0,0,SPLASH_DESIGN_WIDTH,SPLASH_DESIGN_HEIGHT);
  gradient.addColorStop(0,'#07111d');gradient.addColorStop(1,'#18273b');
  ctx.fillStyle=gradient;ctx.fillRect(0,0,SPLASH_DESIGN_WIDTH,SPLASH_DESIGN_HEIGHT)
 }
 splashDesignerHitBoxes=[];
 (splashDesignerState.texts||[]).forEach((text,index)=>{
  if(!text.enabled||!String(text.text||'').trim())return;
  ctx.save();
  splashDesignerSetFont(ctx,text);
  const metrics=splashDesignerTextMetrics(ctx,text);
  const firstY=text.y-((metrics.lines.length-1)*metrics.lineHeight)/2;
  if(text.shadow){
   ctx.shadowColor='rgba(0,0,0,.78)';ctx.shadowBlur=Math.max(4,text.size*.16);ctx.shadowOffsetX=2;ctx.shadowOffsetY=3
  }
  metrics.lines.forEach((line,lineIndex)=>{
   const y=firstY+lineIndex*metrics.lineHeight;
   if(text.outline){
    ctx.save();ctx.shadowColor='transparent';ctx.lineJoin='round';ctx.miterLimit=2;ctx.lineWidth=Math.max(2.5,text.size*.09);ctx.strokeStyle='rgba(0,0,0,.88)';ctx.strokeText(line,text.x,y);ctx.restore()
   }
   ctx.fillStyle=text.color||'#ffffff';ctx.fillText(line,text.x,y)
  });
  ctx.restore();
  const box={index,left:metrics.left-10,top:metrics.top-8,width:metrics.width+20,height:metrics.height+16};
  splashDesignerHitBoxes.push(box);
  if(showSelection&&index===splashDesignerSelected){
   ctx.save();ctx.strokeStyle='rgba(255,255,255,.88)';ctx.lineWidth=1.5;ctx.setLineDash([7,5]);ctx.strokeRect(box.left,box.top,box.width,box.height);ctx.restore()
  }
 })
}
function splashDesignerCanvasPoint(event){
 const canvas=$('splash-designer-canvas'),rect=canvas.getBoundingClientRect();
 return {x:(event.clientX-rect.left)*SPLASH_DESIGN_WIDTH/rect.width,y:(event.clientY-rect.top)*SPLASH_DESIGN_HEIGHT/rect.height}
}
function splashDesignerSelect(index){
 splashDesignerSelected=index;
 document.querySelectorAll('.splash-text-card').forEach((card,i)=>card.classList.toggle('is-selected',i===index));
 renderSplashDesignerCanvas()
}
function splashDesignerUpdatePositionInputs(index){
 const text=splashDesignerState?.texts?.[index];
 const card=document.querySelector('.splash-text-card[data-index="'+index+'"]');
 if(!text||!card)return;
 const x=card.querySelector('[data-role="x"]'),y=card.querySelector('[data-role="y"]');
 if(x)x.value=Math.round(text.x);if(y)y.value=Math.round(text.y)
}
function splashDesignerPointerDown(event){
 if(!splashDesignerState)return;
 const point=splashDesignerCanvasPoint(event);
 const hit=[...splashDesignerHitBoxes].reverse().find(box=>point.x>=box.left&&point.x<=box.left+box.width&&point.y>=box.top&&point.y<=box.top+box.height);
 if(!hit)return;
 splashDesignerSelect(hit.index);
 const text=splashDesignerState.texts[hit.index];
 splashDesignerDrag={index:hit.index,dx:point.x-text.x,dy:point.y-text.y};
 const canvas=$('splash-designer-canvas');canvas.classList.add('is-dragging');canvas.setPointerCapture?.(event.pointerId);
 event.preventDefault()
}
function splashDesignerPointerMove(event){
 if(!splashDesignerDrag||!splashDesignerState)return;
 const point=splashDesignerCanvasPoint(event),text=splashDesignerState.texts[splashDesignerDrag.index];
 text.x=Math.round(Math.max(0,Math.min(SPLASH_DESIGN_WIDTH,point.x-splashDesignerDrag.dx)));
 text.y=Math.round(Math.max(0,Math.min(SPLASH_DESIGN_HEIGHT,point.y-splashDesignerDrag.dy)));
 splashDesignerUpdatePositionInputs(splashDesignerDrag.index);
 renderSplashDesignerCanvas();
 event.preventDefault()
}
function splashDesignerPointerUp(event){
 if(!splashDesignerDrag)return;
 const canvas=$('splash-designer-canvas');canvas.classList.remove('is-dragging');canvas.releasePointerCapture?.(event.pointerId);
 splashDesignerDrag=null
}
function splashDesignerControlLabel(label,input){
 const wrap=document.createElement('label'),span=document.createElement('span');span.textContent=label;wrap.append(span,input);return wrap
}
function splashDesignerNumber(role,value,min,max){
 const input=document.createElement('input');input.type='number';input.dataset.role=role;input.value=value;input.min=min;input.max=max;return input
}
function renderSplashDesignerTexts(){
 const root=$('splash-designer-texts');
 if(!root||!splashDesignerState)return;
 root.replaceChildren();
 splashDesignerState.texts.forEach((text,index)=>{
  const card=document.createElement('div');card.className='splash-text-card'+(index===splashDesignerSelected?' is-selected':'');card.dataset.index=index;
  card.addEventListener('pointerdown',()=>splashDesignerSelect(index));
  const head=document.createElement('div');head.className='splash-text-card-head';
  const enabledLabel=document.createElement('label'),enabled=document.createElement('input');enabled.type='checkbox';enabled.checked=!!text.enabled;
  const title=document.createElement('span');title.textContent=t('splash_designer_text_n','Text {n}').replace('{n}',index+1);enabledLabel.append(enabled,title);head.append(enabledLabel);
  const coords=document.createElement('small');coords.textContent=Math.round(text.x)+' × '+Math.round(text.y);head.append(coords);card.append(head);
  const textarea=document.createElement('textarea');textarea.maxLength=180;textarea.rows=2;textarea.placeholder=t('splash_designer_text_placeholder','Text eingeben …');textarea.value=text.text||'';card.append(textarea);

  const styleGrid=document.createElement('div');styleGrid.className='splash-text-grid';
  const font=document.createElement('select');
  splashDesignerMeta.fonts.forEach(item=>{const option=document.createElement('option');option.value=item.id;option.textContent=item.family;font.append(option)});
  font.value=text.font;
  const size=splashDesignerNumber('size',text.size,12,120);
  const color=document.createElement('input');color.type='color';color.value=text.color||'#ffffff';
  styleGrid.append(splashDesignerControlLabel(t('splash_designer_font','Schriftart'),font),splashDesignerControlLabel(t('splash_designer_size','Größe'),size),splashDesignerControlLabel(t('splash_designer_color','Farbe'),color));
  card.append(styleGrid);

  const posGrid=document.createElement('div');posGrid.className='splash-text-grid position';
  const x=splashDesignerNumber('x',text.x,0,SPLASH_DESIGN_WIDTH),y=splashDesignerNumber('y',text.y,0,SPLASH_DESIGN_HEIGHT);
  const align=document.createElement('select');
  [['left',t('splash_designer_align_left','Links')],['center',t('splash_designer_align_center','Zentriert')],['right',t('splash_designer_align_right','Rechts')]].forEach(pair=>{const option=document.createElement('option');option.value=pair[0];option.textContent=pair[1];align.append(option)});align.value=text.align||'center';
  posGrid.append(splashDesignerControlLabel('X',x),splashDesignerControlLabel('Y',y),splashDesignerControlLabel(t('splash_designer_align','Ausrichtung'),align));card.append(posGrid);

  const toggles=document.createElement('div');toggles.className='splash-text-toggles';
  const toggle=(label,key)=>{const wrap=document.createElement('label'),input=document.createElement('input');input.type='checkbox';input.checked=!!text[key];wrap.append(input,document.createTextNode(label));input.addEventListener('change',()=>{text[key]=input.checked;renderSplashDesignerCanvas()});toggles.append(wrap)};
  toggle(t('splash_designer_bold','Fett'),'bold');toggle(t('splash_designer_italic','Kursiv'),'italic');toggle(t('splash_designer_shadow','Schatten'),'shadow');toggle(t('splash_designer_outline','Kontur'),'outline');card.append(toggles);

  const update=()=>{
   text.enabled=enabled.checked;text.text=textarea.value;text.font=font.value;text.size=Math.max(12,Math.min(120,Number(size.value)||text.size));text.color=color.value;text.x=Math.max(0,Math.min(SPLASH_DESIGN_WIDTH,Number(x.value)||0));text.y=Math.max(0,Math.min(SPLASH_DESIGN_HEIGHT,Number(y.value)||0));text.align=align.value;
   coords.textContent=Math.round(text.x)+' × '+Math.round(text.y);renderSplashDesignerCanvas()
  };
  [enabled,textarea,font,size,color,x,y,align].forEach(input=>input.addEventListener('input',update));
  root.append(card)
 })
}
function renderSplashDesignerTemplates(){
 const root=$('splash-designer-template-grid');
 if(!root||!splashDesignerState)return;
 root.replaceChildren();
 const addChoice=(source,id,url,label)=>{
  const button=document.createElement('button');button.type='button';button.className='splash-template-choice';
  const active=splashDesignerState.background?.source===source&&(source!=='template'||splashDesignerState.background.template_id===id);
  button.setAttribute('aria-pressed',active?'true':'false');
  const image=document.createElement('img');image.src=url;image.alt='';image.loading='lazy';
  const caption=document.createElement('span');caption.textContent=label;
  button.append(image,caption);
  button.addEventListener('click',async()=>{
   splashDesignerState.background=source==='template'?{source:'template',template_id:id}:{source:source};
   renderSplashDesignerTemplates();await refreshSplashDesignerBackground()
  });
  root.append(button)
 };
 const current=splashDesignerCurrentTheme();
 addChoice('theme','',splashDesignerTemplateURL(current),t('splash_designer_current_theme','Aktuelles Theme')+' · '+splashDesignerTemplateLabel(current));
 if(splashDesignerMeta.backgroundExists)addChoice('upload','',splashDesignerMeta.backgroundURL+'?t='+Date.now(),t('splash_designer_uploaded_background','Eigenes Bild'));
 splashDesignerMeta.templates.forEach(item=>addChoice('template',item.id,item.url,item.name||splashDesignerTemplateLabel(item.id)))
}
async function uploadSplashDesignerBackground(){
 const input=$('splash-designer-background-upload'),file=input?.files?.[0];
 if(!file)return;
 const state=$('splash-designer-state');if(state)state.textContent=t('splash_designer_uploading','Bild wird geladen …');
 try{
  const draftTexts=(splashDesignerState?.texts||[]).map(item=>({...item}));
  const form=new FormData();form.append('background',file);
  const payload=await request('/api/admin/splash/designer/background',{method:'POST',body:form});
  splashDesignerApplyPayload(payload);
  if(draftTexts.length===3)splashDesignerState.texts=draftTexts;
  renderSplashDesignerTemplates();renderSplashDesignerTexts();await refreshSplashDesignerBackground();
  if(state)state.textContent=t('splash_designer_background_ready','Eigenes Hintergrundbild bereit.')
 }catch(error){message(imageUploadErrorMessage(error),true);if(state)state.textContent=''}
 finally{input.value=''}
}
async function saveSplashDesignerDraft(silent=false){
 if(!splashDesignerState)return null;
 const payload=await request('/api/admin/splash/designer',{method:'PUT',body:JSON.stringify(splashDesignerState)});
 splashDesignerApplyPayload(payload);
 if(!silent)message(t('splash_designer_draft_saved','Splash-Entwurf gespeichert.'));
 return payload
}
function splashDesignerCanvasBlob(){
 return new Promise((resolve,reject)=>{
  const canvas=$('splash-designer-canvas');if(!canvas){reject(new Error('canvas unavailable'));return}
  renderSplashDesignerCanvas(false);
  canvas.toBlob(blob=>{renderSplashDesignerCanvas(true);blob?resolve(blob):reject(new Error('image export failed'))},'image/png')
 })
}
async function saveAndActivateSplashDesigner(){
 const button=$('splash-designer-save-active');button.disabled=true;
 const state=$('splash-designer-state');
 try{
  if(state)state.textContent=t('splash_designer_rendering','Splash wird gerendert …');
  await saveSplashDesignerDraft(true);
  await loadSplashDesignerFonts();
  renderSplashDesignerCanvas(false);
  const blob=await splashDesignerCanvasBlob();
  const form=new FormData();form.append('splash',blob,'mupibox-custom-splash.png');form.append('mode','designer');
  splashStatus=await request('/api/admin/splash/custom',{method:'POST',body:form});
  settings.display.splash_mode='designer';settings.display.splash_random=false;field('splash_mode').value='designer';toggleSplashSourceUI();renderSplashStatus();
  if(state)state.textContent=t('splash_designer_active','Custom Splash ist aktiv.');
  message(t('splash_designer_saved_active','Splashscreen gestaltet, gespeichert und aktiviert.'))
 }catch(error){message(error.message,true);if(state)state.textContent=''}
 finally{button.disabled=false;renderSplashDesignerCanvas()}
}
async function resetSplashDesigner(){
 if(!confirm(t('splash_designer_reset_confirm','Splash-Entwurf wirklich zurücksetzen? Der aktuell aktive Splashscreen bleibt dabei unverändert.')))return;
 try{
  const payload=await request('/api/admin/splash/designer',{method:'DELETE'});
  splashDesignerApplyPayload(payload);splashDesignerSelected=0;renderSplashDesignerTemplates();renderSplashDesignerTexts();await refreshSplashDesignerBackground();
  message(t('splash_designer_reset_done','Splash-Entwurf zurückgesetzt.'))
 }catch(error){message(error.message,true)}
}
async function loadSplashDesigner(){
 initSplashDesignerUI();
 try{
  const payload=await request('/api/admin/splash/designer');
  splashDesignerApplyPayload(payload);
  await loadSplashDesignerFonts();
  renderSplashDesignerTemplates();renderSplashDesignerTexts();await refreshSplashDesignerBackground()
 }catch(error){
  const state=$('splash-designer-state');if(state)state.textContent=t('splash_designer_unavailable','Designer derzeit nicht verfügbar.');
  console.warn('splash designer:',error)
 }
}
function initSplashDesignerUI(){
 const canvas=$('splash-designer-canvas');
 if(!canvas||canvas.dataset.ready==='1')return;
 canvas.dataset.ready='1';
 canvas.addEventListener('pointerdown',splashDesignerPointerDown);
 canvas.addEventListener('pointermove',splashDesignerPointerMove);
 canvas.addEventListener('pointerup',splashDesignerPointerUp);
 canvas.addEventListener('pointercancel',splashDesignerPointerUp);
 $('splash-designer-background-upload')?.addEventListener('change',uploadSplashDesignerBackground);
 $('splash-designer-save-draft')?.addEventListener('click',async()=>{const button=$('splash-designer-save-draft');button.disabled=true;try{await saveSplashDesignerDraft()}catch(error){message(error.message,true)}finally{button.disabled=false}});
 $('splash-designer-save-active')?.addEventListener('click',()=>queueSettingsMutation(saveAndActivateSplashDesigner));
 $('splash-designer-reset')?.addEventListener('click',resetSplashDesigner);
 field('theme')?.addEventListener('change',()=>{if(splashDesignerState?.background?.source==='theme'){renderSplashDesignerTemplates();refreshSplashDesignerBackground()}})
}

async function loadSambaStatus(){
 try{
  const samba=await request('/api/admin/samba');
  sambaStatus=samba?.runtime||null;
  if(samba?.settings&&settings)settings.samba=samba.settings;
  renderSambaStatus()
 }catch(error){message(error.message,true)}
}
async function saveSamba(){if(!authState.protected){message(t('admin_password_required_for_credentials','Zum Ändern von Zugangsdaten muss zuerst ein Admin-Passwort eingerichtet werden.'),true);return}const button=$('save-samba');button.disabled=true;try{const result=await request('/api/admin/samba',{method:'PUT',body:JSON.stringify({enabled:field('samba_enabled').checked,mode:field('samba_mode').value,share_name:field('samba_share_name').value.trim(),workgroup:field('samba_workgroup').value.trim(),password:field('samba_password').value})});settings.samba=result.settings;sambaStatus=result.runtime;field('samba_enabled').checked=!!result.settings.enabled;field('samba_mode').value=result.settings.mode||'guest';field('samba_share_name').value=result.settings.share_name||'MuPiBox';field('samba_workgroup').value=result.settings.workgroup||'WORKGROUP';field('samba_password').value='';toggleSamba();renderSambaStatus();message(t('samba_saved','Dateifreigabe gespeichert.'));if(typeof adminScopeSaved==='function')adminScopeSaved('samba')}catch(error){message(error.message,true)}finally{button.disabled=false}}
function readSettings(){return{
 language:field('language').value,
 admin_language:field('admin_language').value,
 admin_language_auto_detect:false,
 theme:field('theme').value,
 custom_theme:readCustomTheme(),
 audio:{...(settings?.audio||{}),notification_sound_id:field('notification_sound_id')?.value||'notification_bubble_pop',startup_volume:effectiveStartupVolume(field('startup_volume').value,field('max_volume').value),
startup_volume_relative:true,startup_volume_percent:Number(field('startup_volume').value),
max_volume:Number(field('max_volume').value),volume_step_percent:Number(field('volume_step_percent').value),loudness:field('loudness').value,system_sounds_configured:true,button_sound_enabled:field('button_sound_enabled').checked,button_sound_id:field('button_sound_id').value||'classic_powerbutton',start_sound_enabled:field('start_sound_enabled').checked,start_sound_id:field('start_sound_id').value||'startup_soft_retro',shutdown_sound_enabled:field('shutdown_sound_enabled').checked,shutdown_sound_id:field('shutdown_sound_id').value||'classic_shutdown'},
 output:{...(settings?.output||{})},
 display:{...readEffects(),keep_signal_when_off:!field('display_signal_off').checked,brightness:Number(field('brightness').value),ui_size:field('ui_size').value,layout_mode:field('display_layout_mode').value,idle_playing:idleSequences.playing.map(step=>({...step})),idle_stopped:idleSequences.stopped.map(step=>({...step})),idle_steps_configured:true,idle_brightness:Number(field('display_idle_brightness').value||20),screensaver_configured:true,screensaver_style:field('screensaver_style').value,screensaver_gallery_album:field('screensaver_gallery_album').value,screensaver_background:field('screensaver_background').value.toUpperCase(),screensaver_color_mode:field('screensaver_color_mode').value,screensaver_color:field('screensaver_color').value.toUpperCase(),screensaver_pixel_size:Number(field('screensaver_pixel_size').value||14),screensaver_length:Number(field('screensaver_length').value||26),screensaver_speed_ms:Number(field('screensaver_speed_ms').value||125),screensaver_turbo_enabled:field('screensaver_turbo_enabled').checked,screensaver_turbo_chance:Number(field('screensaver_turbo_chance').value||4),night_enabled:field('display_night_enabled').checked,night_brightness:Number(field('display_night_brightness').value||30),night_windows:displayNightWindows.map(window=>({enabled:window.enabled!==false,weekdays:[...(window.weekdays||[])],start:window.start||'20:00',end:window.end||'07:00',sun:!!window.sun})),night_fade_minutes:Number(field('display_night_fade_minutes').value||0),night_place:displayNightPlace,app_background_source:field('app_background_source').value,app_background_id:field('app_background_id').value,app_background_adjustment:Number(field('app_background_adjustment').value),app_background_dim:0,player_artwork_background:field('player_artwork_background_style').value!=='off',player_artwork_background_style:field('player_artwork_background_style').value,splash_mode:field('splash_mode').value==='random'?'theme':field('splash_mode').value,splash_random:field('splash_mode').value==='random',status_hidden:statusHiddenIcons(),status_power:field('status_power').checked,clock_format:field('clock_format').value},
 illumination:{configured:true,follow_display_idle:field('illumination_follow_display_idle').checked,follow_night:field('illumination_follow_night').checked,active_brightness:Number(field('illumination_active_brightness').value||0),idle_brightness:Number(field('illumination_idle_brightness').value||0)},
 content_display:{...(settings?.content_display||{}),mode:field('content_display_mode').value,search_enabled:field('content_search_enabled').checked,overrides:{...(settings?.content_display?.overrides||{})}},
 player:{...(settings?.player||{}),track_order:field('player_track_order')?.value||settings?.player?.track_order||'tags',local_album_tap_mode:field('player_local_album_tap_mode')?.value||settings?.player?.local_album_tap_mode||'direct',local_album_tap_overrides:JSON.parse(field('player_local_album_tap_overrides')?.value||JSON.stringify(settings?.player?.local_album_tap_overrides||{})),mode:field('player_mode').value,mini_player_size:field('mini_player_size').value,cover_launch_animation:field('player_cover_launch_animation').value,source_badges:field('player_source_badges').value,listening_badges:field('player_listening_badges').value,resume_positions:field('player_resume_positions').value,startup_resume:field('player_startup_resume').value,seek_buttons:field('player_seek_buttons').value,seek_step_seconds:Number(field('player_seek_step').value||10),visualizer_style:field('player_visualizer_style').value,visualizer_intensity:field('player_visualizer_intensity').value,visualizer_placement:field('player_visualizer_placement').value,karaoke_enabled:field('karaoke_enabled').checked,karaoke_source:field('karaoke_source').value,karaoke_display:field('karaoke_display').value,karaoke_show_previous:field('karaoke_show_previous').checked,karaoke_show_next:field('karaoke_show_next').checked,karaoke_cache:field('karaoke_cache').checked},
 power:{standby_enabled:field('standby_enabled').checked,standby_led_percent:Number(field('standby_led_percent').value),standby_battery_shutdown_percent:Number(field('standby_battery_shutdown_percent').value),standby_shutdown_minutes:Number(field('standby_shutdown_minutes').value),standby_long_press_disabled:!field('standby_long_press').checked,standby_usb_wifi_off:field('standby_usb_wifi_off').checked,standby_bluetooth_off:field('standby_bluetooth_off').checked,standby_touch_wake:field('standby_touch_wake').checked},
 wifi:{...(settings?.wifi||{})},
 bluetooth:{...(settings?.bluetooth||{}),enabled:field('bluetooth_enabled').checked},
 tts:{...(settings?.tts||{})},
 // spotify keeps client_id out of this generic round-trip and spreads its
 // existing stored value first: client_id is saved live via its own
 // PUT /api/admin/spotify/client-id (see saveSpotifyClientID) so "Verbinden"
 // can use it immediately, and no client_secret is ever collected here --
 // Spotify uses PKCE, which needs none (see docs/spotify.md Phase 3B).
 providers:{
  tidal:{enabled:false,acknowledged:false},
  spotify:{...(settings?.providers?.spotify||{}),enabled:field('spotify_enabled').checked,terms_accepted:field('spotify_terms_accepted').checked,country:field('spotify_country').value.trim().toUpperCase(),playback_backend:field('spotify_playback_backend').value},
  music_assistant:{...(settings?.providers?.music_assistant||{}),enabled:field('music_assistant_enabled').checked,server_url:field('music_assistant_server_url').value.trim(),player_id:field('music_assistant_player_id').value,keep_browse_after_play:!field('music_assistant_open_now_playing').checked,album_tap_mode:field('music_assistant_album_tap_mode').value,album_tap_overrides:JSON.parse(field('music_assistant_album_tap_overrides').value||'{}')},
  jellyfin:{...(settings?.providers?.jellyfin||{}),enabled:field('jellyfin_enabled').checked,server_url:field('jellyfin_server_url').value.trim(),user_id:field('jellyfin_user_id').value.trim(),library_id:field('jellyfin_library_id').value.trim(),share_progress:field('jellyfin_share_progress').checked,small_stream:field('jellyfin_small_stream').checked},
  audible:{...(settings?.providers?.audible||{}),enabled:field('audible_enabled').checked,country:field('audible_country').value.trim().toUpperCase()}
 },
 parental_control:{
  enabled:field('parental_enabled').checked,
  schedule_enabled:field('parental_schedule_enabled').checked,
  allowed_start:field('parental_allowed_start').value||'06:00',
  allowed_end:field('parental_allowed_end').value||'21:00',
  daily_limits_enabled:field('parental_daily_limits_enabled').checked,
  daily_limits_minutes:readParentalLimits(),
  game_limits_enabled:field('parental_game_limits_enabled').checked,
  game_limits_minutes:readParentalGameLimits(),
  game_unrestricted_apps:Array.from(parentalGameUnrestrictedApps),
  quiet_windows:parentalQuietWindows.map(window=>({name:String(window.name||'').trim(),enabled:window.enabled!==false,weekdays:[...(window.weekdays||[])],start:window.start||'20:00',end:window.end||'07:00'})),
  fade_out_seconds:Number(field('parental_fade_out_seconds').value||20),
  day_start_hour:Number(field('parental_day_start_hour').value||0),
  limit_end:field('parental_limit_end').value,
  limit_end_max_minutes:Number(field('parental_limit_end_max').value||30),
  quiet_end:field('parental_quiet_end').value,
  quiet_end_max_minutes:Number(field('parental_quiet_end_max').value||30),
  sleep_release:readSleepRelease(),
  blocked_providers:Array.from(document.querySelectorAll('[data-parental-provider]:checked')).map(input=>input.dataset.parentalProvider),
  camera_approved_apps:Array.from(parentalCameraApprovedApps),
  block_output_selection:field('parental_block_output').checked,
  block_child_offline_changes:field('parental_block_offline').checked
 },
 services:{
  sendspin:{...(settings?.services?.sendspin||{}),enabled:field('sendspin_enabled').checked,engine:field('sendspin_engine').value||'go',player_name:field('sendspin_player_name').value.trim(),preferred_codec:field('sendspin_preferred_codec').value,buffer_ms:Number(field('sendspin_buffer_ms').value||150),static_delay_ms:Number(field('sendspin_static_delay_ms').value||0)},
  piano:settings?.services?.piano||{enabled:false},
  tonstudio:{...(settings?.services?.tonstudio||{}),enabled:field('tonstudio_enabled').checked,live_enabled:field('tonstudio_live_enabled').checked},
  community_apps:{enabled:field('community_apps_enabled').checked},
  games:settings?.services?.games||{enabled:false,allowed_games:[]},
  coloring_book:settings?.services?.coloring_book||{enabled:false},
  random_playback:{enabled:field('random_playback_enabled').checked,providers:Array.from(document.querySelectorAll('[data-random-provider]:checked')).map(input=>input.dataset.randomProvider),categories:Array.from(document.querySelectorAll('[data-random-category]:checked')).map(input=>input.dataset.randomCategory),tracks_per_album:field('random_playback_tracks_per_album').value},
  gallery:{...(settings?.services?.gallery||{}),enabled:field('gallery_enabled').checked,nas_folder:field('gallery_nas_folder').value.trim(),immich_enabled:field('gallery_immich_enabled').checked,immich_url:field('gallery_immich_url').value.trim(),immich_albums:galleryImmichSelectedAlbums(),slideshow_interval_seconds:Number(field('gallery_slideshow_interval_seconds').value),slideshow_fade_tenths:Math.round(Number(field('gallery_slideshow_fade_tenths').value)*10),slideshow_fade_configured:true,slideshow_include_subdirs:field('gallery_slideshow_include_subdirs').checked,slideshow_shuffle:field('gallery_slideshow_shuffle').value,slideshow_motion:field('gallery_slideshow_motion').value,portrait_zoom:field('gallery_portrait_zoom').value}
 },
 samba:{enabled:field('samba_enabled').checked,mode:field('samba_mode').value,share_name:field('samba_share_name').value.trim(),workgroup:field('samba_workgroup').value.trim()},
 onoff_shim:{...(settings?.onoff_shim||{}),enabled:field('onoff_shim_enabled').checked},
 power_button:{enabled:field('power-button-enabled').checked,pin:Number(field('power-button-pin').value||3)},
 mupihat:{...(settings?.mupihat||{}),enabled:field('mupihat_enabled').checked,audio_enabled:field('mupihat_enabled').checked?!!settings?.mupihat?.audio_enabled:false,selected_battery:field('mupihat_battery').value,battery_icon_style:readBatteryIconStyle(),current_limit_ma:Number(field('mupihat_current').value)||Number(settings?.mupihat?.current_limit_ma||1790),battery_profiles:readBatteryProfiles(),battery_alerts_configured:true,battery_warning_enabled:field('battery_warning_enabled').checked,battery_warning_percent:Number(field('battery_warning_percent').value||20),battery_warning_interval_minutes:Number(field('battery_warning_interval_minutes').value||5),battery_warning_sound_id:field('battery_warning_sound_id').value||'battery_low_oyster',battery_image_percent:Number(field('battery_image_percent').value||10),battery_auto_shutdown_enabled:field('battery_auto_shutdown_enabled').checked,battery_shutdown_percent:Number(field('battery_shutdown_percent').value||5)},
 system:{swap_policy:field('swap_policy').value,wait_online_policy:field('wait_online_policy').value,performance_mode:field('performance_mode').value,initial_turbo_seconds:Number(field('initial_turbo_seconds').value),sd_overclock_mhz:Number(field('sd_overclock_mhz').value)},
 rfid:{...(settings?.rfid||{}),enabled:field('rfid_enabled').checked,debounce_ms:Number(field('rfid_debounce_ms').value||1500),double_scan_restart:field('rfid_double_scan_restart').checked,remove_action:field('rfid_remove_action').value,busy_pin:Number(field('rfid_busy_pin').value||0),reset_pin:Number(field('rfid_reset_pin').value||0),open_now_playing:field('rfid_open_now_playing').value==='full'},
 buttons:{enabled:field('buttons_enabled').checked,...readButtonsGrid()},
 rotary:{enabled:field('rotary_enabled').checked,clock_pin:Number(field('rotary_clock_pin').value||0),data_pin:Number(field('rotary_data_pin').value||0),pull_mode:field('rotary_pull_mode').value,invert_direction:field('rotary_invert_direction').checked,debounce_ms:Number(field('rotary_debounce_ms').value||0),press_pin:Number(field('rotary_press_pin').value||0),press_action:field('rotary_press_action').value,press_pull_mode:field('rotary_press_pull_mode').value,press_debounce_ms:Number(field('rotary_press_debounce_ms').value||0)},
 fan:{enabled:field('fan_enabled').checked,pin:Number(field('fan_pin').value||12),temp_25:Number(field('fan_temp_25').value||45),temp_50:Number(field('fan_temp_50').value||55),temp_75:Number(field('fan_temp_75').value||65),temp_100:Number(field('fan_temp_100').value||75)},
 smart_home:{home_assistant_discovery:field('ha_discovery_enabled').checked?'enabled':'disabled'},
 remote_access:{enabled:field('app_remote_enabled').checked}
}}

function scopedSettingsPayload(scope){
 const form=readSettings();
 const next=JSON.parse(JSON.stringify(settings||{}));
 switch(scope){
  case 'box-language': next.language=form.language;break;
  case 'theme': next.theme=form.theme;next.custom_theme=form.custom_theme;break;
  case 'ui-size': next.display={...(next.display||{}),ui_size:form.display.ui_size};break;
  case 'display-layout': next.display={...(next.display||{}),layout_mode:form.display.layout_mode};break;
  case 'status-icons': next.display={...(next.display||{}),status_hidden:form.display.status_hidden,status_power:form.display.status_power};break;
  case 'clock-format': next.display={...(next.display||{}),clock_format:form.display.clock_format};break;
  case 'classic-home': Object.assign(next.content_display,readClassicHome());break;
  case 'content-display': next.content_display=form.content_display;break;
  case 'effects': next.display={...(next.display||{}),...readEffects()};break;
  case 'splash-mode': next.display={...(next.display||{}),splash_mode:form.display.splash_mode,splash_random:form.display.splash_random};break;
  case 'app-background': next.display={...(next.display||{}),app_background_source:form.display.app_background_source,app_background_id:form.display.app_background_id,app_background_adjustment:form.display.app_background_adjustment,app_background_dim:0};break;
  case 'audio': next.audio=form.audio;break;
  case 'standby': next.power=form.power;break;
  case 'display-power':
   next.display={...(next.display||{}),keep_signal_when_off:form.display.keep_signal_when_off,brightness:form.display.brightness,ui_size:form.display.ui_size,layout_mode:form.display.layout_mode,idle_playing:form.display.idle_playing,idle_stopped:form.display.idle_stopped,idle_steps_configured:true,idle_brightness:form.display.idle_brightness,screensaver_configured:form.display.screensaver_configured,screensaver_style:form.display.screensaver_style,screensaver_gallery_album:form.display.screensaver_gallery_album,screensaver_background:form.display.screensaver_background,screensaver_color_mode:form.display.screensaver_color_mode,screensaver_color:form.display.screensaver_color,screensaver_pixel_size:form.display.screensaver_pixel_size,screensaver_length:form.display.screensaver_length,screensaver_speed_ms:form.display.screensaver_speed_ms,screensaver_turbo_enabled:form.display.screensaver_turbo_enabled,screensaver_turbo_chance:form.display.screensaver_turbo_chance,night_enabled:form.display.night_enabled,night_brightness:form.display.night_brightness,night_windows:form.display.night_windows,night_fade_minutes:form.display.night_fade_minutes,night_place:form.display.night_place};
   next.illumination=form.illumination;
   next.power=form.power;break;
  case 'player':
   next.player=form.player;
   next.display={...(next.display||{}),player_artwork_background:form.display.player_artwork_background,player_artwork_background_style:form.display.player_artwork_background_style};
   break;
  case 'spotify': next.providers={...(next.providers||{}),spotify:form.providers.spotify};break;
  case 'music-assistant': next.providers={...(next.providers||{}),music_assistant:form.providers.music_assistant};break;
  case 'jellyfin': next.providers={...(next.providers||{}),jellyfin:form.providers.jellyfin};break;
  case 'audible': next.providers={...(next.providers||{}),audible:form.providers.audible};break;
  case 'parental': next.parental_control=form.parental_control;break;
  case 'sendspin': next.services={...(next.services||{}),sendspin:form.services.sendspin};break;
  case 'tonstudio': next.services={...(next.services||{}),tonstudio:form.services.tonstudio};break;
  case 'plugins': next.services={...(next.services||{}),community_apps:form.services.community_apps};break;
  case 'gallery': next.services={...(next.services||{}),gallery:form.services.gallery};break;
  case 'random-playback': next.services={...(next.services||{}),random_playback:form.services.random_playback};break;
  // MuPiHAT brings the SHIM's power path: enabling it retires the SHIM.
  case 'power-setup': {
   const mode=document.querySelector('[name="power_hardware"]:checked')?.value||'basic';
   next.mupihat={...(next.mupihat||{}),enabled:mode==='hat'};
   next.onoff_shim={...(next.onoff_shim||{}),enabled:mode==='shim'};
   next.power_button={...form.power_button,enabled:mode==='basic'&&form.power_button.enabled};
   next.buttons={...(next.buttons||{}),power_led:readPowerLED()};
   break;
  }
  case 'mupihat': next.mupihat=form.mupihat;if(form.mupihat.enabled){next.onoff_shim={...(next.onoff_shim||{}),enabled:false};next.power_button={...(next.power_button||{}),enabled:false}}break;
  case 'onoff-shim': next.onoff_shim=form.onoff_shim;if(form.onoff_shim.enabled){next.mupihat={...(next.mupihat||{}),enabled:false};next.power_button={...(next.power_button||{}),enabled:false}}break;
  case 'rfid-enabled': next.rfid={...(next.rfid||{}),enabled:form.rfid.enabled};break;
  case 'rfid': next.rfid=form.rfid;break;
  case 'buttons': next.buttons={...form.buttons,power_led:settings?.buttons?.power_led||form.buttons.power_led};break;
  case 'rotary': next.rotary=form.rotary;break;
  case 'fan': next.fan=form.fan;break;
  case 'smart-home': next.smart_home=form.smart_home;break;
  case 'remote-access': next.remote_access=form.remote_access;break;
  case 'bluetooth': next.bluetooth=form.bluetooth;break;
  case 'system': next.system=form.system;break;
  default: throw new Error('unsupported settings scope: '+scope)
 }
 return next
}
function restoreImmediateSetting(scope){
 if(!settings)return;
 if(scope==='box-language')field('language').value=settings.language||'de';
 if(scope==='theme'){field('theme').value=settings.theme||'modern-dark';fillCustomTheme(settings.custom_theme);updateThemePreview();syncAdminPresentationTheme()}
 if(scope==='ui-size')field('ui_size').value=settings.display?.ui_size||'large';
 if(scope==='display-layout')field('display_layout_mode').value=settings.display?.layout_mode==='portrait'?'portrait':'landscape';
 if(scope==='clock-format'){field('clock_format').value=settings.display?.clock_format||'24h';syncClockFormatPreview()}
 if(scope==='content-display'){field('content_display_mode').value=settings.content_display?.mode||'vertical';field('content_search_enabled').checked=!!settings.content_display?.search_enabled;updateContentDisplayPreview()}
 if(scope==='effects')fillEffects(settings.display);
 if(scope==='splash-mode'){field('splash_mode').value=splashSource(settings.display);toggleSplashSourceUI()}
 if(scope==='app-background'){field('app_background_source').value=settings.display?.app_background_source||'theme';field('app_background_id').value=settings.display?.app_background_id||'';field('app_background_adjustment').value=String(settings.display?.app_background_adjustment!==undefined?settings.display.app_background_adjustment:(settings.display?.app_background_dim!==undefined?-settings.display.app_background_dim:0));toggleAppBackgroundUI()}
 if(scope==='rfid-enabled')field('rfid_enabled').checked=!!settings.rfid?.enabled;
 if(scope==='bluetooth')field('bluetooth_enabled').checked=!!settings.bluetooth?.enabled;
 if(scope==='standby'){field('standby_enabled').checked=!!settings.power?.standby_enabled;updateStandbyRows()}
}
function setBluetoothSettingsBusy(busy,enabling){
 bluetoothSettingsBusy=busy;
 const toggle=field('bluetooth_enabled'),scan=$('scan-bluetooth'),box=$('bluetooth-status'),label=$('bluetooth-status-text'),spinner=box?.querySelector('.bt-spinner'),progress=$('bluetooth-progress');
 if(toggle)toggle.disabled=busy;
 if(scan)scan.disabled=busy||!toggle?.checked;
 if(!box||!label)return;
 if(busy){
  box.className='bt-status running';box.hidden=false;
  if(spinner)spinner.hidden=false;if(progress)progress.hidden=false;
  label.textContent=enabling?t('bluetooth_enabling','Bluetooth wird aktiviert … Gerätesuche wird freigegeben, sobald der Adapter bereit ist.'):t('bluetooth_disabling','Bluetooth wird deaktiviert …')
 }else{
  if(spinner)spinner.hidden=true;if(progress)progress.hidden=true;
  if(toggle?.checked){box.className='bt-status ok';box.hidden=false;label.textContent=t('bluetooth_ready','Bluetooth ist bereit. Geräte können jetzt gesucht oder verbunden werden.')}
  else box.hidden=true
 }
}

/* Persist one safe field at a time. Never include unrelated unsaved form
 * values, Immich keys, or network/system changes in an automatic request. */
function bindImmediateSettingsField(inputName, path, statusId) {
 const control=field(inputName), status=$(statusId);
 if(!control || !status)return;
 control.addEventListener('change',()=>{
  if(!settings)return;
  if(control.validity&&!control.validity.valid){
   status.textContent=t('gallery_slideshow_invalid','Ungültiger Wert.');return
  }
  const value=control.name==='gallery_slideshow_fade_tenths' ? Math.round(Number(control.value)*10) :
              control.type==='checkbox'?control.checked:
              control.type==='number'?Number(control.value):control.value;
  status.textContent=t('autosave_pending','Speichert …');
  void queueSettingsMutation(async()=>{
   // The queued operation is based on the latest confirmed settings, never
   // the entire form. This prevents unrelated edits being overwritten.
   const next=JSON.parse(JSON.stringify(settings||{}));
   let obj=next;
   for(const key of path.slice(0,-1)){
    obj[key]={...(obj[key]||{})};obj=obj[key]
   }
   obj[path[path.length-1]]=value;
   if(control.name==='gallery_slideshow_fade_tenths')
     next.services.gallery.slideshow_fade_configured=true;
   try{
    const result=await request('/api/admin/settings',{method:'PUT',body:JSON.stringify(next)});
    settings=result.settings;
    status.textContent=t('autosave_saved','Gespeichert');
   }catch(error){
    let saved=settings;
    for(const key of path) saved=saved?.[key];
    if(saved!==undefined){
     if(control.type==='checkbox')control.checked=!!saved;
     else control.value=String(saved)
    }
    status.textContent=t('autosave_failed','Speichern fehlgeschlagen');
    message(error.message,true)
   }
  });
 })
}

async function persistSettingsScope(scope,button=null,automatic=false){
 const run=async()=>{
  const next=scopedSettingsPayload(scope);
  if(scope==='buttons'){
   const d=next.buttons?.headphone_detect;
   if(d&&!d.disabled&&(!Number.isInteger(d.pin)||d.pin<2||d.pin>27)){
    message(t('headphone_detector_pin_invalid','Select a free BCM GPIO from 2 to 27.'),true);return false
   }
  }
  if(scope==='gallery'){
   const seconds=next.services?.gallery?.slideshow_interval_seconds;
   if(!Number.isInteger(seconds)||seconds<5||seconds>60){
    message(t('gallery_slideshow_invalid','Bitte eine Bildwechselzeit zwischen 5 und 60 Sekunden eingeben.'),true);
    return false
   }
  }
  if(scope==='bluetooth')setBluetoothSettingsBusy(true,!!next.bluetooth?.enabled);
  const systemChanged=scope==='system'&&JSON.stringify(next.system)!==JSON.stringify(settings?.system||{});
  if(systemChanged&&!window.confirm(t('system_change_confirm','Systemoptionen werden jetzt angewendet. Netzwerk und Dienste können kurz unterbrochen werden. Fortfahren?')))return false;
  if(button)button.disabled=true;
  try{
   const termsChanged=scope==='spotify'&&next.providers.spotify.terms_accepted!==(settings?.providers?.spotify?.terms_accepted===true);
   const endpoint=termsChanged?'/api/admin/settings?spotify_terms=true':'/api/admin/settings';
   // The output is chosen on the box; this page may still hold an older choice.
   next.output=(await request('/api/admin/settings')).output;
   const result=await request(endpoint,{method:'PUT',body:JSON.stringify(next)});
   settings=result.settings;
   if(scope==='box-language'){field('language').value=settings.language||'de';$('box-language-status').textContent=t('box_language_saved','Box language saved.')}
   if(scope==='theme'){field('theme').value=settings.theme||'modern-dark';fillCustomTheme(settings.custom_theme);updateThemePreview();syncAdminPresentationTheme();await loadSplashStatus()}
   if(scope==='ui-size')field('ui_size').value=settings.display?.ui_size||'large';
   if(scope==='display-layout')field('display_layout_mode').value=settings.display?.layout_mode==='portrait'?'portrait':'landscape';
   if(scope==='clock-format'){field('clock_format').value=settings.display?.clock_format||'24h';syncClockFormatPreview()}
   if(scope==='content-display'){field('content_display_mode').value=settings.content_display?.mode||'vertical';field('content_search_enabled').checked=!!settings.content_display?.search_enabled;updateContentDisplayPreview()}
   if(scope==='effects')fillEffects(settings.display);
   if(scope==='splash-mode'){field('splash_mode').value=splashSource(settings.display);toggleSplashSourceUI();await loadSplashStatus()}
   if(scope==='app-background'){field('app_background_source').value=settings.display?.app_background_source||'theme';field('app_background_id').value=settings.display?.app_background_id||'';field('app_background_adjustment').value=String(settings.display?.app_background_adjustment!==undefined?settings.display.app_background_adjustment:(settings.display?.app_background_dim!==undefined?-settings.display.app_background_dim:0));toggleAppBackgroundUI()}
   if(scope==='spotify'){
    field('spotify_country').value=settings.providers?.spotify?.country||'DE';
    syncSpotifyTermsFields();
    void loadSpotifyAuthStatus();
   }
   if(scope==='audible')field('audible_country').value=settings.providers?.audible?.country||'DE';
   if(scope==='parental'){fillParentalSettings(settings.parental_control||{});await loadParentalStatus()}
   if(scope==='sendspin'){await loadSendspinStatus();await loadMusicAssistantPlayers()}
   if(scope==='power-setup'||scope==='mupihat'||scope==='onoff-shim'){fillPowerSetup(settings);renderPowerLED(settings.buttons||{});$('power-setup-reboot').hidden=!(result.restart_required||[]).some(key=>['power_button','mupihat.enabled','onoff_shim.enabled'].includes(key));if(scope==='power-setup')void loadPowerSetupStatus()}
   if(scope==='mupihat'||scope==='onoff-shim'){field('onoff_shim_enabled').checked=!!settings.onoff_shim?.enabled;toggleOnOffShimUI();if(settings.onoff_shim?.enabled)await loadOnOffShimStatus()}
   if(scope==='mupihat'){field('mupihat_enabled').checked=!!settings.mupihat?.enabled;setBatteryIconStyle(settings.mupihat?.battery_icon_style||'modern');toggleMuPiHATUI();fillBatteryProfile();await loadAudioStatus();if(settings.mupihat?.enabled){await loadMuPiHATCoreStatus();await loadMuPiHATStatus()}}
   if(scope==='rfid'){field('rfid_enabled').checked=!!settings.rfid?.enabled;field('rfid_debounce_ms').value=Number(settings.rfid?.debounce_ms||1500);field('rfid_double_scan_restart').checked=!!settings.rfid?.double_scan_restart;field('rfid_remove_action').value=settings.rfid?.remove_action||'';field('rfid_busy_pin').value=settings.rfid?.busy_pin||'';field('rfid_reset_pin').value=settings.rfid?.reset_pin||'';field('rfid_open_now_playing').value=settings.rfid?.open_now_playing?'full':'mini';if($('rfid-reader-type'))$('rfid-reader-type').value=settings.rfid?.selected_reader_type||'hid-keyboard-wedge';updateRFIDReaderTypeUI();await loadRFIDStatus();updateRFIDContentHint()}
   if(scope==='rfid-enabled'){field('rfid_enabled').checked=!!settings.rfid?.enabled;await loadRFIDStatus();updateRFIDContentHint()}
   if(scope==='buttons'){field('buttons_enabled').checked=!!settings.buttons?.enabled;renderButtonsGrid(settings.buttons||{});}
   if(scope==='rotary'){const rotary=settings.rotary||{};field('rotary_enabled').checked=!!rotary.enabled;field('rotary_clock_pin').value=Number(rotary.clock_pin||0);field('rotary_data_pin').value=Number(rotary.data_pin||0);field('rotary_pull_mode').value=rotary.pull_mode||'up';field('rotary_debounce_ms').value=Number(rotary.debounce_ms||2);field('rotary_invert_direction').checked=!!rotary.invert_direction;field('rotary_press_pin').value=Number(rotary.press_pin||0);field('rotary_press_action').value=rotary.press_action||'none';field('rotary_press_pull_mode').value=rotary.press_pull_mode||'up';field('rotary_press_debounce_ms').value=Number(rotary.press_debounce_ms??50)}
   if(scope==='fan'){const fan=settings.fan||{};field('fan_enabled').checked=!!fan.enabled;field('fan_pin').value=Number(fan.pin||12);field('fan_temp_25').value=Number(fan.temp_25||45);field('fan_temp_50').value=Number(fan.temp_50||55);field('fan_temp_75').value=Number(fan.temp_75||65);field('fan_temp_100').value=Number(fan.temp_100||75);await loadFanStatus()}
   if(scope==='smart-home'){field('ha_discovery_enabled').checked=settings.smart_home?.home_assistant_discovery!=='disabled';await loadHomeAssistantDiscoveryStatus()}
   if(scope==='remote-access'){field('app_remote_enabled').checked=!!settings.remote_access?.enabled;await loadAppPairings()}
   if(scope==='bluetooth'){field('bluetooth_enabled').checked=!!settings.bluetooth?.enabled;if(settings.bluetooth?.enabled)await refreshBluetoothList(true);else{window.bluetoothKnownDevices={};clearBluetoothDiscovery();renderBluetoothKnown([],true)}}
   if(scope==='system')await refreshSystem();
   const restart=result.restart_required||[];
   if(scope==='mupihat'&&restart.includes('mupihat.enabled'))await offerRebootAfterChange('mupihat_saved_reboot','MuPiHAT-Einstellungen gespeichert. Neustart / Power-Cycle erforderlich.');
   if(scope==='onoff-shim'&&restart.includes('onoff_shim.enabled'))await offerRebootAfterChange('onoff_shim_saved_reboot','OnOff SHIM gespeichert. Wirksam nach einem Neustart.');
   else if((result.runtime_warnings||[]).length)message(t('hardware_runtime_warning','Einstellungen gespeichert, Hardware konnte aber nicht gestartet werden:')+' '+result.runtime_warnings.join(' · '),true);
   else if(scope==='audio'&&restart.includes('audio.startup_volume'))message('Maximale Lautstärke sofort aktiv. Die geänderte Einschaltlautstärke gilt ab dem nächsten Backend-Neustart.');
   else if(scope==='audio'&&restart.includes('audio.max_volume'))message('Lautstärke gespeichert, aber noch nicht aktiv. Bitte Backend neu starten.',true);
   else if(scope==='audio')message('Audioeinstellungen gespeichert. Maximale Lautstärke ist sofort aktiv.');
   else message(t('settings_saved','Einstellungen gespeichert.'))
   if(typeof adminScopeSaved==='function')adminScopeSaved(scope);
   return true;
  }catch(error){if(automatic||scope==='box-language')restoreImmediateSetting(scope);if(scope==='box-language')$('box-language-status').textContent=t('box_language_save_failed','Could not save box language.');message(error.message,true);return false}
  finally{if(scope==='bluetooth')setBluetoothSettingsBusy(false,!!settings?.bluetooth?.enabled);if(button)button.disabled=false}
 };
 return queueSettingsMutation(run)
}
// Names are edited as one plain field against the box's own configured
// language -- there is no separate admin-side language picker (see
// server_test.go's TestPlayerUsesClockHoldForAdminWithoutSettingsDialog,
// which asserts the raw language-code selector stays gone).
// TIDAL plays through Music Assistant, whose page is one of the expert pages.
function renderTidalPage(){
 if(!$('tidal-ma-setup'))return;
 const ready=providerEnabledForContent('tidal-ma');
 $('tidal-ma-setup').hidden=ready&&!!settings?.providers?.music_assistant?.player_id;$('tidal-ma-add').disabled=!ready
}
document.addEventListener?.('mupibox-admin-route',renderTidalPage);
$('tidal-ma-add')?.addEventListener('click',()=>void openAddMediaWizard('','tidal-ma'));
$('tidal-ma-open')?.addEventListener('click',async()=>{
 if(!adminExpertMode())await persistAdminExpertMode(true);
 if(adminExpertMode())navigateAdmin('providers','music-assistant')
});
function adminOwnSaved(button){if(typeof adminScopeSaved==='function')adminScopeSaved('own:'+button)}
function activeContentLanguage(){return(settings?.admin_language||settings?.language||'en').trim().toLowerCase()}
function labelFor(labels,id){const language=activeContentLanguage();return labels?.[language]||labels?.[language.split('-')[0]]||labels?.en||labels?.de||Object.values(labels||{})[0]||id}
function ensureLabels(node){if(!node.labels)node.labels={};return node.labels}
function labeledInput(value,onchange,label,options={}){
 const l=document.createElement('label');
 const span=document.createElement('span');span.textContent=label;
 const i=document.createElement('input');i.value=value||'';
 if(options.type)i.type=options.type;
 if(options.min!==undefined)i.min=options.min;
 if(options.max!==undefined)i.max=options.max;
 if(options.placeholder)i.placeholder=options.placeholder;
 if(options.maxLength)i.maxLength=options.maxLength;
 i.addEventListener('input',()=>onchange(i.value));
 l.append(span,i);return l
}
function labeledSelect(value,onchange,label,choices){
 const l=document.createElement('label');
 const span=document.createElement('span');span.textContent=label;
 const s=document.createElement('select');
 choices.forEach(choice=>{const o=document.createElement('option');o.value=choice.value;o.textContent=choice.label;s.append(o)});
 s.value=value;
 if(!s.value&&choices.length)s.value=choices[0].value;
 s.addEventListener('change',()=>onchange(s.value));
 l.append(span,s);return l
}
function actions(list,index,remove,options={}){
 const a=document.createElement('div');a.className='actions';const movesEnabled=options.movesEnabled!==false;
 [[t('move_up','↑'),-1],[t('move_down','↓'),1]].forEach(([title,d])=>{
  const positions=options.visibleIndices||list.map((_,i)=>i);
  const position=positions.indexOf(index),swapIndex=positions[position+d];
  const b=document.createElement('button');b.type='button';b.textContent=d<0?'↑':'↓';
  b.title=movesEnabled?title:t('category_sort_manual_hint','Pfeile sind nur bei manueller Sortierung aktiv.');
  b.disabled=!movesEnabled||swapIndex===undefined;
  b.onclick=()=>{if(swapIndex===undefined)return;
   if(typeof options.onMove==='function')options.onMove(d);
   else [list[index],list[swapIndex]]=[list[swapIndex],list[index]];
   renderNavigation()
  };a.append(b)
 });
 const del=document.createElement('button');del.type='button';del.textContent=t('delete','Löschen');del.className='danger';del.onclick=()=>{if(window.confirm(t('content_autosave_confirm_delete',locale==='de'?'Eintrag wirklich löschen? Die Änderung wird automatisch gespeichert.':'Delete this item? This change will be saved automatically.')))remove()};a.append(del);return a
}
function sourceReferenceLabel(type){
 if(type==='path')return t('source_path','Pfad');
 if(type==='url')return t('source_url','Stream-URL');
 if(type==='feed')return t('source_feed','Feed-URL');
 if(type==='limit')return t('resume_limit','Anzahl');
 return t('source_reference','Quelle / ID / Link')
}
// findRFIDBindingFor looks up an existing binding for a (target_type,
// target_id) pair from an already-fetched bindings list -- the admin
// portal never re-derives this from string special-cases, it just asks the
// same list the central RFID bindings panel already shows.
function rfidErrorMessage(error){
 if(error&&error.code==='rfid_tag_already_bound')return t('rfid_tag_already_bound','Diese Karte ist bereits einem anderen Medium zugeordnet. Zuerst dort entfernen.');
 return error.message
}
function rfidLearnExpiredMessage(){message(t('rfid_learn_expired','Keine Karte erkannt. Das Anlernen wurde nach 60 Sekunden beendet.'),true)}
function findRFIDBindingFor(bindings,targetType,targetId){
 return (bindings||[]).find(b=>b.target_type===targetType&&b.target_id===targetId)||null
}
// renderRFIDAssignControl renders "RFID-Karte zuordnen" (or, once bound,
// "RFID: <uid> [Ändern] [Entfernen]") for one medium, reusing the exact
// same learn-mode + bindings endpoints as the central RFID panel -- no
// second binding store, no RFID-specific Spotify logic here (the caller
// decides targetType/targetId, this function is provider-neutral). Only
// rendered at all when rfidEnabled and capabilities.can_bind_rfid are both
// true; an artist (can_bind_rfid=false) never gets this control.
function renderRFIDAssignControl(container,targetType,targetId,rfidEnabled,canBindRFID,onChanged){
 if(!rfidEnabled||!canBindRFID)return;
 const wrap=document.createElement('span');wrap.className='rfid-assign';
 async function refresh(){
  wrap.replaceChildren();
  let bindings=[];
  try{bindings=(await request('/api/admin/rfid/bindings')).bindings||[]}catch(e){return}
  const matches=targetType==='community-app'?bindings.filter(b=>b.target_type===targetType&&b.target_id===targetId):[findRFIDBindingFor(bindings,targetType,targetId)].filter(Boolean);
  for(const existing of matches){
   const label=document.createElement('small');label.textContent=t('rfid_bound_as','RFID: ')+existing.tag_uid;
   const change=document.createElement('button');change.type='button';change.textContent=t('rfid_change','Ändern');
   change.onclick=()=>startAssign(existing.id);
   const remove=document.createElement('button');remove.type='button';remove.textContent=t('remove','Entfernen');
   remove.onclick=async()=>{
    try{await request('/api/admin/rfid/bindings/'+existing.id,{method:'DELETE'});await refresh();if(onChanged)onChanged()}
    catch(e){message(e.message,true)}
   };
   wrap.append(label,change,remove);
  }
  if(!matches.length||targetType==='community-app'){
   const assign=document.createElement('button');assign.type='button';assign.textContent=t('rfid_assign','RFID-Karte zuordnen');
   assign.onclick=()=>startAssign(null);
   wrap.append(assign);
   // The flex card takes this medium without being put on the reader.
   if(targetType!=='community-app'&&bindings.some(b=>b.flex)){
    const flex=document.createElement('button');flex.type='button';flex.textContent=t('rfid_extra_flex_assign','Auf die Flex-Karte');
    flex.onclick=async()=>{try{await request('/api/admin/rfid/flex/assign',{method:'POST',body:JSON.stringify({target_type:targetType,target_id:targetId})});await refresh();if(onChanged)onChanged()}catch(e){message(e.message,true)}};
    wrap.append(flex);
   }
  }
 }
 async function startAssign(existingID){
  wrap.replaceChildren();
  const hint=document.createElement('small');hint.textContent=t('rfid_hold_card','Karte jetzt an den Reader halten…');
  const cancel=document.createElement('button');cancel.type='button';cancel.textContent=t('cancel','Abbrechen');
  wrap.append(hint,cancel);
  let cancelled=false;
  cancel.onclick=async()=>{cancelled=true;try{await request('/api/admin/rfid/learn/cancel',{method:'POST'})}catch(e){/* best effort */}await refresh()};
  try{
   await request('/api/admin/rfid/learn/start',{method:'POST'});
   const poll=async()=>{
    if(cancelled)return;
    let status;
    try{status=await request('/api/admin/rfid/learn/status')}catch(e){return}
    if(cancelled)return;
    if(status.waiting){setTimeout(poll,500);return}
    if(!status.tag_uid){if(status.expired)rfidLearnExpiredMessage();await refresh();return}
    try{
     let saved;
     if(existingID)saved=await request('/api/admin/rfid/bindings/'+existingID,{method:'PUT',body:JSON.stringify({tag_uid:status.tag_uid,target_type:targetType,target_id:targetId})});
     else saved=await request('/api/admin/rfid/bindings',{method:'POST',body:JSON.stringify({tag_uid:status.tag_uid,target_type:targetType,target_id:targetId})});
     message(t('rfid_binding_saved_as','Zuordnung gespeichert: ')+(saved.target_label||targetId));
    }catch(e){message(rfidErrorMessage(e),true)}
    await refresh();if(onChanged)onChanged();
   };
   setTimeout(poll,500);
  }catch(e){message(e.message,true);await refresh()}
 }
 container.append(wrap);
 refresh();
}
// The number of every release: the one in the title when nearly all titles
// have one ("Folge 12", "012/…"), or else the place by release date, 1 being
// the oldest. A release without a number has none in the first case.
function spotifyReleaseNumbers(items){
 const word=/(?:^|[^\p{L}])(?:folge|teil|episode|ep\.?|nr\.?|no\.?|vol\.?|volume|band|kapitel|chapter|episodio|cap[ií]tulo|épisode|tome|puntata|aflevering|deel|avsnitt|del)\s*0*(\d{1,4})(?!\d)/iu;
 const lead=/^\s*0*(\d{1,3})\s*(?:[:\/.–-]|\s–)/u,slash=/(?:^|\s)0*(\d{1,4})\s*\//u;
 const inTitle=item=>{const hit=word.exec(item.name)||lead.exec(item.name)||slash.exec(item.name);return hit?Number(hit[1]):0};
 const numbers=new Map(items.map(item=>[item.id,inTitle(item)]));
 const numbered=[...numbers.values()].filter(Boolean).length;
 if(items.length&&numbered>=items.length*.8)return {byTitle:true,numbers};
 const sorted=items.map((item,index)=>({item,index})).sort((a,b)=>String(a.item.release_date||'9999').localeCompare(String(b.item.release_date||'9999'))||a.index-b.index);
 return {byTitle:false,numbers:new Map(sorted.map(({item},index)=>[item.id,index+1]))};
}
// User-owned artist exclusions are edited against cached releases only.
// No Spotify Web API request is made when this dialog is opened or filtered.
async function openSpotifyReleasesDialog(artistID,artistName,contentID){
 const backdrop=document.createElement('div');backdrop.className='media-wizard-backdrop';
 const dialog=document.createElement('section');dialog.className='media-wizard spotify-release-editor';dialog.setAttribute('role','dialog');dialog.setAttribute('aria-modal','true');
 const head=document.createElement('div');head.className='media-wizard-head';
 const heading=document.createElement('div');const title=document.createElement('h2');title.textContent=t('spotify_releases_title','Veröffentlichungen verwalten');
 const subtitle=document.createElement('p');subtitle.textContent=artistName||artistID;heading.append(title,subtitle);
 const close=document.createElement('button');close.type='button';close.className='media-wizard-close';close.textContent='×';close.title=t('cancel','Schließen');close.onclick=()=>backdrop.remove();
 head.append(heading,close);dialog.append(head);
 const info=document.createElement('p');info.className='hint';info.textContent=t('spotify_releases_loading','Gespeicherte Veröffentlichungen laden …');dialog.append(info);
 const controls=document.createElement('div');controls.className='spotify-releases-controls';
 const filter=document.createElement('select');
 [['all',t('spotify_releases_all','Alle Veröffentlichungen')],['album',t('spotify_releases_album','Alben')],['single',t('spotify_releases_single','Singles')],['other',t('spotify_releases_other','Nicht klassifiziert')]].forEach(([value,name])=>{const option=document.createElement('option');option.value=value;option.textContent=name;filter.append(option)});
 const search=document.createElement('input');search.type='search';search.placeholder=t('spotify_releases_search','In Veröffentlichungen suchen …');
 controls.append(filter,search);dialog.append(controls);
 const actions=document.createElement('div');actions.className='spotify-releases-actions';
 const enable=document.createElement('button');enable.type='button';enable.textContent=t('spotify_releases_enable','Angezeigte aktivieren');
 const disable=document.createElement('button');disable.type='button';disable.textContent=t('spotify_releases_disable','Angezeigte deaktivieren');
 const reload=document.createElement('button');reload.type='button';reload.textContent=t('spotify_refresh','Album-Liste neu laden');
 actions.append(enable,disable,reload);dialog.append(actions);
 const modeLabel=document.createElement('label');modeLabel.className='spotify-releases-only-selected';
 const onlySelected=document.createElement('input');onlySelected.type='checkbox';
 const modeText=document.createElement('span');modeText.textContent=t('spotify_releases_only_selected','Nur ausgewählte Alben verwenden (keine weiteren automatisch laden)');
 modeLabel.append(onlySelected,modeText);dialog.append(modeLabel);
 const rangeRow=document.createElement('div');rangeRow.className='spotify-releases-actions';
 const rangeField=(key,fallback)=>{const label=document.createElement('label');const input=document.createElement('input');input.type='number';input.min='1';input.max='9999';input.inputMode='numeric';input.style.width='6em';label.append(document.createTextNode(t(key,fallback)+' '),input);rangeRow.append(label);return input};
 const rangeFrom=rangeField('spotify_releases_from','Folge von'),rangeTo=rangeField('spotify_releases_to','bis');
 const rangeApply=document.createElement('button');rangeApply.type='button';rangeApply.textContent=t('spotify_releases_range','Bereich übernehmen');
 rangeRow.append(rangeApply);
 const rangeHint=document.createElement('p');rangeHint.className='hint';
 dialog.append(rangeRow,rangeHint);
 const list=document.createElement('div');list.className='spotify-releases-list';dialog.append(list);
 backdrop.append(dialog);document.body.append(backdrop);
 backdrop.addEventListener('click',e=>{if(e.target===backdrop)backdrop.remove()});
 let data={items:[],total:0,complete:false},excluded=new Set(),busy=false;
 const api='/api/admin/spotify/artist/'+encodeURIComponent(artistID)+'/releases';
 const visible=()=>data.items.filter(item=>(filter.value==='all'||item.album_type===filter.value)&&item.name.toLocaleLowerCase().includes(search.value.trim().toLocaleLowerCase()));
 const keys=item=>item.keys?.length?item.keys:[item.id];
 const onlySelectedActive=()=>excluded.has('only-selected');
 const hidden=item=>onlySelectedActive()? !keys(item).some(key=>excluded.has('allow:'+key)) : keys(item).some(key=>excluded.has(key));
 const save=async next=>{
  if(busy)return false;
  busy=true;actions.querySelectorAll('button').forEach(button=>button.disabled=true);rangeApply.disabled=true;list.style.pointerEvents='none';
  try{
   await request(api,{method:'PUT',body:JSON.stringify({excluded:[...next]})});
   excluded=next;return true
  }catch(e){message(e.message,true);return false}
  finally{busy=false;actions.querySelectorAll('button').forEach(button=>button.disabled=false);rangeApply.disabled=false;list.style.pointerEvents=''}
 };
 const render=()=>{
  list.replaceChildren();
  const current=visible(),active=data.items.filter(item=>!hidden(item)).length;
  onlySelected.checked=onlySelectedActive();
  info.textContent=t('spotify_releases_count','{active} von {loaded} geladenen Veröffentlichungen aktiviert').replace('{active}',active).replace('{loaded}',data.items.length)
   +((!data.complete||data.total>data.items.length)?' · '+t('spotify_releases_partial','Weitere Veröffentlichungen sind noch nicht geladen.'):'');
  if(!data.items.length)info.textContent=t('spotify_releases_empty','Noch keine Alben im Cache. Öffne den Künstler auf der Box, um seine Alben nachzuladen.');
  const note=document.createElement('p');note.className='hint';note.textContent=t('spotify_releases_hint','Nur auf dieser Box ausgeblendet; Spotify-Inhalte werden nicht gelöscht. Änderungen werden sofort gespeichert.');
  if(!current.length){const empty=document.createElement('p');empty.className='hint';empty.textContent=t('spotify_releases_no_matches','Keine passenden Veröffentlichungen.');list.append(empty)}
  current.forEach(item=>{
   const row=document.createElement('label');row.className='spotify-release-row';
   const name=document.createElement('span');name.className='spotify-release-name';
   const strong=document.createElement('strong');strong.textContent=item.name;
   const meta=document.createElement('small');meta.textContent=[item.album_type==='single'?t('spotify_releases_single','Single'):item.album_type==='album'?t('spotify_releases_album','Album'):t('spotify_releases_other','Nicht klassifiziert'),(item.release_date||'').slice(0,4)].filter(Boolean).join(' · ');
   name.append(strong,meta);
   const checkbox=document.createElement('input');checkbox.type='checkbox';checkbox.checked=!hidden(item);
   checkbox.onchange=async()=>{
    const before=excluded;
    const next=new Set(excluded);
    if(onlySelectedActive()){
     keys(item).forEach(key=>next.delete('allow:'+key));
     if(checkbox.checked)keys(item).forEach(key=>next.add('allow:'+key));
    }else{
     keys(item).forEach(key=>next.delete(key));
     if(!checkbox.checked){
      next.add(item.id);
      if(item.id.startsWith('ctx-'))keys(item).filter(key=>key.startsWith('title-')).forEach(key=>next.add(key));
     }
    }
    if(!(await save(next))){excluded=before;checkbox.checked=!checkbox.checked}
    render()
   };
   row.append(name,checkbox);list.append(row)
  });
  list.append(note);
  rangeRow.hidden=rangeHint.hidden=!data.items.length;
  rangeHint.textContent=(spotifyReleaseNumbers(data.items).byTitle?t('spotify_releases_range_title','Es zählt die Nummer im Titel; Alben ohne Nummer werden abgeschaltet.'):t('spotify_releases_range_date','Es zählt die Reihenfolge nach Erscheinungsdatum, 1 ist das älteste Album.'))
   +' '+t('spotify_releases_range_hint','Ohne „bis“ kommen neue Folgen weiter von selbst dazu, mit „bis“ nicht mehr.');
 };
 rangeApply.onclick=async()=>{
  const from=Number(rangeFrom.value)||1,to=rangeTo.value===''?Infinity:Number(rangeTo.value);
  if(from<1||!(to>=from)){message(t('spotify_releases_range_wrong','„bis“ muss mindestens so groß sein wie „von“.'),true);return}
  const {numbers}=spotifyReleaseNumbers(data.items),inside=item=>{const n=numbers.get(item.id);return n>=from&&n<=to};
  if(!data.items.some(inside)){message(t('spotify_releases_no_matches','Keine passenden Veröffentlichungen.'),true);return}
  const next=new Set();
  if(to!==Infinity)next.add('only-selected');
  for(const item of data.items){
   if(to!==Infinity){if(inside(item))keys(item).forEach(key=>next.add('allow:'+key))}
   else if(!inside(item)){
    next.add(item.id);
    if(item.id.startsWith('ctx-'))keys(item).filter(key=>key.startsWith('title-')).forEach(key=>next.add(key));
   }
  }
  if(await save(next))render()
 };
 const bulk=async activate=>{
  const next=new Set(excluded);
  for(const item of visible()){
   if(onlySelectedActive()){
    keys(item).forEach(key=>next.delete('allow:'+key));
    if(activate)keys(item).forEach(key=>next.add('allow:'+key));
   }else{
    keys(item).forEach(key=>next.delete(key));
    if(!activate){
     next.add(item.id);
     if(item.id.startsWith('ctx-'))keys(item).filter(key=>key.startsWith('title-')).forEach(key=>next.add(key));
    }
   }
  }
  if(await save(next))render()
 };
 enable.onclick=()=>void bulk(true);disable.onclick=()=>void bulk(false);
 onlySelected.onchange=async()=>{
  const next=new Set();
  if(onlySelected.checked){
   next.add('only-selected');
   for(const item of data.items.filter(item=>!hidden(item)))keys(item).forEach(key=>next.add('allow:'+key));
  }else{
   for(const item of data.items.filter(item=>hidden(item))){
    next.add(item.id);
    if(item.id.startsWith('ctx-'))keys(item).filter(key=>key.startsWith('title-')).forEach(key=>next.add(key));
   }
  }
  if(!(await save(next)))onlySelected.checked=!onlySelected.checked;
  render();
 };
 reload.onclick=async()=>{
  if(!contentID)return;
  reload.disabled=true;
  try{await request('/api/admin/spotify/content/'+encodeURIComponent(contentID)+'/refresh',{method:'POST'});message(t('spotify_refresh_queued','Album-Liste wird aktualisiert.'))}
  catch(e){message(e.message,true)}
  finally{reload.disabled=false}
 };
 filter.onchange=render;search.oninput=render;
 try{data=await request(api);excluded=new Set(data.excluded||[]);render()}
 catch(e){info.textContent=e.message||t('spotify_releases_error','Veröffentlichungen konnten nicht geladen werden.')}
}
async function renderSpotifyContentManager(container,row){
 container.replaceChildren();
 const hint=document.createElement('p');hint.className='source-info';hint.textContent=t('spotify_content_hint','Spotify-Künstler, Alben, Playlists oder Shows/Podcasts zu dieser Zeile hinzufügen.');
 const artistHint=document.createElement('p');artistHint.className='hint';artistHint.textContent=t('spotify_artist_hint','Hinweis: Spotify liefert die Alben eines Künstlers seitenweise (10 pro Anfrage). MuPiBox lädt zunächst 10 Alben und bereitet bei freiem API-Budget eine weitere Seite vor. Weitere Alben lassen sich auf dem Display gezielt nachladen. Das schützt das gemeinsame Spotify-Kontingent.');
 const saveFirstHint=document.createElement('p');saveFirstHint.className='hint';saveFirstHint.textContent=t('spotify_save_row_first','Neue Zeile zuerst über „Inhalte speichern“ sichern, bevor Inhalte hinzugefügt werden.');
 const searchRow=document.createElement('div');searchRow.className='spotify-resolve-row spotify-content-search-row';
 const searchInput=document.createElement('input');searchInput.type='search';searchInput.maxLength=120;searchInput.placeholder=t('spotify_search_placeholder','Künstler, Album, Playlist oder Show/Podcast suchen …');
 const searchType=document.createElement('select');searchType.title=t('spotify_search_type','Inhaltstyp');
 [['',t('spotify_search_all_types','Alle Typen')],['album',t('spotify_releases_album','Alben')],['artist',t('spotify_search_artists','Künstler')],['playlist',t('spotify_search_playlists','Playlists')],['show',t('spotify_search_shows','Podcasts / Shows')]].forEach(([value,label])=>searchType.add(new Option(label,value)));
 const searchBtn=document.createElement('button');searchBtn.type='button';searchBtn.textContent=t('spotify_search','Spotify durchsuchen');
 const searchStatus=document.createElement('p');searchStatus.className='hint';searchStatus.hidden=true;
 const searchResults=document.createElement('div');searchResults.className='spotify-items';
 searchRow.append(searchInput,searchType,searchBtn);
 const urlRow=document.createElement('div');urlRow.className='spotify-resolve-row';
 const urlInput=document.createElement('input');urlInput.placeholder=t('spotify_url_placeholder','Spotify-Link oder URI einfügen');urlInput.maxLength=2048;
 const resolveBtn=document.createElement('button');resolveBtn.type='button';resolveBtn.textContent=t('spotify_resolve','Auflösen');
 urlRow.append(urlInput,resolveBtn);
 const preview=document.createElement('div');preview.className='spotify-preview';preview.hidden=true;
 const list=document.createElement('div');list.className='spotify-items';
 async function loadItems(){
  list.replaceChildren();
  let rfidEnabled=false;
  try{rfidEnabled=!!(await request('/api/admin/rfid/status')).enabled}catch(e){/* rfid may be unconfigured */}
  try{
   const data=await request('/api/admin/spotify/content?row_id='+encodeURIComponent(row.id));
   (data.items||[]).forEach(item=>{
    const line=document.createElement('div');line.className='spotify-item-row';
    if(item.artwork_cache_path||item.artwork_url)line.append(createAdminArtworkImage(item.artwork_cache_path||item.artwork_url,'spotify-content:'+item.id,'spotify'))
    const nameInput=document.createElement('input');nameInput.value=item.display_name;nameInput.maxLength=160;
    nameInput.onchange=async()=>{
     try{await request('/api/admin/spotify/content/'+encodeURIComponent(item.id),{method:'PUT',body:JSON.stringify({display_name:nameInput.value})});message(t('saved','Gespeichert.'))}
     catch(e){message(e.message,true)}
    };
    const typeLabel=document.createElement('small');typeLabel.textContent=t(typeKeys[item.provider_type]||'','')||item.provider_type;
    const playlistSort=document.createElement('select');
    playlistSort.title=t('spotify_playlist_sort_help','Abspielreihenfolge innerhalb dieser Spotify-Playlist; unabhängig von der Kachelsortierung');
    playlistSort.setAttribute('aria-label',t('spotify_playlist_sort_label','Playlist-Abspielreihenfolge'));
    for(const [value,key,fallback] of [['spotify','spotify_playlist_sort_original','Spotify-Reihenfolge'],['added_desc','spotify_playlist_sort_newest','Zuletzt hinzugefügt zuerst'],['added_asc','spotify_playlist_sort_oldest','Älteste zuerst']]){
      const option=document.createElement('option');option.value=value;option.textContent=t(key,fallback);playlistSort.append(option);
    }
    playlistSort.value=item.playback_sort||'spotify';
    playlistSort.onchange=async()=>{
      playlistSort.disabled=true;
      try{await request('/api/admin/spotify/content/'+encodeURIComponent(item.id),{method:'PUT',body:JSON.stringify({playback_sort:playlistSort.value})});message(t('saved','Gespeichert.'))}
      catch(e){message(e.message,true);playlistSort.value=item.playback_sort||'spotify'}
      finally{playlistSort.disabled=false}
    };
    const rfidSlot=document.createElement('span');
    renderRFIDAssignControl(rfidSlot,'spotify-'+item.provider_type,item.provider_id,rfidEnabled,!!(item.capabilities&&item.capabilities.can_bind_rfid));
    const del=document.createElement('button');del.type='button';del.textContent='✕';del.title=t('remove','Entfernen');
    del.onclick=async()=>{
     try{await request('/api/admin/spotify/content/'+encodeURIComponent(item.id),{method:'DELETE'});await loadItems()}
     catch(e){message(e.message,true)}
    };
    const extras=[];
    if(item.crawl){
     const crawlLabel=document.createElement('small');
     crawlLabel.textContent=item.crawl.complete?t('spotify_albums_loaded','{n} Alben').replace('{n}',item.crawl.loaded):item.crawl.total>0?t('spotify_albums_loading_total','{n} von {total} Alben geladen (noch ca. {req} Anfragen)').replace('{n}',item.crawl.loaded).replace('{total}',item.crawl.total).replace('{req}',Math.max(1,Math.ceil((item.crawl.total-item.crawl.loaded)/10))):t('spotify_albums_loading','{n} Alben geladen, weitere folgen …').replace('{n}',item.crawl.loaded);
     const refresh=document.createElement('button');refresh.type='button';refresh.textContent='↻';refresh.title=t('spotify_refresh','Album-Liste neu laden');
     refresh.onclick=async()=>{
      try{await request('/api/admin/spotify/content/'+encodeURIComponent(item.id)+'/refresh',{method:'POST'});message(t('spotify_refresh_queued','Wird im Hintergrund neu geladen.'));setTimeout(loadItems,1500)}
      catch(e){message(e.message,true)}
     };
     extras.push(crawlLabel,refresh);
    }
    if(item.provider_type==='artist'){
     const releases=document.createElement('button');releases.type='button';releases.className='spotify-manage-releases';
     releases.textContent=t('spotify_releases_manage','Alben / Singles auswählen');
     releases.onclick=()=>void openSpotifyReleasesDialog(item.provider_id,item.display_name||item.provider_name,item.id);
     extras.push(releases);
    }
    line.append(nameInput,typeLabel,...extras,...(item.provider_type==='playlist'?[playlistSort]:[]),rfidSlot,del);list.append(line);
   });
  }catch(e){/* row not saved yet, or store unavailable -- nothing to list */}
 }
 const runSearch=async()=>{
  const query=searchInput.value.trim();
  if(query.length<3){searchStatus.hidden=false;searchStatus.textContent=t('spotify_search_min','Bitte mindestens 3 Zeichen eingeben.');searchResults.replaceChildren();return}
  searchBtn.disabled=true;searchStatus.hidden=false;searchStatus.textContent=t('spotify_search_running','Suche läuft …');searchResults.replaceChildren();
  try{
   const data=await request('/api/admin/spotify/search?q='+encodeURIComponent(query)+(searchType.value?'&type='+encodeURIComponent(searchType.value):''));
   const items=data.items||[];
   searchStatus.textContent=items.length?t('spotify_search_results','{count} Treffer').replace('{count}',items.length):t('spotify_search_empty','Keine passenden Spotify-Inhalte gefunden.');
   items.forEach(item=>{
    const line=document.createElement('div');line.className='spotify-item-row';
    if(item.cover)line.append(createAdminArtworkImage(item.cover,'spotify-search:'+item.provider_type+':'+item.provider_id,'spotify'))
    const text=document.createElement('div');text.style.flex='1';text.style.minWidth='0';
    const name=document.createElement('strong');name.textContent=item.provider_name||item.provider_id;text.append(name);
    const meta=document.createElement('small');meta.textContent=item.subtitle||t(typeKeys[item.provider_type]||'',item.provider_type);text.append(document.createElement('br'),meta);
    const add=document.createElement('button');add.type='button';add.textContent=t('spotify_add','Hinzufügen');
    add.onclick=async()=>{
     add.disabled=true;
     try{
      await request('/api/admin/spotify/content',{method:'POST',body:JSON.stringify({
       row_id:row.id,provider_type:item.provider_type,provider_id:item.provider_id,
       provider_uri:item.provider_uri,provider_name:item.provider_name,display_name:item.provider_name,
       cover:item.cover||''
      })});
      add.textContent=t('spotify_added_short','Hinzugefügt');message(t('spotify_added','Hinzugefügt.'));
      if(await adoptMediaRowLabel(row,item.provider_name))return;
      await loadItems()
     }catch(e){add.disabled=false;message(e.message,true)}
    };
    line.append(text,add);searchResults.append(line)
   })
  }catch(e){searchStatus.textContent=e.message||t('spotify_search_error','Spotify-Suche fehlgeschlagen.');message(e.message,true)}
  finally{searchBtn.disabled=false}
 };
 searchBtn.onclick=runSearch;searchInput.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();runSearch()}};
 resolveBtn.onclick=async()=>{
  const url=urlInput.value.trim();
  if(!url)return;
  resolveBtn.disabled=true;
  try{
   const resolved=await request('/api/admin/spotify/resolve',{method:'POST',body:JSON.stringify({url})});
   preview.hidden=false;preview.replaceChildren();
   if(resolved.cover)preview.append(createAdminArtworkImage(resolved.cover,'spotify-resolve:'+resolved.provider_type+':'+resolved.provider_id,'spotify',''))
   const nameInput=document.createElement('input');nameInput.value=resolved.provider_name;nameInput.maxLength=160;
   const addBtn=document.createElement('button');addBtn.type='button';addBtn.textContent=t('spotify_add','Hinzufügen');
   addBtn.onclick=async()=>{
    addBtn.disabled=true;
    try{
     await request('/api/admin/spotify/content',{method:'POST',body:JSON.stringify({
      row_id:row.id,provider_type:resolved.provider_type,provider_id:resolved.provider_id,
      provider_uri:resolved.provider_uri,provider_name:resolved.provider_name,display_name:nameInput.value,
      cover:resolved.cover
     })});
     message(t('spotify_added','Hinzugefügt.'));urlInput.value='';preview.hidden=true;
     if(await adoptMediaRowLabel(row,nameInput.value||resolved.provider_name))return;
     await loadItems();
    }catch(e){message(e.message,true)}
    finally{addBtn.disabled=false}
   };
   preview.append(nameInput,addBtn);
  }catch(e){message(e.message,true);preview.hidden=true}
  finally{resolveBtn.disabled=false}
 };
 const bulkBox=document.createElement('details');bulkBox.className='spotify-bulk';
 const bulkSummary=document.createElement('summary');bulkSummary.textContent=t('spotify_bulk_title','Mehrere Links auf einmal hinzufügen');
 const bulkHint=document.createElement('p');bulkHint.className='hint';bulkHint.textContent=t('spotify_bulk_hint','Ein Link oder eine URI pro Zeile (Alben, Künstler, Playlists, Shows/Podcasts). Künstler, Alben und Playlists nutzen Spotifys oEmbed ohne Web-API-Anfrage. Shows/Podcasts benötigen eine offizielle Web-API-Anfrage für Name und Cover.');
 const bulkText=document.createElement('textarea');bulkText.rows=6;bulkText.placeholder='https://open.spotify.com/album/…\nspotify:album:…';
 const bulkBtn=document.createElement('button');bulkBtn.type='button';bulkBtn.textContent=t('spotify_bulk_add','Alle hinzufügen');
 const bulkOut=document.createElement('p');bulkOut.className='hint';
 bulkBtn.onclick=async()=>{
  const lines=bulkText.value.split(/\r?\n/).map(l=>l.trim()).filter(Boolean);
  if(!lines.length)return;
  bulkBtn.disabled=true;const counts={added:0,exists:0,error:0};const errors=[];
  try{
   for(let i=0;i<lines.length;i+=20){
    bulkOut.textContent=t('spotify_bulk_progress','{a} von {b} verarbeitet …').replace('{a}',i).replace('{b}',lines.length);
    const r=await request('/api/admin/spotify/content/bulk',{method:'POST',body:JSON.stringify({row_id:row.id,urls:lines.slice(i,i+20)})});
    (r.results||[]).forEach(x=>{counts[x.status]=(counts[x.status]||0)+1;if(x.status==='error')errors.push(x.url+' – '+(x.error||''))});
   }
   bulkOut.textContent=t('spotify_bulk_done','{a} hinzugefügt, {e} schon vorhanden, {f} fehlgeschlagen.').replace('{a}',counts.added).replace('{e}',counts.exists).replace('{f}',counts.error)+(errors.length?' '+errors.slice(0,3).join(' | '):'');
   await loadItems();
  }catch(e){message(e.message,true)}finally{bulkBtn.disabled=false}
 };
 bulkBox.append(bulkSummary,bulkHint,bulkText,bulkBtn,bulkOut);
 container.append(hint,artistHint,saveFirstHint,searchRow,searchStatus,searchResults,urlRow,preview,bulkBox,list);
 await loadItems();
}
async function renderExternalContentManager(container,row,provider){
 container.replaceChildren();
 const providerName=provider==='music-assistant'?'Music Assistant':'Jellyfin';
 const hint=document.createElement('p');hint.className='source-info';hint.textContent=t('external_content_hint','In '+providerName+' suchen und Inhalte gezielt für diese MuPiBox freigeben.').replace('{provider}',providerName);
 const saveFirstHint=document.createElement('p');saveFirstHint.className='hint';saveFirstHint.textContent=t('spotify_save_row_first','Neue Zeile zuerst über „Inhalte speichern“ sichern, bevor Inhalte hinzugefügt werden.');
 const searchRow=document.createElement('div');searchRow.className='spotify-resolve-row';
 const searchInput=document.createElement('input');searchInput.type='search';searchInput.maxLength=160;searchInput.placeholder=t('external_search_placeholder','Künstler, Album, Titel oder Playlist suchen …');
 const searchBtn=document.createElement('button');searchBtn.type='button';searchBtn.textContent=t('external_search','Suchen');
 searchRow.append(searchInput,searchBtn);
 const searchStatus=document.createElement('p');searchStatus.className='hint';searchStatus.hidden=true;
 const results=document.createElement('div');results.className='spotify-items';
 const listTitle=document.createElement('strong');listTitle.textContent=t('external_assigned','Für diese Zeile freigegeben');
 let reassign=null;
 const list=document.createElement('div');list.className='spotify-items';

 function mediaTypeLabel(type){
  const labels={artist:'type_artist',album:'type_album',track:'type_track',playlist:'type_playlist',radio:'source_radio',audiobook:'type_audible_book',podcast:'source_podcast',library:'ma_library_title'};
  return t(labels[type]||'',type)
 }
 async function loadItems(){
  list.replaceChildren();
  try{
   const data=await request('/api/admin/external/'+provider+'/content?row_id='+encodeURIComponent(row.id));
   (data.items||[]).forEach(item=>{
    const line=document.createElement('div');line.className='spotify-item-row';
    if(item.artwork_cache_path||item.artwork_url)line.append(createAdminArtworkImage(item.artwork_cache_path||item.artwork_url,provider+'-content:'+item.id,provider))
    const text=document.createElement('div');text.style.flex='1';text.style.minWidth='0';
    const name=document.createElement('strong');name.textContent=item.name||item.provider_id;text.append(name);
    const meta=document.createElement('small');meta.textContent=[mediaTypeLabel(item.media_type),item.subtitle||''].filter(Boolean).join(' · ');text.append(document.createElement('br'),meta);
    const del=document.createElement('button');del.type='button';del.textContent='✕';del.title=t('remove','Entfernen');
    del.onclick=async()=>{try{await request('/api/admin/external/'+provider+'/content/'+encodeURIComponent(item.id),{method:'DELETE'});await loadItems()}catch(e){message(e.message,true)}};
    const again=document.createElement('button');again.type='button';again.textContent=t('external_reassign','Neu zuordnen');
    again.onclick=()=>{reassign=item;searchInput.value=item.name||'';runSearch()};
    if(item.media_type==='library')line.append(text,del);else line.append(text,again,del);
    list.append(line)
    if(provider==='jellyfin'&&['album','playlist','track'].includes(item.media_type)){
     const slot=document.createElement('span');line.append(slot);
     void rfidIsEnabled().then(enabled=>renderRFIDAssignControl(slot,'jellyfin-item',item.media_type+':'+item.provider_id,enabled,true))
    }
   });
   if(!(data.items||[]).length){const empty=document.createElement('p');empty.className='hint';empty.textContent=t('external_none_assigned','Noch keine Inhalte freigegeben.');list.append(empty)}
  }catch(e){const empty=document.createElement('p');empty.className='hint';empty.textContent=e.message;list.append(empty)}
 }
 const runSearch=async()=>{
  const query=searchInput.value.trim();
  if(query.length<2){searchStatus.hidden=false;searchStatus.textContent=t('external_search_min','Bitte mindestens 2 Zeichen eingeben.');results.replaceChildren();return}
  const replaced=reassign;
  searchBtn.disabled=true;searchStatus.hidden=false;searchStatus.textContent=t('external_search_running','Suche läuft …');results.replaceChildren();
  try{
   const data=await request('/api/admin/external/'+provider+'/search?q='+encodeURIComponent(query));
   const items=data.items||[];
   searchStatus.textContent=items.length?t('external_search_results','{count} Treffer').replace('{count}',items.length):t('external_search_empty','Keine passenden Inhalte gefunden.');
   if(replaced)searchStatus.textContent+=' '+t('external_reassign_hint','Wähle den Titel, den „{name}“ künftig abspielen soll. RFID-Karten, Favoriten und Zeitlimits für den alten Titel bleiben unverändert.').replace('{name}',()=>replaced.name||'');
   items.forEach(item=>{
    const line=document.createElement('div');line.className='spotify-item-row';
    if(item.cover)line.append(createAdminArtworkImage(item.cover,provider+'-search:'+item.provider_id,provider))
    const text=document.createElement('div');text.style.flex='1';text.style.minWidth='0';
    const name=document.createElement('strong');name.textContent=item.name||item.provider_id;text.append(name);
    const metaParts=[mediaTypeLabel(item.media_type),item.subtitle||'',item.source||''].filter(Boolean);
    const meta=document.createElement('small');meta.textContent=metaParts.join(' · ');text.append(document.createElement('br'),meta);
    const add=document.createElement('button');add.type='button';add.textContent=replaced?t('external_reassign','Neu zuordnen'):t('external_add','Hinzufügen');
    add.onclick=async()=>{
     add.disabled=true;
     try{
      await request('/api/admin/external/'+provider+'/content'+(replaced?'/'+encodeURIComponent(replaced.id):''),{method:replaced?'PUT':'POST',body:JSON.stringify({
       row_id:row.id,media_type:item.media_type,provider_id:item.provider_id,provider_uri:item.provider_uri,source:item.source||'',
       name:item.name,subtitle:item.subtitle||'',cover:item.cover||''
      })});
      if(replaced){
       reassign=null;results.replaceChildren();searchStatus.hidden=true;message(t('external_reassigned','Titel neu zugeordnet.'));
       await loadItems();return
      }
      add.textContent=t('spotify_added_short','Hinzugefügt');message(t('external_added','Hinzugefügt.'));
      if(await adoptMediaRowLabel(row,item.name))return;
      await loadItems()
     }catch(e){add.disabled=false;message(e.message,true)}
    };
    line.append(text,add);results.append(line)
   })
  }catch(e){searchStatus.textContent=e.message||t('external_search_error','Suche fehlgeschlagen.');message(e.message,true)}
  finally{searchBtn.disabled=false}
 };
 // Typing a new search adds titles again; only the button reassigns one.
 searchInput.oninput=()=>{reassign=null};
 searchBtn.onclick=runSearch;searchInput.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();runSearch()}};
 container.append(hint,saveFirstHint,searchRow,searchStatus,results,listTitle,list);
 if(provider==='music-assistant'){
  const more=document.createElement('details'),summary=document.createElement('summary');more.className='media-advanced';
  summary.textContent=t('ma_library_title','Ganze Bibliothek');more.append(summary);
  more.ontoggle=()=>{
   if(!more.open||more.children.length>1)return;
   more.append(maLibraryPicker({t,request,line:(name,meta,picked)=>{
    const line=document.createElement('div');line.className='spotify-item-row';
    const text=document.createElement('div');text.style.flex='1';text.style.minWidth='0';
    const strong=document.createElement('strong');strong.textContent=name;const small=document.createElement('small');small.textContent=meta;
    text.append(strong,document.createElement('br'),small);
    const add=document.createElement('button');add.type='button';add.textContent=t('external_add','Hinzufügen');
    add.onclick=async()=>{
     add.disabled=true;
     try{
      await request('/api/admin/external/music-assistant/content',{method:'POST',body:JSON.stringify({row_id:row.id,...picked})});
      message(t('external_added','Hinzugefügt.'));
      if(await adoptMediaRowLabel(row,picked.name))return;
      await loadItems()
     }catch(e){message(e.message,true)}
     add.disabled=false
    };
    line.append(text,add);return line
   }}).block)
  };
  container.append(more)
 }
 await loadItems()
}

// Books of a row. The server takes title and library from Audiobookshelf, so
// only the book ID is sent.
async function renderAudiobookshelfContentManager(container,row){
 container.replaceChildren();
 const el=(tag,className,text)=>{const node=document.createElement(tag);if(className)node.className=className;if(text!==undefined)node.textContent=text;return node};
 const button=text=>{const node=el('button','',text);node.type='button';return node};
 const hint=el('p','source-info',t('abs_content_hint','Hörbücher vom Audiobookshelf-Server für diese Zeile freigeben.'));
 const saveFirstHint=el('p','hint',t('spotify_save_row_first','Neue Zeile zuerst über „Inhalte speichern“ sichern, bevor Inhalte hinzugefügt werden.'));
 const searchRow=el('div','spotify-resolve-row');
 const searchInput=el('input');searchInput.type='search';searchInput.maxLength=120;searchInput.placeholder=t('abs_content_placeholder','Hörbuch oder Autor suchen …');
 const searchBtn=button(t('external_search','Suchen'));searchRow.append(searchInput,searchBtn);
 const searchStatus=el('p','hint');searchStatus.hidden=true;
 const results=el('div','spotify-items'),list=el('div','spotify-items');
 const describe=(title,author)=>{const text=el('div');text.style.flex='1';text.style.minWidth='0';text.append(el('strong','',title),el('br'),el('small','',author||''));return text};
 const cover=id=>createAdminArtworkImage('/api/audiobookshelf/cover/'+encodeURIComponent(id),'audiobookshelf:'+id,'audiobookshelf');
 async function loadItems(){
  list.replaceChildren();
  try{
   const items=(await request('/api/admin/audiobookshelf/content?row_id='+encodeURIComponent(row.id))).items||[];
   const rfidEnabled=await rfidIsEnabled();
   items.forEach(item=>{
    const line=el('div','spotify-item-row');
    const rfidSlot=el('span');
    const del=button('✕');del.title=t('remove','Entfernen');
    del.onclick=async()=>{try{await request('/api/admin/audiobookshelf/content/'+encodeURIComponent(item.id),{method:'DELETE'});await loadItems()}catch(e){message(e.message,true)}};
    line.append(cover(item.book_id),describe(item.title,item.author),rfidSlot,del);list.append(line);
    renderRFIDAssignControl(rfidSlot,'audiobookshelf-book',item.book_id,rfidEnabled,true)
   });
   if(!items.length)list.append(el('p','hint',t('external_none_assigned','Noch keine Inhalte freigegeben.')))
  }catch(e){list.append(el('p','hint',e.message))}
 }
 const runSearch=async()=>{
  const query=searchInput.value.trim();
  if(query.length<2){searchStatus.hidden=false;searchStatus.textContent=t('external_search_min','Bitte mindestens 2 Zeichen eingeben.');results.replaceChildren();return}
  searchBtn.disabled=true;searchStatus.hidden=false;searchStatus.textContent=t('external_search_running','Suche läuft …');results.replaceChildren();
  try{
   const items=(await request('/api/admin/audiobookshelf/search?q='+encodeURIComponent(query))).items||[];
   searchStatus.textContent=items.length?t('external_search_results','{count} Treffer').replace('{count}',items.length):t('external_search_empty','Keine passenden Inhalte gefunden.');
   items.forEach(item=>{
    const line=el('div','spotify-item-row');
    const add=button(t('external_add','Hinzufügen'));
    add.onclick=async()=>{
     add.disabled=true;
     try{
      await request('/api/admin/audiobookshelf/content',{method:'POST',body:JSON.stringify({row_id:row.id,book_id:item.provider_id})});
      add.textContent=t('spotify_added_short','Hinzugefügt');message(t('external_added','Hinzugefügt.'));
      if(await adoptMediaRowLabel(row,item.name))return;
      await loadItems()
     }catch(e){add.disabled=false;message(e.message,true)}
    };
    line.append(cover(item.provider_id),describe(item.name||item.provider_id,item.subtitle),add);results.append(line)
   })
  }catch(e){searchStatus.textContent=e.message||t('external_search_error','Suche fehlgeschlagen.')}
  finally{searchBtn.disabled=false}
 };
 searchBtn.onclick=runSearch;searchInput.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();runSearch()}};
 container.append(hint,saveFirstHint,searchRow,searchStatus,results,el('strong','',t('external_assigned','Für diese Zeile freigegeben')),list);
 await loadItems()
}

// renderRadioStationManager mirrors renderSpotifyContentManager's shape
// (same CSS classes, same "row not saved yet" best-effort catch, same
// generic renderRFIDAssignControl reuse) but skips Spotify's URL-resolve
// step: a station is just an admin-typed name+stream URL, added directly
// via POST /api/admin/radio/stations (see radio.go). canBindRFID is
// passed as a literal true, not read per-station from the API response,
// because radioStationView never serializes capabilities -- unlike a Home
// item, an admin CRUD row has no reason to -- and CapabilitiesForKind's
// radio-station case is a static, always-true value anyway (see
// capabilities.go), not something that can vary per station.
function radioStationInitials(name){
 const words=String(name||'Radio').trim().split(/\s+/).filter(Boolean);
 if(!words.length)return 'R';
 if(words.length===1)return words[0].slice(0,2).toUpperCase();
 return (words[0][0]+words[1][0]).toUpperCase()
}
function radioSearchArtwork(item){
 const wrap=document.createElement('div');wrap.className='radio-search-logo';
 const fallback=document.createElement('span');fallback.className='radio-search-logo-fallback';fallback.textContent=radioStationInitials(item?.name);wrap.append(fallback);
 const src=item?.cover_preview||'';
 if(src){
  const img=document.createElement('img');img.alt='';img.loading='lazy';img.decoding='async';
  img.onerror=()=>img.remove();
  img.src=adminArtworkPreviewURL(src,'radio-search:'+String(item?.station_uuid||item?.name||src));wrap.append(img)
 }
 return wrap
}

async function renderRadioStationManager(container,row){
 container.replaceChildren();
 const hint=document.createElement('p');hint.className='source-info';hint.textContent=t('radio_hint','Webradio-Stationen zu dieser Zeile hinzufügen.');
 const saveFirstHint=document.createElement('p');saveFirstHint.className='hint';saveFirstHint.textContent=t('spotify_save_row_first','Neue Zeile zuerst über „Inhalte speichern“ sichern, bevor Inhalte hinzugefügt werden.');
 const searchRow=document.createElement('div');searchRow.className='spotify-resolve-row';
 const searchInput=document.createElement('input');searchInput.type='search';searchInput.maxLength=120;searchInput.placeholder=t('radio_search_placeholder','Radiosender suchen …');
 const searchBtn=document.createElement('button');searchBtn.type='button';searchBtn.textContent=t('radio_search','Radiosender suchen');
 const searchStatus=document.createElement('p');searchStatus.className='hint';searchStatus.hidden=true;
 const searchResults=document.createElement('div');searchResults.className='spotify-items';
 searchRow.append(searchInput,searchBtn);
 const addRow=document.createElement('div');addRow.className='spotify-resolve-row';
 const nameInput=document.createElement('input');nameInput.placeholder=t('radio_display_name_placeholder','Name der Station');nameInput.maxLength=160;
 const urlInput=document.createElement('input');urlInput.placeholder=t('radio_stream_url_placeholder','Stream-URL (http/https)');urlInput.maxLength=2048;
 const coverInput=document.createElement('input');coverInput.placeholder=t('radio_cover_placeholder','Cover-/Logo-URL (optional)');coverInput.maxLength=2048;
 const addBtn=document.createElement('button');addBtn.type='button';addBtn.textContent=t('radio_add','Hinzufügen');
 addRow.append(nameInput,urlInput,coverInput,addBtn);
 const list=document.createElement('div');list.className='spotify-items';
 async function loadItems(){
  list.replaceChildren();
  let rfidEnabled=false;
  try{rfidEnabled=!!(await request('/api/admin/rfid/status')).enabled}catch(e){/* rfid may be unconfigured */}
  try{
   const data=await request('/api/admin/radio/stations?row_id='+encodeURIComponent(row.id));
   (data.items||[]).forEach(station=>{
    const line=document.createElement('div');line.className='spotify-item-row';
    if(station.artwork_cache_path||station.artwork_url)line.append(createAdminArtworkImage(station.artwork_cache_path||station.artwork_url,'radio-content:'+station.id,'radio'))
    const nameField=document.createElement('input');nameField.value=station.display_name;nameField.maxLength=160;
    const urlField=document.createElement('input');urlField.value=station.stream_url;urlField.maxLength=2048;
    async function saveStation(){
     try{await request('/api/admin/radio/stations/'+encodeURIComponent(station.id),{method:'PUT',body:JSON.stringify({display_name:nameField.value,stream_url:urlField.value})});message(t('saved','Gespeichert.'))}
     catch(e){message(e.message,true)}
    }
    nameField.onchange=saveStation;urlField.onchange=saveStation;
    // Plays the station immediately through the same shared player/queue
    // every other tap-to-play control uses (POST /api/command, see
    // command()/core.Command in ui/qtquick/Main.qml and server.go's
    // /api/command handler) -- no separate preview/test-only playback
    // path.
    const play=document.createElement('button');play.type='button';play.textContent='▶';play.title=t('radio_play_test','Station abspielen (Test)');
    play.onclick=async()=>{
     play.disabled=true;
     try{await request('/api/command',{method:'POST',body:JSON.stringify({action:'radio',stream_url:station.stream_url,title:station.display_name,track_id:station.id,cover:station.artwork_cache_path||station.artwork_url||''})})}
     catch(e){message(e.message,true)}
     finally{play.disabled=false}
    };
    const coverUpload=document.createElement('input');coverUpload.type='file';coverUpload.accept='image/png,image/jpeg,image/gif';coverUpload.hidden=true;
    const coverBtn=document.createElement('button');coverBtn.type='button';coverBtn.textContent=t('radio_cover_button','Cover');coverBtn.title=(station.artwork_cache_path||station.artwork_url)?t('radio_cover_change','Cover ändern'):t('radio_cover_upload','Cover hochladen');
    coverBtn.onclick=()=>coverUpload.click();
    coverUpload.onchange=async()=>{
     const file=coverUpload.files?.[0];if(!file)return;
     coverBtn.disabled=true;
     try{
      const form=new FormData();form.append('cover',file);
      await request('/api/admin/radio/stations/'+encodeURIComponent(station.id)+'/cover',{method:'POST',body:form});
      message(t('radio_cover_saved','Cover gespeichert.'));await loadItems()
     }catch(e){message(e.message,true)}
     finally{coverBtn.disabled=false;coverUpload.value=''}
    };
    const removeCover=document.createElement('button');removeCover.type='button';removeCover.textContent='−';removeCover.title=t('radio_cover_remove','Cover entfernen');removeCover.hidden=!(station.artwork_cache_path||station.artwork_url);
    removeCover.onclick=async()=>{
     if(!window.confirm(t('radio_cover_remove_confirm','Cover dieses Senders entfernen?')))return;
     removeCover.disabled=true;
     try{await request('/api/admin/radio/stations/'+encodeURIComponent(station.id)+'/cover',{method:'DELETE'});message(t('radio_cover_removed','Cover entfernt.'));await loadItems()}
     catch(e){message(e.message,true)}
     finally{removeCover.disabled=false}
    };
    const rfidSlot=document.createElement('span');
    renderRFIDAssignControl(rfidSlot,'radio-station',station.id,rfidEnabled,true);
    const del=document.createElement('button');del.type='button';del.textContent='✕';del.title=t('remove','Entfernen');
    del.onclick=async()=>{
     try{await request('/api/admin/radio/stations/'+encodeURIComponent(station.id),{method:'DELETE'});await loadItems()}
     catch(e){message(e.message,true)}
    };
    line.append(nameField,urlField,coverUpload,coverBtn,removeCover,play,rfidSlot,del);list.append(line);
   });
  }catch(e){/* row not saved yet, or store unavailable -- nothing to list */}
 }
 const runSearch=async()=>{
  const query=searchInput.value.trim();
  if(query.length<2){searchStatus.hidden=false;searchStatus.textContent=t('radio_search_min','Bitte mindestens 2 Zeichen eingeben.');searchResults.replaceChildren();return}
  searchBtn.disabled=true;searchStatus.hidden=false;searchStatus.textContent=t('radio_search_running','Suche läuft …');searchResults.replaceChildren();
  try{
   const data=await request('/api/admin/radio/search?q='+encodeURIComponent(query));
   const items=data.items||[];
   searchStatus.textContent=items.length?t('radio_search_results','{count} Treffer').replace('{count}',items.length):t('radio_search_empty','Keine passenden Radiosender gefunden.');
   items.forEach(item=>{
    const line=document.createElement('div');line.className='spotify-item-row radio-search-result';
    line.append(radioSearchArtwork(item));
    const text=document.createElement('div');text.style.flex='1';text.style.minWidth='0';
    const name=document.createElement('strong');name.textContent=item.name||item.station_uuid||'Radio';text.append(name);
    const metaParts=[];
    if(item.country)metaParts.push(item.country+(item.state?' · '+item.state:''));
    if(item.language)metaParts.push(item.language);
    const tech=[item.codec||'',item.bitrate?item.bitrate+' kbit/s':''].filter(Boolean).join(' · ');
    if(tech)metaParts.push(tech);
    if(metaParts.length){const meta=document.createElement('small');meta.textContent=metaParts.join(' · ');text.append(document.createElement('br'),meta)}
    const add=document.createElement('button');add.type='button';add.textContent=t('radio_add','Hinzufügen');
    add.onclick=async()=>{
     add.disabled=true;
     try{
      await request('/api/admin/radio/stations',{method:'POST',body:JSON.stringify({
       row_id:row.id,name:item.name||item.station_uuid||'Radio',display_name:item.name||item.station_uuid||'Radio',
       stream_url:item.stream_url,cover:item.cover||''
      })});
      add.textContent=t('radio_added_short','Hinzugefügt');message(t('radio_added','Hinzugefügt.'));
      if(await adoptMediaRowLabel(row,item.name||item.station_uuid||'Radio'))return;
      await loadItems()
     }catch(e){add.disabled=false;message(e.message,true)}
    };
    line.append(text,add);searchResults.append(line)
   })
  }catch(e){searchStatus.textContent=e.message||t('radio_search_error','Radiosuche fehlgeschlagen.');message(e.message,true)}
  finally{searchBtn.disabled=false}
 };
 searchBtn.onclick=runSearch;searchInput.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();runSearch()}};
 addBtn.onclick=async()=>{
  const name=nameInput.value.trim();const url=urlInput.value.trim();
  if(!name||!url)return;
  addBtn.disabled=true;
  try{
   await request('/api/admin/radio/stations',{method:'POST',body:JSON.stringify({row_id:row.id,name,display_name:name,stream_url:url,cover:coverInput.value.trim()})});
   message(t('radio_added','Hinzugefügt.'));nameInput.value='';urlInput.value='';coverInput.value='';
   if(await adoptMediaRowLabel(row,name))return;
   await loadItems();
  }catch(e){message(e.message,true)}
  finally{addBtn.disabled=false}
 };
 container.append(hint,saveFirstHint,searchRow,searchStatus,searchResults,addRow,list);
 await loadItems();
}
// RFID assignment for local folders: one control per library folder that
// belongs to the row (all folders for a "library" row, the folders below the
// chosen path for a "path" row). Binds the folder itself ("local-folder" +
// folder id), the same target the touch UI plays. Spotify/radio rows keep
// their per-item controls (renderSpotifyContentManager /
// renderRadioStationManager). Controls render lazily when the list is opened.
async function rfidIsEnabled(){try{return !!(await request('/api/admin/rfid/status')).enabled}catch(e){return false}}
function localFoldersForRow(folders,row){
 if(row.provider==='nas-library')return folders.filter(f=>f.source===row.source_ref);
 if(row.source_type!=='path')return folders.filter(f=>!f.source);
 const selected=String(row.source_ref||'').replace(/\\/g,'/').replace(/^\/+|\/+$/g,'');
 if(!selected)return folders.filter(f=>!f.source);
 return folders.filter(f=>!f.source&&(f.relative===selected||String(f.relative||'').startsWith(selected+'/')))
}
function localRFIDTargetLabel(folder){
 const kind=String(folder?.kind||'');
 const prefix=kind==='playlist'?t('rfid_local_playlist','Playlist')
  :kind==='metadata-album'?t('rfid_local_album','Album')
  :kind==='metadata-episode'?t('rfid_local_episode','Folge'):'';
 return (prefix?prefix+' · ':'')+String(folder?.name||folder?.relative||folder?.id||'')
}
function renderLocalFolderRFID(container,row){
 rfidIsEnabled().then(enabled=>{
  if(!enabled)return;
  const details=document.createElement('details');
  const summary=document.createElement('summary');summary.textContent=t('rfid_local_folders','Ordner mit RFID-Karte verknüpfen');details.append(summary);
  const list=document.createElement('div');list.className='spotify-items';details.append(list);
  let loaded=false;
  details.addEventListener('toggle',async()=>{
   if(!details.open||loaded)return;loaded=true;
   let folders=[];
   try{folders=await request('/api/library')}catch(e){list.textContent=e.message;loaded=false;return}
   const rows=localFoldersForRow(folders||[],row);
   if(!rows.length){list.textContent=t('rfid_no_local_folders','Keine Ordner gefunden.');return}
   // A folder with several albums can have one card for all of them.
   const parents=new Map();
   for(const folder of rows){
    const at=String(folder.relative||'').lastIndexOf('/');if(at<1)continue;
    const key=(folder.source||'')+'|'+folder.relative.slice(0,at);parents.set(key,(parents.get(key)||0)+1);
   }
   for(const [key,count] of parents){
    if(count<2)continue;
    const line=document.createElement('div');line.className='spotify-item-row';
    const name=document.createElement('span');name.style.flex='1';
    name.textContent=key.slice(key.indexOf('|')+1)+' · '+t('rfid_extra_all_albums','alle Alben')+' ('+count+')';
    const slot=document.createElement('span');line.append(name,slot);list.append(line);
    renderRFIDAssignControl(slot,'local-artist',key,true,true)
   }
   rows.forEach(folder=>{
    const line=document.createElement('div');line.className='spotify-item-row';
    const name=document.createElement('span');name.textContent=localRFIDTargetLabel(folder);name.style.flex='1';
    const slot=document.createElement('span');
    renderRFIDAssignControl(slot,'local-folder',folder.id,true,true);
    line.append(name,slot);list.append(line)
   })
  });
  container.append(details)
 })
}
async function updateRFIDContentHint(){
 const hint=$('rfid-content-hint');if(!hint)return;
 // RFID is optional. Leaving it disabled is a valid configuration and must
 // never look like an error in the content editor.
 hint.hidden=true
}
function audibleRowSelection(row){
 if(row.source_type==='collection'){
  try{
   const values=JSON.parse(row.source_ref||'[]');
   return Array.isArray(values)?values.map(String).filter(Boolean).filter((v,i,a)=>a.indexOf(v)===i):[]
  }catch(e){return []}
 }
 return row.source_ref?[String(row.source_ref)]:[]
}
function setAudibleCollectionSelection(row,values){
 row.source_type='collection';
 row.source_ref=JSON.stringify(values.map(String).filter(Boolean).filter((v,i,a)=>a.indexOf(v)===i))
}
function audiblePreviewCover(book){
 if(!book?.cover)return '';
 const asin=String(book.asin||'').trim();
 return asin?'/api/admin/audible/cover/'+encodeURIComponent(asin):String(book.cover||'')
}
function audibleBookChoices(exclude=[]){
 const blocked=new Set(exclude.map(String));
 return audibleBooks
  .filter(book=>book.asin&&!blocked.has(String(book.asin)))
  .slice()
  .sort((a,b)=>String(a.title||'').localeCompare(String(b.title||''),locale))
  .map(book=>({value:String(book.asin),label:String(book.title||book.asin||'Audible')+((book.authors||[]).length?' — '+book.authors.join(', '):'')}))
}
function renderAudibleBookPreview(book){
 const preview=document.createElement('div');preview.className='spotify-item-row';preview.style.gridColumn='1/-1';
 if(book?.cover){const img=document.createElement('img');img.className='spotify-item-cover';img.src=audiblePreviewCover(book);img.alt='';img.onerror=()=>img.replaceWith(createProviderIcon('audible','content-provider-icon'));preview.append(img)}
 const text=document.createElement('div');text.style.flex='1';
 const name=document.createElement('strong');name.textContent=book?.title||book?.asin||'Audible';text.append(name);
 const authors=(book?.authors||[]).join(', ');if(authors){const meta=document.createElement('small');meta.textContent=authors;text.append(document.createElement('br'),meta)}
 preview.append(text);return preview
}

function contentCountLabel(count){
 return count===1?t('media_count_one','1 Medium'):t('media_count_many','{count} Medien').replace('{count}',count)
}
async function refreshContentStorage(){
 try{contentStorageStatus=await request('/api/admin/storage');renderContentStorage()}catch(_){}
}
function renderContentStorage(){
 const box=$('content-storage');if(!box)return;
 box.replaceChildren();box.classList.toggle('warning',!!contentStorageStatus?.warning);box.classList.toggle('critical',!!contentStorageStatus?.critical);
 if(!contentStorageStatus){box.textContent=t('storage_unavailable','Speicherstatus nicht verfügbar.');return}
 const total=Number(contentStorageStatus.total_bytes||0),free=Number(contentStorageStatus.free_bytes||0),used=Math.max(0,total-free);
 const usedPercent=total?Math.max(0,Math.min(100,used*100/total)):0;
 const head=document.createElement('div');head.className='content-storage-head';
 const title=document.createElement('strong');title.textContent=t('storage_title','Speicher');
 const amount=document.createElement('small');amount.textContent=t('storage_free_of','{free} frei von {total}').replace('{free}',formatBytes(free)).replace('{total}',formatBytes(total));
 head.append(title,amount);
 const meter=document.createElement('div');meter.className='content-storage-meter';const fill=document.createElement('span');fill.style.width=usedPercent.toFixed(1)+'%';meter.append(fill);
 const detail=document.createElement('div');detail.className='content-storage-detail';detail.textContent=t('storage_detail','{used} belegt · Podcasts offline: {podcasts} · NAS→Lokal: {nas}').replace('{used}',formatBytes(used)).replace('{podcasts}',formatBytes(Number(contentStorageStatus.podcast_cache_bytes||0))).replace('{nas}',formatBytes(Number(contentStorageStatus.nas_local_copy_bytes||0)));
 box.append(head,meter,detail);
 if(contentStorageStatus.critical||contentStorageStatus.warning){
  const msg=document.createElement('div');msg.className='content-storage-message';
  msg.textContent=contentStorageStatus.critical?t('storage_critical','Kritisch: weniger als 5 % frei. Neue Offline-Downloads sind pausiert.'):t('storage_warning','Warnung: weniger als 10 % Speicher frei.');
  box.append(msg)
 }
}
// The updater reports a full card with a stable English sentence (audit E3);
// show it in the Admin language with the measured numbers.
function updateErrorText(error){
 const text=String(error||'');
 const m=text.match(/not enough free storage for the update: about (\d+) MB needed, (\d+) MB free on (\S+?)\./);
 if(!m)return text;
 return t('update_insufficient_storage','Nicht genug freier Speicher für das Update: etwa {need} MB nötig, {free} MB frei ({path}). Bitte Speicher freigeben (z. B. Medien, Aufnahmen oder alte Backups) und erneut versuchen.')
  .replace('{need}',m[1]).replace('{free}',m[2]).replace('{path}',m[3]);
}
// After an automatic rollback the box runs the previous release again and
// the persistent state was restored: say so instead of only showing the
// technical health-check error.
function updateFailureText(status){
 const message=String(status?.message||'');
 const rolled=message.match(/^rolled back to (\S+)$/)||(message==='candidate failed boot confirmation and was rolled back'?[message,status?.current_version||'']:null);
 const error=updateErrorText(status?.error)||alphaUpdateStageLabel(status?.stage);
 if(rolled&&rolled[1])return t('update_rolled_back','Das Update auf {target} ist fehlgeschlagen. Die Box hat automatisch wieder {version} aktiviert; Einstellungen, Medien und RFID-Karten bleiben erhalten. Technische Ursache: {error}')
  .replace('{target}',String(status?.target_version||'?')).replace('{version}',rolled[1]).replace('{error}',error);
 return t('update_failed','Update fehlgeschlagen: {error}').replace('{error}',error);
}
function providerEnabledForContent(provider,state=settings){
 switch(provider){
  case 'spotify': return !!state?.providers?.spotify?.enabled;
  case 'audible': return !!state?.providers?.audible?.enabled;
  case 'jellyfin': return !!state?.providers?.jellyfin?.enabled;
  // Switched by its community app, not by a setting.
  case 'audiobookshelf': return !!adminIntegrations?.audiobookshelf?.active;
  case 'music-assistant': return !!state?.providers?.music_assistant?.enabled;
  // Switched by its community app; usable once someone has signed in.
  case 'tidal': return !!(adminIntegrations?.tidal?.active&&adminIntegrations.tidal.configured);
  case 'tidal-ma': return !!state?.providers?.music_assistant?.enabled;
  case 'piano': return false; // retired provider
  case 'tonstudio': return !!state?.services?.tonstudio?.enabled;
  case 'plugins': return !!(state?.services?.community_apps?.enabled??state?.services?.games?.enabled);
  case 'games': return false; // retired provider
  case 'coloring-book': return false; // retired provider
  case 'gallery': return !!state?.services?.gallery?.enabled;
  case 'random-playback': return !!state?.services?.random_playback?.enabled&&!!state?.services?.random_playback?.providers?.length;
  case 'nas-library': return (nasSources||[]).some(source=>source.enabled!==false);
  default: return true
 }
}
const MEDIA_WIZARD_SOURCES=[
 {provider:'ard-sounds',iconSrc:'/admin/icons/providers/ard-sounds.svg',icon:'A',desc:'media_wizard_ard_desc',fallback:'Sendung oder Podcast aus ARD Sounds'},
 {provider:'audible',iconSrc:'/admin/icons/providers/audible.svg',icon:'◖',desc:'media_wizard_audible_desc',fallback:'Hörbuch aus deiner Bibliothek'},
 {provider:'audiobookshelf',iconSrc:'/admin/icons/providers/audiobookshelf.svg',icon:'B',desc:'media_wizard_abs_desc',fallback:'Hörbücher vom eigenen Audiobookshelf-Server'},
 {provider:'resume-list',iconSrc:'/admin/icons/providers/resume.svg',icon:'↶',desc:'media_wizard_resume_desc',fallback:'Zuletzt begonnene Medien fortsetzen'},
 {provider:'jellyfin',iconSrc:'/admin/icons/providers/jellyfin.svg',icon:'J',desc:'media_wizard_jellyfin_desc',fallback:'Inhalte von Jellyfin'},
 {provider:'local-library',iconSrc:'/admin/icons/providers/local-media.svg',icon:'▤',desc:'media_wizard_local_desc',fallback:'Lokale Musik und Hörspiele'},
 {provider:'music-assistant',iconSrc:'/admin/icons/providers/music-assistant.svg',icon:'M',desc:'media_wizard_ma_desc',fallback:'Inhalte aus Music Assistant'},
 {provider:'nas-library',iconSrc:'/admin/icons/providers/nas.svg',icon:'▦',desc:'media_wizard_nas_desc',fallback:'Medien von einer verbundenen NAS'},
 {provider:'mixed-collection',iconSrc:'/admin/icons/providers/mixed-collection.svg',icon:'🧩',desc:'media_wizard_mixed_desc',fallback:'Medien unterschiedlicher Quellen zu einer Sammlung verbinden'},
 {provider:'tonstudio',iconSrc:'/admin/icons/providers/tonstudio.svg',icon:'♫',desc:'media_wizard_tonstudio_desc',fallback:'Aufnehmen, Bühnenmodus und Karaoke'},
 {provider:'gallery',iconSrc:'/admin/icons/providers/gallery.svg',icon:'▧',desc:'media_wizard_gallery_desc',fallback:'Fotoalben lokal und vom NAS ansehen'},
 {provider:'random-playback',iconSrc:'/admin/icons/providers/random-playback.svg',icon:'🎲',desc:'random_playback_description',fallback:'Zufälliges Hörspiel oder Musik aus erlaubten Quellen'},
 {provider:'podcast',iconSrc:'/admin/icons/providers/podcast.svg',icon:'◉',desc:'media_wizard_podcast_desc',fallback:'Podcast suchen oder Feed verwenden'},
 {provider:'spotify',iconSrc:'/admin/icons/providers/spotify.svg',icon:'♫',desc:'media_wizard_spotify_desc',fallback:'Künstler, Album, Playlist oder Show/Podcast suchen'},
 {provider:'tidal',iconSrc:'/admin/icons/providers/tidal.svg',icon:'T',desc:'media_wizard_tidal_desc',fallback:'Alben, Künstler und Playlists direkt aus TIDAL'},
 {provider:'tidal-ma',iconSrc:'/admin/icons/providers/tidal.svg',icon:'T',desc:'media_wizard_tidal_ma_desc',fallback:'Alben, Künstler und Playlists aus TIDAL'},
 {provider:'radio',iconSrc:'/admin/icons/providers/radio.svg',icon:'◍',desc:'media_wizard_radio_desc',fallback:'Webradio suchen oder Stream hinzufügen'}
];
function mediaWizardSource(provider){return MEDIA_WIZARD_SOURCES.find(source=>source.provider===provider)||null}
function providerIconSource(provider){return mediaWizardSource(provider)?.iconSrc||''}
function providerFallbackIcon(provider){return mediaWizardSource(provider)?.icon||String(provider||'?').slice(0,1).toUpperCase()}
function createProviderIcon(provider,className='provider-icon'){
 const wrap=document.createElement('span');wrap.className=className;wrap.title=mediaWizardProviderLabel(provider);
 const src=providerIconSource(provider);
 if(src){const img=document.createElement('img');img.src=src;img.alt='';img.loading='lazy';wrap.append(img)}else wrap.textContent=providerFallbackIcon(provider);
 return wrap
}
function adminArtworkPreviewURL(url,key=''){
 const value=String(url||'').trim();if(!value)return '';
 if(value.startsWith('/')||value.startsWith('data:'))return value;
 if(!/^https?:\/\//i.test(value))return value;
 const stable=String(key||value).trim()||value;
 return '/api/admin/artwork/preview?key='+encodeURIComponent(stable)+'&url='+encodeURIComponent(value)
}
function createAdminArtworkImage(url,key,provider,className='spotify-item-cover'){
 const src=adminArtworkPreviewURL(url,key);if(!src)return createProviderIcon(provider,'content-provider-icon');
 const img=document.createElement('img');if(className)img.className=className;img.src=src;img.alt='';img.loading='lazy';img.onerror=()=>img.replaceWith(createProviderIcon(provider,'content-provider-icon'));return img
}
// Podcast rows are intentionally one RSS feed each. Metadata is fetched once
// (without triggering episode downloads) and is never written as technical
// feed URLs into human-facing titles.
const podcastMetadataCache=new Map();
const podcastMetadataPending=new Map();
const podcastMetadataFailures=new Map();
function rememberPodcastMetadata(feedURL,data){
 const url=String(feedURL||'').trim();
 if(!url)return null;
 const meta={
  title:String(data?.title||data?.name||'').trim(),
  cover:String(data?.cover||'').trim()
 };
 if(meta.title||meta.cover)podcastMetadataCache.set(url,meta);
 return meta
}
function podcastMetadata(feedURL){return podcastMetadataCache.get(String(feedURL||'').trim())||null}
function persistPodcastTitleIfGeneric(row,title){
 if(!navAutosaveReady||row.collection||!title)return;
 const lang=activeContentLanguage(),labels=ensureLabels(row);
 const current=String(labels[lang]||'').trim();
 const generic=new Set(['','Podcast','Podcasts','New media','Neue Medienquelle','Neues Medium',
  t('new_media','Neue Medienquelle'),t('source_podcast','Podcast')]);
 if(!generic.has(current))return;
 labels[lang]=title;
 queueNavigationAutosave();
}
function ensurePodcastMetadata(feedURL,update){
 const url=String(feedURL||'').trim();
 if(!/^https?:\/\//i.test(url))return;
 const cached=podcastMetadata(url);
 if(cached){update(cached);return}
 if((podcastMetadataFailures.get(url)||0)>Date.now())return;
 let pending=podcastMetadataPending.get(url);
 if(!pending){
  pending=request('/api/admin/podcast/metadata?url='+encodeURIComponent(url))
   .then(data=>rememberPodcastMetadata(url,data))
   .catch(error=>{podcastMetadataFailures.set(url,Date.now()+60000);console.warn('Podcast metadata unavailable:',error);return null})
   .finally(()=>podcastMetadataPending.delete(url));
  podcastMetadataPending.set(url,pending)
 }
 void pending.then(meta=>{if(meta)update(meta)})
}
// ARD Sounds sources store a human-readable show title in labels when chosen
// through the wizard. Legacy rows may have only an ID/generic provider label.
// Resolve just those rows through a lightweight metadata-only API (not the
// paginated episode API), deduplicating requests and avoiding retry storms.
const ardSoundsShowMetadataCache=new Map();
const ardSoundsShowMetadataPending=new Map();
const ardSoundsShowMetadataFailures=new Map();
function ardSoundsIsGenericLabel(value,rowID=''){
 const name=String(value||'').trim();
 if(!name||name===rowID||/^(?:https?:\/\/|urn:)/i.test(name))return true;
 return new Set(['ARD Sounds','ARD Sounds (Audiothek)','New media','Neues Medium','Neue Medienquelle',
  t('new_media','Neue Medienquelle'),t('source_ard_sounds','ARD Sounds (Audiothek)')]).has(name)
}
function rememberARDSoundsShowMetadata(ref,data){
 const key=String(ref||'').trim();if(!key)return null;
 const meta={title:String(data?.title||'').trim(),cover:String(data?.cover||'').trim()};
 if(meta.title)ardSoundsShowMetadataCache.set(key,meta);
 return meta.title?meta:null
}
function ardSoundsRowTitle(row){
 const stored=String(labelFor(row.labels,row.id)||'').trim();
 if(!row.collection&&!ardSoundsIsGenericLabel(stored,row.id))return stored;
 return ardSoundsShowMetadataCache.get(String(row.source_ref||'').trim())?.title||''
}
function persistARDSoundsTitleIfGeneric(row,title){
 if(!navAutosaveReady||row.collection||!title)return;
 const current=String(labelFor(row.labels,row.id)||'').trim();
 if(!ardSoundsIsGenericLabel(current,row.id))return;
 ensureLabels(row)[activeContentLanguage()]=title;
 queueNavigationAutosave();
}
function ensureARDSoundsShowMetadata(ref,update){
 const key=String(ref||'').trim();
 if(!key)return;
 const cached=ardSoundsShowMetadataCache.get(key);
 if(cached){update(cached);return}
 if((ardSoundsShowMetadataFailures.get(key)||0)>Date.now())return;
 let pending=ardSoundsShowMetadataPending.get(key);
 if(!pending){
  pending=request('/api/admin/ard-sounds/show-metadata?ref='+encodeURIComponent(key))
   .then(data=>rememberARDSoundsShowMetadata(key,data))
   .catch(error=>{ardSoundsShowMetadataFailures.set(key,Date.now()+60000);console.warn('ARD Sounds show metadata unavailable:',error);return null})
   .finally(()=>ardSoundsShowMetadataPending.delete(key));
  ardSoundsShowMetadataPending.set(key,pending)
 }
 void pending.then(meta=>{if(meta)update(meta)})
}
function podcastAlreadyInCategory(category,feedURL,exceptRowID=''){
 const url=String(feedURL||'').trim();
 return !!url&&(category.rows||[]).some(row=>row.provider==='podcast'&&row.id!==exceptRowID&&String(row.source_ref||'').trim()===url)
}
function userMediaArtworkEndpoint(kind,id){
 return '/api/admin/media-artwork?kind='+encodeURIComponent(kind)+'&id='+encodeURIComponent(id)
}
function userMediaArtworkEditor(kind,id,provider='local-library',options={}){
 const box=document.createElement('div');box.className='user-media-artwork-editor';box.style.gridColumn='1/-1';
 const preview=document.createElement('div');preview.className='spotify-preview';
 const image=document.createElement('img');image.className='spotify-item-cover';image.alt='';image.hidden=true;
 const copy=document.createElement('div');copy.style.flex='1';
 const title=document.createElement('strong');title.textContent=options.title||t('user_artwork_title','Eigenes Cover');
 const state=document.createElement('small');state.className='hint';state.style.display='block';state.textContent=t('user_artwork_loading','Cover wird geladen …');
 copy.append(title,state);preview.append(image,copy);box.append(preview);
 const controls=document.createElement('div');controls.className='toolbar';
 const file=document.createElement('input');file.type='file';file.accept=options.accept||'image/png,image/jpeg,image/gif';file.hidden=true;
 const upload=document.createElement('button');upload.type='button';upload.textContent=options.upload||t('user_artwork_upload','Eigenes Cover hochladen');
 const remove=document.createElement('button');remove.type='button';remove.textContent=options.remove||t('user_artwork_remove','Eigenes Cover entfernen');remove.hidden=true;
 upload.onclick=()=>file.click();
 const refresh=async()=>{
  try{
   const data=await request(userMediaArtworkEndpoint(kind,id));
   const src=String(data.effective_cover||'').trim();
   image.hidden=!src;if(src)image.src=src+(src.includes('?')?'&':'?')+'_='+Date.now();
   remove.hidden=!data.has_custom;
   state.textContent=data.has_custom
    ?t('user_artwork_custom_active','Eigenes Cover ist aktiv und überschreibt das automatisch ermittelte Bild.')
    :t('user_artwork_fallback_active','Automatisches Cover ist aktiv.');
  }catch(error){state.textContent=error.message;image.hidden=true;remove.hidden=true}
 };
 file.onchange=async()=>{
  const selected=file.files?.[0];if(!selected)return;
  upload.disabled=true;remove.disabled=true;
  try{
   const form=new FormData();form.append('cover',options.prepare?await preparedArtwork(options.prepare,selected):selected);
   await request(userMediaArtworkEndpoint(kind,id),{method:'POST',body:form});
   message(t('user_artwork_saved','Eigenes Cover gespeichert.'));await refresh()
  }catch(error){message(error.message,true)}finally{upload.disabled=false;remove.disabled=false;file.value=''}
 };
 remove.onclick=async()=>{
  if(!window.confirm(t('user_artwork_remove_confirm','Eigenes Cover entfernen und wieder das automatische Bild verwenden?')))return;
  upload.disabled=true;remove.disabled=true;
  try{await request(userMediaArtworkEndpoint(kind,id),{method:'DELETE'});message(t('user_artwork_removed','Eigenes Cover entfernt.'));await refresh()}
  catch(error){message(error.message,true)}finally{upload.disabled=false;remove.disabled=false}
 };
 controls.append(file,upload,remove);box.append(controls);
 const hint=document.createElement('p');hint.className='hint';hint.textContent=options.hint||t('user_artwork_hint','PNG, JPEG oder GIF bis 5 MB. Das eigene Cover bleibt aktiv, bis du es wieder entfernst.');box.append(hint);
 void refresh();return box
}
async function preparedArtwork(prepare,file){
 try{return await prepare(file)}
 catch(_e){throw Error(t('category_picture_unreadable','Dieser Browser kann das Bild nicht öffnen. Bitte wähle ein anderes.'))}
}
function localMediaArtworkManager(row){
 const wrap=document.createElement('div');wrap.className='user-media-artwork-manager';wrap.style.gridColumn='1/-1';
 const heading=document.createElement('strong');heading.textContent=t('local_artwork_manager','Cover für lokale Alben und Ordner');wrap.append(heading);
 const hint=document.createElement('p');hint.className='hint';hint.textContent=t('local_artwork_manager_hint','Wähle einen lokalen Album-/Ordnerpfad und hinterlege optional ein eigenes Cover. Ohne eigenes Cover nutzt MuPiBox weiterhin cover.jpg/folder.jpg bzw. das automatisch gefundene Bild.');wrap.append(hint);
 const choices=[{value:'.',label:t('local_artwork_root','Medien-Stammordner')}].concat(localDirectories.map(directory=>({value:directory.path,label:directory.path})));
 let selected=(row.source_type==='path'&&row.source_ref&&choices.some(choice=>choice.value===row.source_ref))?row.source_ref:choices[0].value;
 const holder=document.createElement('div');holder.style.marginTop='8px';
 const select=labeledSelect(selected,value=>{selected=value;holder.replaceChildren(userMediaArtworkEditor('local-directory',selected,'local-library'))},t('user_artwork_local_target','Album / Ordner'),choices);
 wrap.append(select,holder);holder.append(userMediaArtworkEditor('local-directory',selected,'local-library'));return wrap
}
function localMediaToolPanels(row){
 const panels=document.createElement('div');panels.className='local-media-tool-panels';
 const state=expandedLocalMediaTools.get(row)||{cover:false,upload:false};
 expandedLocalMediaTools.set(row,state);
 const panel=(key,title,createContent)=>{
  const details=document.createElement('details');details.className='local-media-tool';
  const summary=document.createElement('summary');summary.textContent=title;
  details.append(summary);
  details.open=!!state[key];
  if(details.open)details.append(createContent());
  details.addEventListener('toggle',()=>{
   state[key]=details.open;
   if(details.open&&details.children.length===1)details.append(createContent());
  });
  return details;
 };
 panels.append(
  panel('cover',t('local_artwork_manager','Cover für lokale Alben und Ordner'),()=>localMediaArtworkManager(row)),
  panel('upload',t('local_upload_title','Audiodateien hochladen'),()=>localMediaUploadPanel(row.source_type==='path'?row.source_ref:'',null,row.source_type==='path'?row.source_ref:''))
 );
 return panels;
}
function mediaWizardProviderLabel(provider){
 const entry=providerCatalog[provider];return t(entry?.label||'media_source',provider)
}
function closeMediaWizard(){
 document.querySelector('.media-wizard-backdrop')?.remove()
}
async function createMediaFromWizard(provider,categoryID,picked=null,{stayOpen=false,mixedParentID=''}={}){
 if(!providerEnabledForContent(provider))throw new Error(t('media_wizard_provider_disabled','Dieser Provider ist deaktiviert. Aktiviere ihn zuerst unter Provider & Dienste.'));
 const category=navigation.categories.find(item=>item.id===categoryID);
 if(!category)throw new Error(t('media_wizard_category_required','Bitte eine Zielkategorie auswählen.'))
 const mixedParent=mixedParentID?(category.rows||[]).find(row=>row.id===mixedParentID&&row.provider==='mixed-collection'):null;
 if(mixedParentID&&(!mixedParent || (provider==='mixed-collection' && mixedNestingDepth(category,mixedParentID)>=8)))throw new Error(t('mixed_parent_invalid','Gemischte Sammlung nicht gefunden oder maximale Verschachtelung erreicht.'));
;
 if(provider==='podcast'&&podcastAlreadyInCategory(category,picked?.source_ref)){
  throw new Error(t('podcast_duplicate','Dieser Podcast ist in dieser Kategorie bereits vorhanden.'))
 }
 if(provider==='podcast'&&picked)rememberPodcastMetadata(picked.source_ref,{title:picked.name||picked.title,cover:picked.cover});
 const language=activeContentLanguage();idCounter++;
 const savedProvider=provider==='tidal-ma'?'music-assistant':provider;
 const catalog=providerCatalog[provider]||providerCatalog['local-library'];
 const pickedName=String(
  picked?.provider_name||picked?.name||picked?.title||picked?.label||picked?.display_name||''
 ).trim();
 let sourceType=picked?.source_type??(catalog.types[0]||'');
 let sourceRef=picked?.source_ref??(provider==='resume-list'?'10':'');
 if(['spotify','radio','jellyfin','music-assistant','tidal-ma','audiobookshelf','piano','tonstudio','games','coloring-book','gallery','random-playback'].includes(provider)){sourceType='';sourceRef=''}
 const row={
  id:'media-'+Date.now()+'-'+idCounter,
  labels:{[language]:pickedName||t('new_media','Neue Medienquelle')},
  provider:savedProvider,
  source_type:sourceType,
  source_ref:sourceRef,
  sort_mode:'manual',
  display_mode:'inherit',
  collection:provider==='mixed-collection'||!!(mixedParent&&provider==='local-library'&&sourceType==='path'),
  offline_cache_mode:'off',
  child_offline_downloads:false
 };
 category.rows=category.rows||[];category.rows.push(row);
 if(mixedParent){
  mixedParent.source_type='rows';
  mixedParent.source_ref=JSON.stringify([...mixedSelectedRows(mixedParent),row.id]);
  expandedMedia.add(mixedParent);
 }
 if(!await saveNavigationPending())throw new Error(t('content_autosave_failed','Medienquelle konnte nicht gespeichert werden. Bitte erneut versuchen.'));
 const savedCategory=navigation.categories.find(item=>item.id===categoryID);
 const savedRow=savedCategory?.rows?.find(item=>item.id===row.id);
 if(!savedCategory||!savedRow)throw new Error(t('media_wizard_save_failed','Medienquelle konnte nicht gespeichert werden.'));
 if(picked&&provider==='spotify'){
  await request('/api/admin/spotify/content',{method:'POST',body:JSON.stringify({
   row_id:savedRow.id,provider_type:picked.provider_type,provider_id:picked.provider_id,
   provider_uri:picked.provider_uri,provider_name:picked.provider_name,display_name:picked.provider_name,
   cover:picked.cover||''
  })})
 }else if(picked&&(savedProvider==='jellyfin'||savedProvider==='music-assistant')){
  await request('/api/admin/external/'+savedProvider+'/content',{method:'POST',body:JSON.stringify({
   row_id:savedRow.id,media_type:picked.media_type,provider_id:picked.provider_id,
   provider_uri:picked.provider_uri,source:picked.source||'',name:picked.name,
   subtitle:picked.subtitle||'',cover:picked.cover||''
  })})
 }else if(picked&&provider==='audiobookshelf'){
  await request('/api/admin/audiobookshelf/content',{method:'POST',body:JSON.stringify({row_id:savedRow.id,book_id:picked.provider_id})})
 }else if(picked&&provider==='radio'&&picked.stream_url){
  await request('/api/admin/radio/stations',{method:'POST',body:JSON.stringify({
   row_id:savedRow.id,
   name:picked.name||picked.display_name||picked.stream_url,
   display_name:picked.display_name||picked.name||picked.stream_url,
   stream_url:picked.stream_url,
   cover:picked.cover||picked.cover_preview||''
  })})
 }
 expandedCategories.add(savedCategory);expandedMedia.add(savedRow);
 renderNavigation();await refreshContentStorage();if(!stayOpen)closeMediaWizard();
 message(picked?t('media_wizard_added','Medienquelle wurde hinzugefügt.'):t('media_wizard_created','Medienquelle angelegt. Wähle jetzt den gewünschten Inhalt aus.'));
 if(!stayOpen)requestAnimationFrame(()=>document.querySelector('[data-media-row-id="'+row.id+'"]')?.scrollIntoView({behavior:'smooth',block:'center'}))
}
function bindSpotifyWizardSearch(ui,{isCurrent,setPicked,resultLine}){
 let revision=0;
 const invalidate=()=>{revision++;setPicked(null);ui.results.replaceChildren();ui.status.hidden=true;ui.button.disabled=false};
 ui.input.maxLength=2048;
 ui.input.oninput=invalidate;
 const run=async()=>{
  const query=ui.input.value.trim(),ticket=++revision;
  setPicked(null);ui.results.replaceChildren();ui.status.hidden=false;
  const direct=/^(?:https?:\/\/|spotify:|(?:open\.)?spotify\.com\/)/i.test(query);
  if(!direct&&query.length<3){ui.status.textContent=t('media_wizard_search_min_count','Bitte mindestens {count} Zeichen eingeben.').replace('{count}',3);return}
  const current=()=>ticket===revision&&isCurrent();
  ui.button.disabled=true;ui.status.textContent=t('external_search_running','Suche läuft …');
  try{
   const url=/^(?:open\.)?spotify\.com\//i.test(query)?'https://'+query:query;
   const data=direct
    ?await request('/api/admin/spotify/resolve',{method:'POST',body:JSON.stringify({url})})
    :await request('/api/admin/spotify/search?q='+encodeURIComponent(query));
   if(!current())return;
   const items=direct?[data]:(data.items||[]);
   ui.status.textContent=items.length?t('spotify_search_results','{count} Treffer').replace('{count}',items.length):t('external_search_empty','Keine passenden Inhalte gefunden.');
   items.forEach(item=>{
    const line=resultLine(item.provider_name||item.provider_id,[item.subtitle||'',item.provider_type||''].filter(Boolean).join(' · '),item.cover||'',item);
    ui.results.append(line);
    if(direct)setPicked(item,line);
   });
  }catch(error){
   if(current())ui.status.textContent=error.message||t('external_search_error','Suche fehlgeschlagen.');
  }finally{if(current())ui.button.disabled=false}
 };
 ui.button.onclick=run;
 ui.input.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();if(!ui.button.disabled)void run()}};
}

async function openAddMediaWizard(preselectedCategoryID='',preselectedProvider='',mixedParentID=''){
 closeMediaWizard();
 // Always refresh provider activation immediately before building the
 // source picker. Admin tabs can stay open for hours (or another tab can
 // change provider state), so the in-memory settings snapshot is not
 // authoritative enough for this dialog.
 try{
  const [freshSettings,freshNAS]=await Promise.all([
   request('/api/admin/settings'),
   request('/api/admin/nas/sources').catch(()=>({sources:nasSources||[]}))
  ]);
  if(freshSettings)settings=freshSettings;
  nasSources=freshNAS?.sources||[];
  await refreshAdminIntegrations();
 }catch(error){
  console.warn('Could not refresh provider state before opening media wizard:',error)
 }
 if(!navigation.categories.length){
  const language=activeContentLanguage();idCounter++;
  const category={id:'category-'+Date.now()+'-'+idCounter,labels:{[language]:t('media_wizard_default_category','Meine Medien')},rows:[],sort_mode:'alpha_asc'};
  navigation.categories.push(category);preselectedCategoryID=category.id
 }

 const overlay=document.createElement('div');overlay.className='media-wizard-backdrop';
 const dialog=document.createElement('section');dialog.className='media-wizard';dialog.setAttribute('role','dialog');dialog.setAttribute('aria-modal','true');
 const head=document.createElement('div');head.className='media-wizard-head';
 const heading=document.createElement('div');const title=document.createElement('h2');title.textContent=t('media_wizard_title','Medienquelle hinzufügen');
 const intro=document.createElement('p');intro.textContent=t('media_wizard_intro','Quelle wählen, Zielkategorie festlegen und direkt konfigurieren. Technische Details bleiben unter „Erweitert“.');heading.append(title,intro);
 const close=document.createElement('button');close.type='button';close.className='media-wizard-close';close.textContent='×';close.title=t('cancel','Abbrechen');close.onclick=closeMediaWizard;head.append(heading,close);

 const target=document.createElement('label');target.className='media-wizard-target';
 const targetLabel=document.createElement('span');targetLabel.textContent=t('media_wizard_target','In Kategorie');
 const categorySelect=document.createElement('select');
 const fillCategories=()=>{
  const current=categorySelect.value||preselectedCategoryID;
  categorySelect.replaceChildren();
  navigation.categories.forEach(category=>{const option=document.createElement('option');option.value=category.id;option.textContent=labelFor(category.labels,category.id);categorySelect.append(option)});
  if(current&&navigation.categories.some(category=>category.id===current))categorySelect.value=current
 };
 fillCategories();
 const mixedTarget= mixedParentID?navigation.categories.flatMap(category=>(category.rows||[]).filter(row=>row.id===mixedParentID&&row.provider==='mixed-collection').map(row=>({category,row}))).find(Boolean):null;
 if(mixedParentID&&!mixedTarget){message(t('mixed_parent_invalid','Gemischte Sammlung nicht gefunden.'),true);return}
 if(mixedTarget){
  categorySelect.value=mixedTarget.category.id;
  categorySelect.disabled=true;
 }
 const newCategory=document.createElement('button');newCategory.type='button';newCategory.textContent=t('media_wizard_new_category','＋ Neue Kategorie');
 newCategory.onclick=()=>{
  const name=window.prompt(t('media_wizard_category_name','Name der neuen Kategorie'),t('new_category','Neue Kategorie'));if(!name)return;
  const language=activeContentLanguage();idCounter++;const category={id:'category-'+Date.now()+'-'+idCounter,labels:{[language]:name.trim()||t('new_category','Neue Kategorie')},rows:[],sort_mode:'alpha_asc'};
  navigation.categories.push(category);preselectedCategoryID=category.id;fillCategories();queueNavigationAutosave()
 };
 if(mixedTarget)newCategory.hidden=true;
 const targetRow=document.createElement('div');targetRow.className='media-wizard-target-row';target.append(targetLabel,targetRow);targetRow.append(categorySelect,newCategory);
 if(mixedTarget){
  const hint=document.createElement('small');hint.className='hint';
  hint.textContent=t('mixed_wizard_direct_hint','Neues Medium wird direkt in „{name}“ eingefügt.').replace('{name}',labelFor(mixedTarget.row.labels,mixedTarget.row.id));
  target.append(hint)
 }

 const sourceTitle=document.createElement('strong');sourceTitle.className='media-wizard-source-title';sourceTitle.textContent=t('media_wizard_source','Medienquelle auswählen');
 const sourceHint=document.createElement('p');sourceHint.className='hint';sourceHint.textContent=t('media_wizard_pick_hint','Jede Quelle wird hier vollständig eingerichtet: Suche, Auswahl oder optional direkte URL.');
 const sources=document.createElement('div');sources.className='media-wizard-sources';
 const details=document.createElement('div');details.className='media-wizard-provider-details';details.hidden=true;

 const actions=document.createElement('div');actions.className='media-wizard-actions';
 const cancel=document.createElement('button');cancel.type='button';cancel.textContent=t('cancel','Abbrechen');cancel.onclick=closeMediaWizard;
 const add=document.createElement('button');add.type='button';add.className='primary';add.disabled=true;add.textContent=t('media_wizard_continue','Medienquelle anlegen');
 const addAnother=document.createElement('button');addAnother.type='button';
 addAnother.textContent=t('podcast_add_another','Hinzufügen & weiteren Podcast suchen');
 addAnother.hidden=true;
 actions.append(cancel,addAnother,add);

 let selectedProvider='',selectedPicked=null,busy=false;
 const setCreateEnabled=()=>{
  add.disabled=busy||!selectedProvider||!categorySelect.value||!selectedPicked;
  addAnother.hidden=selectedProvider!=='podcast';
  addAnother.disabled=add.disabled;
 };

 const setPicked=(picked,line=null)=>{
  selectedPicked=picked||null;
  details.querySelectorAll('.media-wizard-result.selected').forEach(item=>item.classList.remove('selected'));
  if(line)line.classList.add('selected');
  setCreateEnabled()
 };
 const sectionTitle=(label,hint='')=>{
  const wrap=document.createElement('div');wrap.className='media-wizard-detail-head';
  const strong=document.createElement('strong');strong.textContent=label;wrap.append(strong);
  if(hint){const p=document.createElement('p');p.className='hint';p.textContent=hint;wrap.append(p)}
  return wrap
 };
 const previewCover=(cover,picked)=>{
  const value=String(cover||'').trim();if(!value)return '';
  if(value.startsWith('/')||value.startsWith('data:'))return value;
  if(!/^https?:\/\//i.test(value))return value;
  const stable=[selectedProvider,picked?.provider_id,picked?.id,picked?.asin,picked?.feed_url,picked?.stream_url,picked?.provider_uri,picked?.title,picked?.name].filter(Boolean).join(':')||value;
  return '/api/admin/artwork/preview?key='+encodeURIComponent(stable)+'&url='+encodeURIComponent(value)
 };
 const resultLine=(name,meta,cover,picked)=>{
  const line=document.createElement('button');line.type='button';line.className='media-wizard-result media-wizard-result-button';
  if(cover){const img=document.createElement('img');img.src=previewCover(cover,picked);img.alt='';img.loading='lazy';img.onerror=()=>img.replaceWith(createProviderIcon(selectedProvider,'media-wizard-result-provider-icon'));line.append(img)}
  else line.append(createProviderIcon(selectedProvider,'media-wizard-result-provider-icon'));
  const text=document.createElement('div');const strong=document.createElement('strong');strong.textContent=name||'—';
  const small=document.createElement('small');small.textContent=meta||'';text.append(strong,small);
  const check=document.createElement('span');check.className='media-wizard-result-check';check.textContent='✓';
  line.append(text,check);line.onclick=()=>setPicked(picked,line);return line
 };
 const labeledTextInput=(label,placeholder='',type='text')=>{
  const field=document.createElement('label');field.className='media-wizard-inline-field';
  const span=document.createElement('span');span.textContent=label;
  const input=document.createElement('input');input.type=type;input.maxLength=2048;input.placeholder=placeholder;
  field.append(span,input);return {field,input}
 };
 const searchBlock=(placeholder,buttonLabel)=>{
  const block=document.createElement('div');block.className='media-wizard-search-block';
  const row=document.createElement('div');row.className='spotify-resolve-row';
  const input=document.createElement('input');input.type='search';input.maxLength=160;input.placeholder=placeholder;
  const button=document.createElement('button');button.type='button';button.textContent=buttonLabel;
  row.append(input,button);
  const status=document.createElement('p');status.className='hint';status.hidden=true;
  const results=document.createElement('div');results.className='media-wizard-results';
  block.append(row,status,results);return {block,input,button,status,results}
 };
 const runRemoteSearch=async config=>{
  const query=config.ui.input.value.trim(),min=config.min||2;
  if(query.length<min){config.ui.status.hidden=false;config.ui.status.textContent=t('media_wizard_search_min_count','Bitte mindestens {count} Zeichen eingeben.').replace('{count}',min);config.ui.results.replaceChildren();return}
  config.ui.button.disabled=true;config.ui.status.hidden=false;config.ui.status.textContent=t('external_search_running','Suche läuft …');config.ui.results.replaceChildren();setPicked(null);
  try{
   const data=await request(config.endpoint(query)),items=data.items||[];
   config.ui.status.textContent=items.length?t('spotify_search_results','{count} Treffer').replace('{count}',items.length):t('external_search_empty','Keine passenden Inhalte gefunden.');
   items.forEach(item=>{
    const normalized=config.normalize(item);
    config.ui.results.append(resultLine(normalized.name,normalized.meta,normalized.cover,normalized.picked))
   })
  }catch(error){config.ui.status.textContent=error.message||t('external_search_error','Suche fehlgeschlagen.');message(error.message,true)}
  finally{config.ui.button.disabled=false}
 };

 const renderProviderDetails=async provider=>{
  details.replaceChildren();details.hidden=false;selectedPicked=null;setCreateEnabled();

  if(provider==='mixed-collection'){
   details.append(sectionTitle(t('mixed_wizard_title','Gemischte Sammlung'),
    t('mixed_wizard_hint','Füge zuerst die gewünschten Medienquellen in dieser Kategorie hinzu. Wähle anschließend hier, welche unter einem gemeinsamen Cover erscheinen.')));
   const targetCategory=navigation.categories.find(category=>category.id===categorySelect.value);
   const choices=(targetCategory?.rows||[]).filter(row=>!mixedGroupedRowIDs(targetCategory).has(row.id) && (!mixedParentID || (row.id!==mixedParentID && !mixedContainsRow(targetCategory,row.id,mixedParentID) && (row.provider!=='mixed-collection' || mixedNestingDepth(targetCategory,mixedParentID)+mixedNestingDepth(targetCategory,row.id)<=8))));
   const name=labeledTextInput(t('collection_name','Sammlungsname'),t('mixed_name_example','z. B. Nemos Abenteuer'));
   name.input.maxLength=160;details.append(name.field);
   const selection=document.createElement('div');selection.className='media-wizard-results';
   const pickedIDs=[];
   const update=()=>setPicked(name.input.value.trim()?
    {name:name.input.value.trim(),source_type:'rows',source_ref:JSON.stringify(pickedIDs)}:null);
   name.input.oninput=update;
   if(!choices.length){
    const hint=document.createElement('p');hint.className='hint';
    hint.textContent=t('mixed_empty','Du kannst die Sammlung jetzt ohne Medien anlegen und sie anschließend direkt unter der Sammlung hinzufügen.');
    details.append(hint);
   }
   choices.forEach(row=>{
    const line=document.createElement('label');line.className='media-wizard-inline-field';
    const checkbox=document.createElement('input');checkbox.type='checkbox';
    const text=document.createElement('span');text.textContent=mediaRowChoiceName(row);
    checkbox.onchange=()=>{const index=pickedIDs.indexOf(row.id);if(checkbox.checked&&index<0)pickedIDs.push(row.id);else if(!checkbox.checked&&index>=0)pickedIDs.splice(index,1);update()};
    line.append(checkbox,text);selection.append(line);
   });
   details.append(selection);return
  }

  if(provider==='tonstudio'){
   details.append(sectionTitle(t('source_tonstudio','Tonstudio'),t('media_wizard_tonstudio_desc','Stimme aufnehmen, Auftritte verstärken und zur Musik singen.')));
   setPicked({name:t('source_tonstudio','Tonstudio'),source_type:'',source_ref:''});return
  }
  if(provider==='gallery'){
   details.append(sectionTitle(t('media_wizard_gallery_title','Fotogalerie'),t('media_wizard_gallery_hint','Zeigt Fotoalben aus lokalen und NAS-Ordnern.')));
   setPicked({name:t('source_gallery','Fotogalerie'),source_type:'',source_ref:''});return
  }
  if(provider==='random-playback'){
   // Surprise Play is a self-contained launcher like Piano or Gallery.
   // It does not require a catalog search or a secondary media selection.
   details.append(sectionTitle(t('random_playback_title','Zufallswiedergabe'),
    t('random_playback_description','Startet zufällig Musik oder Hörspiele aus den ausgewählten Audioquellen.')));
   setPicked({name:t('random_playback_title','Zufallswiedergabe'),source_type:'',source_ref:''});return
  }

  if(provider==='local-library'){
   details.append(sectionTitle(t('media_wizard_local_title','Lokale Medien auswählen'),t('media_wizard_local_hint','Gesamte Bibliothek verwenden oder direkt einen Unterordner wählen.')));
   const field=document.createElement('label');field.className='media-wizard-inline-field';
   const span=document.createElement('span');span.textContent=t('media_wizard_local_location','Bibliothek / Ordner');
   const select=document.createElement('select');
   const whole=document.createElement('option');whole.value='';whole.textContent=t('type_library','Gesamte Bibliothek');select.append(whole);
   localDirectories.forEach(directory=>{const option=document.createElement('option');option.value=directory.path;option.textContent=directory.path;select.append(option)});
   field.append(span,select);details.append(field);
   const update=()=>setPicked({name:select.value?(localDirectories.find(d=>d.path===select.value)?.name||select.value):t('source_local','Lokale Medien'),source_type:select.value?'path':'library',source_ref:select.value});
   const uploader=localMediaUploadPanel(select.value,value=>{
    if(!Array.from(select.options).some(option=>option.value===value)){
     const option=document.createElement('option');option.value=value;option.textContent=value;select.append(option)
    }
    select.value=value;update()
   });
   select.onchange=()=>{update();uploader.setFolder(select.value)};
   details.append(uploader);update();return
  }

  if(provider==='nas-library'){
   details.append(sectionTitle(t('media_wizard_nas_title','NAS-Quelle auswählen'),t('media_wizard_nas_hint','Verwendet eine unter Provider & Dienste konfigurierte NAS-Medienquelle.')));
   if(!nasSources.length){
    const empty=document.createElement('div');empty.className='content-editor-empty';empty.textContent=t('media_wizard_nas_empty','Noch keine NAS-Medienquelle konfiguriert.');
    const setup=document.createElement('button');setup.type='button';setup.textContent=t('media_wizard_nas_setup','NAS konfigurieren');setup.onclick=()=>{closeMediaWizard();navigateAdmin('providers','nas')};
    details.append(empty,setup);return
   }
   const field=document.createElement('label');field.className='media-wizard-inline-field';const span=document.createElement('span');span.textContent=t('media_wizard_nas_source','NAS-Medienquelle');
   const select=document.createElement('select');nasSources.forEach(source=>{const option=document.createElement('option');option.value=source.ref;option.textContent=nasSourceDisplayLabel(source)+(source.available?'':' · '+t('offline','Offline'));select.append(option)});
   field.append(span,select);details.append(field);
   const help=document.createElement('small');help.className='hint';
   const update=()=>{
    const source=nasSources.find(item=>item.ref===select.value);
    help.textContent=source?.filtered_parent
     ?t('media_wizard_nas_filtered_parent','Streams only the NAS subfolders checked under Providers & Services. Unchecked folders stay hidden; nothing is copied locally.')
     :t('media_wizard_nas_stream_hint','Streams directly from the NAS. Local copying is configured separately.');
    setPicked(source?{name:nasSourceDisplayLabel(source),source_type:'path',source_ref:source.ref}:null)
   };
   details.append(help);select.onchange=update;update();return
  }

  if(provider==='audible'){
   details.append(sectionTitle(t('media_wizard_audible_title','Audible-Bibliothek'),t('media_wizard_audible_hint','Suche in den synchronisierten Hörbüchern und wähle eines aus.')));
   if(!audibleBooks.length)await loadAudibleLibrary();
   const ui=searchBlock(t('media_wizard_audible_placeholder','Hörbuch oder Autor suchen …'),t('media_wizard_filter','Filtern'));
   details.append(ui.block);
   const render=()=>{
    const query=ui.input.value.trim().toLocaleLowerCase(locale);
    const items=audibleBooks.filter(book=>!query||[book.title,...(book.authors||[])].join(' ').toLocaleLowerCase(locale).includes(query)).slice(0,40);
    ui.results.replaceChildren();ui.status.hidden=false;ui.status.textContent=items.length?t('spotify_search_results','{count} Treffer').replace('{count}',items.length):t('external_search_empty','Keine passenden Inhalte gefunden.');
    items.forEach(book=>ui.results.append(resultLine(book.title,(book.authors||[]).join(', '),audiblePreviewCover(book),{name:book.title,source_type:'book',source_ref:book.asin,cover:book.cover||''})))
   };
   ui.button.onclick=render;ui.input.oninput=render;render();return
  }

  if(provider==='resume-list'){
   details.append(sectionTitle(t('media_wizard_resume_title','Fortsetzen / Resume'),t('media_wizard_resume_hint','Zeigt zuletzt begonnene, noch nicht beendete Medien. Du bestimmst nur, wie viele Einträge angezeigt werden.')));
   const field=document.createElement('label');field.className='media-wizard-inline-field';
   const span=document.createElement('span');span.textContent=t('resume_limit','Anzahl der Einträge (1–100)');
   const input=document.createElement('input');input.type='number';input.min='1';input.max='100';input.step='1';input.value='10';
   field.append(span,input);details.append(field);
   const update=()=>{const value=Math.max(1,Math.min(100,Number(input.value)||10));setPicked({name:t('media_wizard_resume_name','Fortsetzen'),source_type:'limit',source_ref:String(value)})};
   input.oninput=update;update();return
  }

  if(provider==='spotify'){
   details.append(sectionTitle(t('media_wizard_spotify_search','Spotify suchen oder Link einfügen'),t('media_wizard_spotify_link_hint','Name suchen oder einen Spotify-Link / eine Spotify-URI einfügen. Links werden direkt erkannt und ausgewählt.')));
   const ui=searchBlock(t('media_wizard_spotify_link_placeholder','Name, https://open.spotify.com/playlist/… oder spotify:playlist:…'),t('media_wizard_search_button','Suchen'));
   details.append(ui.block);
   bindSpotifyWizardSearch(ui,{isCurrent:()=>selectedProvider==='spotify'&&ui.block.isConnected,setPicked,resultLine});
   requestAnimationFrame(()=>ui.input.focus());return
  }

  if(provider==='tidal'){
   details.append(sectionTitle(t('media_wizard_search','Inhalt suchen'),t('media_wizard_search_choose','Suche starten und anschließend einen Treffer auswählen.')));
   const mine=document.createElement('button');mine.type='button';mine.className='tidal-mine';mine.textContent=t('tidal_app_mine','Meine Musik');
   mine.onclick=()=>setPicked({name:t('tidal_app_mine','Meine Musik'),source_type:'library',source_ref:'mine'});
   const ui=searchBlock(t('media_wizard_ma_placeholder','Künstler, Album, Titel oder Playlist suchen …'),t('media_wizard_search_button','Suchen'));details.append(mine,ui.block);
   const kinds={album:t('tidal_app_album','Album'),artist:t('tidal_app_artist','Künstler'),playlist:t('tidal_app_playlist','Playlist')};
   const run=()=>runRemoteSearch({
    ui,endpoint:q=>'/api/admin/tidal/app/search?q='+encodeURIComponent(q),
    normalize:item=>({name:item.name,meta:[item.artist||'',kinds[item.type]||item.type].filter(Boolean).join(' · '),cover:item.cover||'',picked:{name:item.name,source_type:item.type,source_ref:item.id,cover:item.cover||''}})
   });
   ui.button.onclick=run;ui.input.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();run()}};requestAnimationFrame(()=>ui.input.focus());return
  }

  if(provider==='audiobookshelf'){
   details.append(sectionTitle(t('media_wizard_search','Inhalt suchen'),t('media_wizard_search_choose','Suche starten und anschließend einen Treffer auswählen.')));
   const ui=searchBlock(t('abs_content_placeholder','Hörbuch oder Autor suchen …'),t('media_wizard_search_button','Suchen'));details.append(ui.block);
   const run=()=>runRemoteSearch({
    ui,endpoint:q=>'/api/admin/audiobookshelf/search?q='+encodeURIComponent(q),
    normalize:item=>({name:item.name||item.provider_id,meta:item.subtitle||'',cover:item.cover||'',picked:item})
   });
   ui.button.onclick=run;ui.input.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();run()}};requestAnimationFrame(()=>ui.input.focus());return
  }

  if(provider==='jellyfin'||provider==='music-assistant'||provider==='tidal-ma'){
   const placeholders={
    spotify:t('media_wizard_spotify_placeholder','Künstler, Album, Playlist oder Show/Podcast suchen …'),
    jellyfin:t('media_wizard_jellyfin_placeholder','Film, Serie, Album oder Titel suchen …'),
    'music-assistant':t('media_wizard_ma_placeholder','Künstler, Album, Titel oder Playlist suchen …'),
    'tidal-ma':t('media_wizard_ma_placeholder','Künstler, Album, Titel oder Playlist suchen …'),
   };
   details.append(sectionTitle(t('media_wizard_search','Inhalt suchen'),t('media_wizard_search_choose','Suche starten und anschließend einen Treffer auswählen.')));
   const ui=searchBlock(placeholders[provider],t('media_wizard_search_button','Suchen'));details.append(ui.block);
   if(provider==='music-assistant')details.append(maLibraryPicker({t,request,
    line:(name,meta,picked)=>resultLine(name,meta,'',picked),
    // The counts arrive later: a choice made in the meantime is taken back
    // with its line, a search result stays chosen.
    changed:()=>{if(selectedPicked?.media_type==='library')setPicked(null)}
   }).block);
   const run=()=>runRemoteSearch({
    ui,min:provider==='spotify'?3:2,
    endpoint:q=>provider==='tidal-ma'?'/api/admin/tidal/music-assistant/search?q='+encodeURIComponent(q):provider==='spotify'?'/api/admin/spotify/search?q='+encodeURIComponent(q):'/api/admin/external/'+provider+'/search?q='+encodeURIComponent(q),
    normalize:item=>({
     name:item.provider_name||item.name||item.provider_id,
     meta:[item.subtitle||'',item.provider_type||item.media_type||''].filter(Boolean).join(' · '),
     cover:item.cover||item.artwork_url||'',
     picked:item
    })
   });
   ui.button.onclick=run;ui.input.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();run()}};requestAnimationFrame(()=>ui.input.focus());return
  }

  if(provider==='podcast'){
   details.append(sectionTitle(t('media_wizard_podcast_title','Podcast suchen'),t('media_wizard_podcast_hint','Suche bequem über Apple Podcasts. Alternativ kannst du darunter direkt eine RSS-Feed-URL angeben.')));
   const ui=searchBlock(t('apple_podcasts_search_placeholder','Podcast suchen …'),t('media_wizard_search_button','Suchen'));details.append(ui.block);
   const run=()=>runRemoteSearch({
    ui,min:3,endpoint:q=>'/api/admin/apple-podcasts/search?q='+encodeURIComponent(q)+'&country='+(locale==='en'?'US':'DE'),
    normalize:item=>({
     name:item.title||item.feed_url,
     meta:[item.author||'',item.genre||'',item.episode_count?t('apple_podcasts_episode_count','{count} Folgen').replace('{count}',item.episode_count):''].filter(Boolean).join(' · '),
     cover:item.cover||'',
     picked:{name:item.title||item.feed_url,source_type:'feed',source_ref:item.feed_url,cover:item.cover||''}
    })
   });
   ui.button.onclick=run;ui.input.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();run()}};
   const divider=document.createElement('div');divider.className='media-wizard-or';divider.textContent=t('media_wizard_or_url','oder URL optional');
   const url=labeledTextInput(t('podcast_feed_url','RSS-Feed-URL (optional)'),'https://…/feed.xml','url');
   const use=document.createElement('button');use.type='button';use.textContent=t('media_wizard_use_url','URL übernehmen');
   const urlStatus=document.createElement('p');urlStatus.className='hint';urlStatus.hidden=true;
   use.onclick=async()=>{
    const value=url.input.value.trim();if(!value){setPicked(null);return}
    use.disabled=true;urlStatus.hidden=false;urlStatus.textContent=t('media_wizard_url_checking','URL wird geprüft …');
    try{const feed=await request('/api/podcast/feed?url='+encodeURIComponent(value));setPicked({name:feed.title||value,source_type:'feed',source_ref:value,cover:feed.cover||''});urlStatus.textContent=t('media_wizard_url_ready','Feed erkannt: {name}').replace('{name}',feed.title||value)}
    catch(error){setPicked(null);urlStatus.textContent=error.message;message(error.message,true)}
    finally{use.disabled=false}
   };
   details.append(divider,url.field,use,urlStatus);requestAnimationFrame(()=>ui.input.focus());return
  }

  if(provider==='ard-sounds'){
   details.append(sectionTitle(t('media_wizard_ard_title','ARD Sounds durchsuchen'),t('media_wizard_ard_hint','Sendung oder Podcast suchen. Alternativ kannst du einen ARD-Sounds-Link oder eine URN direkt angeben.')));
   const ui=searchBlock(t('ard_sounds_search_placeholder','Sendung oder Podcast suchen …'),t('media_wizard_search_button','Suchen'));details.append(ui.block);
   const run=()=>runRemoteSearch({
    ui,min:3,endpoint:q=>'/api/admin/ard-sounds/search?q='+encodeURIComponent(q),
    normalize:item=>({
     name:item.title||item.id,
     meta:[item.publisher||'',item.episode_count?t('ard_sounds_episode_count','{count} Folgen').replace('{count}',item.episode_count):''].filter(Boolean).join(' · '),
     cover:item.cover||'',
     picked:{name:item.title||item.id,source_type:'show',source_ref:item.id,cover:item.cover||''}
    })
   });
   ui.button.onclick=run;ui.input.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();run()}};
   const divider=document.createElement('div');divider.className='media-wizard-or';divider.textContent=t('media_wizard_or_url','oder URL optional');
   const ref=labeledTextInput(t('ard_sounds_show_reference','ARD-Sounds-Link / URN (optional)'),'https://www.ardsounds.de/… oder urn:ard:show:…');
   const use=document.createElement('button');use.type='button';use.textContent=t('media_wizard_use_url','URL übernehmen');
   const status=document.createElement('p');status.className='hint';status.hidden=true;
   use.onclick=async()=>{
    const value=ref.input.value.trim();if(!value){setPicked(null);return}
    use.disabled=true;status.hidden=false;status.textContent=t('media_wizard_url_checking','Quelle wird geprüft …');
    try{const show=await request('/api/ard-sounds/show?ref='+encodeURIComponent(value));setPicked({name:show.title||value,source_type:'show',source_ref:show.parent_id||value,cover:show.cover||''});status.textContent=t('media_wizard_url_ready','Quelle erkannt: {name}').replace('{name}',show.title||value)}
    catch(error){setPicked(null);status.textContent=error.message;message(error.message,true)}
    finally{use.disabled=false}
   };
   details.append(divider,ref.field,use,status);requestAnimationFrame(()=>ui.input.focus());return
  }

  if(provider==='radio'){
   details.append(sectionTitle(t('media_wizard_radio_title','Webradio suchen'),t('media_wizard_radio_hint','Sender über Radio Browser suchen. Alternativ kannst du darunter direkt einen Stream-Link eintragen.')));
   const ui=searchBlock(t('radio_search_placeholder','Radiosender suchen …'),t('media_wizard_search_button','Suchen'));details.append(ui.block);
   const run=()=>runRemoteSearch({
    ui,min:2,endpoint:q=>'/api/admin/radio/search?q='+encodeURIComponent(q),
    normalize:item=>({
     name:item.name||item.stream_url,
     meta:[item.country||'',item.language||'',item.codec||'',item.bitrate?item.bitrate+' kbps':''].filter(Boolean).join(' · '),
     cover:item.cover_preview||item.cover||'',
     picked:{name:item.name||item.stream_url,display_name:item.name||item.stream_url,stream_url:item.stream_url,cover:item.cover||item.cover_preview||''}
    })
   });
   ui.button.onclick=run;ui.input.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();run()}};
   const divider=document.createElement('div');divider.className='media-wizard-or';divider.textContent=t('media_wizard_or_url','oder URL optional');
   const name=labeledTextInput(t('radio_name','Sendername (optional)'),t('radio_name_placeholder','z. B. WDR 2'));
   const url=labeledTextInput(t('radio_stream_url','Stream-URL (optional)'),'https://…','url');
   const update=()=>{
    const stream=url.input.value.trim();
    setPicked(stream?{name:name.input.value.trim()||stream,display_name:name.input.value.trim()||stream,stream_url:stream}:null)
   };
   name.input.oninput=update;url.input.oninput=update;details.append(divider,name.field,url.field);requestAnimationFrame(()=>ui.input.focus());return
  }
 };

 categorySelect.addEventListener('change',()=>{if(selectedProvider==='mixed-collection')void renderProviderDetails(selectedProvider)});
 const selectProvider=async provider=>{
  selectedProvider=provider;
  setCreateEnabled();
  sources.querySelectorAll('button').forEach(item=>item.classList.toggle('selected',item.dataset.provider===provider));
  await renderProviderDetails(provider)
 };

 MEDIA_WIZARD_SOURCES.forEach(source=>{
  if(!providerEnabledForContent(source.provider))return;
  const button=document.createElement('button');button.type='button';button.className='media-wizard-source';button.dataset.provider=source.provider;
  const icon=createProviderIcon(source.provider,'media-wizard-source-icon');
  const text=document.createElement('span');const strong=document.createElement('strong');strong.textContent=mediaWizardProviderLabel(source.provider);
  const small=document.createElement('small');small.textContent=t(source.desc,source.fallback);text.append(strong,small);button.append(icon,text);
  button.onclick=()=>selectProvider(source.provider);sources.append(button)
 });

 addAnother.onclick=async()=>{
  if(selectedProvider!=='podcast'||!categorySelect.value||!selectedPicked)return;
  busy=true;setCreateEnabled();
  try{
   await createMediaFromWizard('podcast',categorySelect.value,selectedPicked,{stayOpen:true,mixedParentID});
   setPicked(null);
   const status=details.querySelector('.media-wizard-search-block .hint');
   if(status){status.hidden=false;status.textContent=t('podcast_add_more_hint','Podcast hinzugefügt. Wähle den nächsten Treffer oder starte eine neue Suche.')}
  }catch(error){message(error.message,true)}
  finally{busy=false;setCreateEnabled()}
 };
 add.onclick=async()=>{
  if(!selectedProvider||!categorySelect.value||!selectedPicked)return;
  busy=true;setCreateEnabled();
  try{await createMediaFromWizard(selectedProvider,categorySelect.value,selectedPicked,{mixedParentID})}
  catch(error){busy=false;setCreateEnabled();message(error.message,true)}
 };
 if(mixedTarget){
  title.textContent=t('mixed_add_media','Medium zu dieser Sammlung hinzufügen');
  intro.textContent=t('mixed_wizard_direct_hint','Neues Medium wird direkt in „{name}“ eingefügt.').replace('{name}',labelFor(mixedTarget.row.labels,mixedTarget.row.id));
 }
 dialog.append(head,target,sourceTitle,sourceHint,sources,details,actions);overlay.append(dialog);document.body.append(overlay);
 if(preselectedProvider&&providerEnabledForContent(preselectedProvider))void selectProvider(preselectedProvider);

 overlay.addEventListener('click',event=>{if(event.target===overlay)closeMediaWizard()});
}
function mediaRowHasGenericLabel(row){
 const language=activeContentLanguage(),current=String(ensureLabels(row)[language]||'').trim();
 return !current||current===t('new_media','Neues Medium')||current==='New media'
}
async function adoptMediaRowLabel(row,name){
 name=String(name||'').trim();if(!name||!mediaRowHasGenericLabel(row))return false;
 ensureLabels(row)[activeContentLanguage()]=name;
 if(!await saveNavigationPending())throw new Error(t('content_autosave_failed','Änderungen konnten nicht gespeichert werden.'));
 renderNavigation();return true
}

function mixedSelectedRows(row){
 try{
  const ids=JSON.parse(row.source_ref||'[]');
  return Array.isArray(ids)?ids.filter(id=>typeof id==='string'):[]
 }catch(_){return []}
}
// Detect ancestry before offering a collection as a child. The server
// independently validates the graph, so malformed browser state cannot save.
function mixedContainsRow(category,fromID,targetID,visited=new Set()){
 if(fromID===targetID)return true;
 if(visited.has(fromID))return false;
 visited.add(fromID);
 const node=(category.rows||[]).find(row=>row.id===fromID);
 return !!(node&&node.provider==='mixed-collection'&&mixedSelectedRows(node).some(id=>mixedContainsRow(category,id,targetID,visited)))
}
function mixedNestingDepth(category,id,visited=new Set()){
 if(visited.has(id))return 0;
 visited.add(id);
 const node=(category.rows||[]).find(row=>row.id===id);
 if(!node||node.provider!=='mixed-collection')return 0;
 return 1+Math.max(0,...mixedSelectedRows(node).map(child=>mixedNestingDepth(category,child,new Set(visited))));
}
function mediaRowChoiceName(row){
 const label=String(labelFor(row.labels,row.id)||'').trim();
 const detail=row.provider==='local-library'&&row.source_type==='path'?row.source_ref:'';
 return (label||detail||mediaWizardProviderLabel(row.provider))+' · '+mediaWizardProviderLabel(row.provider);
}
function pruneMixedMember(category,id){
 for(const mixed of category.rows||[]){
  if(mixed.provider!=='mixed-collection')continue;
  mixed.source_ref=JSON.stringify(mixedSelectedRows(mixed).filter(member=>member!==id));
 }
}
// A mixed collection owns the *presentation* of its members. Source rows
// retain their real IDs, provider settings and per-item RFID assignments; the
// category overview must never show a second copy beside this container.
function mixedGroupedRowIDs(category){
 const grouped=new Set();
 for(const candidate of category.rows||[]){
  if(candidate.provider!=='mixed-collection')continue;
  for(const id of mixedSelectedRows(candidate))grouped.add(id);
 }
 return grouped
}
function categoryTopLevelRows(category){
 const grouped=mixedGroupedRowIDs(category);
 return (category.rows||[]).filter(row=>!grouped.has(row.id));
}
function renderMixedMembers(grid,row,category){
 const ids=mixedSelectedRows(row);
 const lookup=new Map((category.rows||[]).map(item=>[item.id,item]));
 const wrapper=document.createElement('section');wrapper.className='mixed-members';wrapper.style.gridColumn='1/-1';
 const header=document.createElement('div');header.className='mixed-members-heading';
 const heading=document.createElement('strong');heading.textContent=t('mixed_items_title','Medien in dieser Sammlung');
 const badge=document.createElement('span');badge.className='content-count-badge';badge.textContent=contentCountLabel(ids.filter(id=>lookup.has(id)).length);
 header.append(heading,badge);wrapper.append(header);
 const list=document.createElement('div');list.className='mixed-member-list';
 const move=(index,offset)=>{
  const next=ids.slice(),other=index+offset;
  if(other<0||other>=next.length)return;
  [next[index],next[other]]=[next[other],next[index]];
  row.source_ref=JSON.stringify(next);renderNavigation()
 };
 ids.forEach((id,index)=>{
  const member=lookup.get(id);if(!member)return;
  list.append(renderMediaSource(member,category,category.rows.indexOf(member),{
   mixedParent:row,mixedIndex:index,mixedCount:ids.length,mixedMove:move
  }));
 });
 if(!list.children.length){
  const empty=document.createElement('p');empty.className='hint content-editor-empty';
  empty.textContent=t('mixed_items_empty','Noch keine Medien in dieser Sammlung. Füge direkt hier Medien hinzu.');
  list.append(empty)
 }
 wrapper.append(list);
 const existing=(category.rows||[]).filter(item=>item.id!==row.id&&!mixedGroupedRowIDs(category).has(item.id)&&!mixedContainsRow(category,item.id,row.id)&&mixedNestingDepth(category,row.id)+mixedNestingDepth(category,item.id)<=8);
 if(existing.length){
  const existingRow=document.createElement('div');existingRow.className='mixed-members-existing';
  const select=document.createElement('select');select.setAttribute('aria-label',t('mixed_existing_media','Vorhandenes Medium auswählen'));
  const initial=document.createElement('option');initial.value='';initial.textContent=t('mixed_existing_media','Vorhandenes Medium auswählen');select.append(initial);
  existing.forEach(member=>{const opt=document.createElement('option');opt.value=member.id;opt.textContent=mediaRowChoiceName(member);select.append(opt)});
  const addExisting=document.createElement('button');addExisting.type='button';addExisting.textContent=t('mixed_link_existing','Übernehmen');addExisting.disabled=true;
  select.onchange=()=>{addExisting.disabled=!select.value};
  addExisting.onclick=()=>{if(!select.value)return;row.source_ref=JSON.stringify([...ids,select.value]);renderNavigation()};
  existingRow.append(select,addExisting);wrapper.append(existingRow)
 }
 const addNew=document.createElement('button');addNew.type='button';addNew.className='mixed-add-media';
 addNew.textContent=t('mixed_add_media','＋ Medium zu dieser Sammlung hinzufügen');
 addNew.onclick=()=>void openAddMediaWizard(category.id,'',row.id);
 wrapper.append(addNew);grid.append(wrapper)
}
// The allowed providers are global settings, shared by every Surprise Play
// tile. Media rows only place the launcher: no second provider/source picker.
function randomPlaybackConfiguredSourceNames(state=settings){
 return (state?.services?.random_playback?.providers||[])
  .filter(provider=>providerCatalog[provider])
  .map(provider=>mediaWizardProviderLabel(provider));
}
function renderRandomPlaybackSourceSummary(){
 const wrap=document.createElement('div');wrap.className='random-media-summary';
 const heading=document.createElement('strong');heading.textContent=t('random_media_sources_title','Zufallswiedergabe: verwendete Quellen');wrap.append(heading);
 const cfg=settings?.services?.random_playback||{};
 const enabled=!!cfg.enabled;
 const names=randomPlaybackConfiguredSourceNames();
 const hint=document.createElement('p');hint.className='hint';
 hint.textContent=enabled&&names.length
  ?t('random_media_sources_global','Diese Quellen gelten für alle Zufallskacheln auf der Box.')
  :t('random_media_sources_missing','Die Zufallswiedergabe ist noch nicht eingerichtet. Bitte eine Quelle aktivieren und speichern.');
 wrap.append(hint);
 if(names.length){
  const list=document.createElement('div');list.className='random-media-chips';
  names.forEach(name=>{const chip=document.createElement('span');chip.className='random-media-chip';chip.textContent=name;list.append(chip)});
  wrap.append(list);
 }
 const edit=document.createElement('button');edit.type='button';edit.className='random-media-edit';
 edit.textContent=t('random_media_edit_sources','Audioquellen bearbeiten →');
 edit.onclick=()=>navigateAdmin('providers','random-playback');
 wrap.append(edit);
 return wrap;
}
function mediaEditorSummary(row){
 const provider=providerCatalog[row.provider];
 const providerLabel=t(provider?.label||'media_source',row.provider||'—');
 let detail='';
 if(row.provider==='random-playback'){
  const sourceNames=randomPlaybackConfiguredSourceNames();
  detail=settings?.services?.random_playback?.enabled&&sourceNames.length?sourceNames.join(', '):t('random_media_not_configured','Noch nicht eingerichtet');
 }else if(row.provider==='mixed-collection'){
  detail=contentCountLabel(mixedSelectedRows(row).length)
 }else if(row.provider==='audible'){
  if(row.source_type==='collection'){
   detail=contentCountLabel(audibleRowSelection(row).length)
  }else{
   const book=audibleBooks.find(item=>String(item.asin||'')===String(row.source_ref||''));
   detail=book?.title||''
  }
 }else if(row.provider==='nas-library'){
  const nasSource=nasSources.find(source=>source.ref===row.source_ref);
  detail=nasSource?nasSourceDisplayLabel(nasSource):''
 }else if(row.provider==='local-library'){
  detail=row.source_type==='path'?(row.source_ref||''):t('type_library','Gesamte Bibliothek')
 }else if(row.provider==='resume-list'){
  detail=(row.source_ref||'10')+' '+t('resume_entries_short','Einträge')
 }else if(row.provider==='podcast'){
  // A technical feed URL must never be the headline or subtitle.
  detail=podcastMetadata(row.source_ref)?.title||''
 }else if(row.provider==='ard-sounds'){
  // The technical URN stays editable, never exposed in the overview.
  detail=row.collection?ardSoundsRowTitle(row):''
 }else if(row.source_ref){
  detail=String(row.source_ref)
 }
 if(row.provider==='random-playback')return detail;
 return [providerLabel,detail].filter(Boolean).join(' · ')
}
function categoryEditorSummary(category){
 const rows=categoryTopLevelRows(category);
 const providers=[...new Set(rows.map(row=>row.provider).filter(Boolean))]
  .map(value=>t(providerCatalog[value]?.label||'media_source',value));
 return [contentCountLabel(rows.length),providers.join(', ')].filter(Boolean).join(' · ')
}
function categoryProviderIcons(category){
 const providers=[...new Set(categoryTopLevelRows(category).map(row=>row.provider).filter(Boolean))];
 const wrap=document.createElement('span');wrap.className='category-provider-icons';
 providers.slice(0,5).forEach(provider=>wrap.append(createProviderIcon(provider,'category-provider-icon')));
 if(providers.length>5){const more=document.createElement('span');more.className='category-provider-more';more.textContent='+'+(providers.length-5);more.title=providers.slice(5).map(mediaWizardProviderLabel).join(', ');wrap.append(more)}
 if(!providers.length)wrap.hidden=true;
 return wrap
}
function renderMediaSource(row,category,index,options={}){
 if(row.provider==='mixed-collection')row.collection=true;
 if((row.provider==='piano'||row.provider==='tonstudio'||row.provider==='games'||row.provider==='coloring-book'||row.provider==='gallery'||row.provider==='random-playback')&&row.collection)row.collection=false;
 const open=expandedMedia.has(row);
 const box=document.createElement('div');box.className='row';box.dataset.mediaRowId=row.id;box.classList.toggle('is-collapsed',!open);box.classList.toggle('mixed-member-row',!!options.mixedParent);
 const head=document.createElement('div');head.className='row-head';
 const toggle=document.createElement('button');toggle.type='button';toggle.className='content-editor-toggle row-toggle';toggle.title=open?t('collapse','Zuklappen'):t('expand','Aufklappen');
 const chevron=document.createElement('span');chevron.className='content-editor-chevron';chevron.textContent=open?'−':'+';
 const summary=document.createElement('span');summary.className='content-editor-summary';
 const title=document.createElement('strong');title.textContent=(row.collection||options.mixedParent)?labelFor(row.labels,row.id):(row.provider==='ard-sounds'?(ardSoundsRowTitle(row)||mediaWizardProviderLabel('ard-sounds')):mediaWizardProviderLabel(row.provider));
 const meta=document.createElement('small');meta.textContent=mediaEditorSummary(row);
 const providerIcon=createProviderIcon(row.provider,'content-provider-icon');
 summary.append(title,meta);toggle.append(chevron,providerIcon,summary);
 if(row.provider==='podcast'){
  const feedURL=row.source_ref;
  const updatePodcastHeader=()=>{
   if(row.source_ref!==feedURL)return;
   const podcast=podcastMetadata(feedURL);
   if(podcast?.title)persistPodcastTitleIfGeneric(row,podcast.title);
   if(!row.collection)title.textContent=podcast?.title||(!mediaRowHasGenericLabel(row)?labelFor(row.labels,row.id):mediaWizardProviderLabel('podcast'));
   meta.textContent=t('source_podcast','Podcast');
   if(podcast?.cover&&providerIcon.dataset.artwork!==podcast.cover){
    providerIcon.dataset.artwork=podcast.cover;
    providerIcon.replaceChildren(createAdminArtworkImage(podcast.cover,'podcast-feed:'+feedURL,'podcast','podcast-header-cover'))
   }
  };
  updatePodcastHeader();
  ensurePodcastMetadata(feedURL,updatePodcastHeader)
 }
 if(row.provider==='ard-sounds'){
  const showRef=String(row.source_ref||'').trim();
  const updateARDSoundsHeader=metaData=>{
   if(row.source_ref!==showRef)return;
   if(metaData?.title)persistARDSoundsTitleIfGeneric(row,metaData.title);
   if(!row.collection)title.textContent=ardSoundsRowTitle(row)||mediaWizardProviderLabel('ard-sounds');
   meta.textContent=mediaEditorSummary(row);
   if(metaData?.cover&&providerIcon.dataset.artwork!==metaData.cover){
    providerIcon.dataset.artwork=metaData.cover;
    providerIcon.replaceChildren(createAdminArtworkImage(metaData.cover,'ard-show:'+showRef,'ard-sounds','podcast-header-cover'))
   }
  };
  // Only fetch old/unnamed rows, or collection rows whose collection name
  // intentionally differs from the underlying show name.
  if(row.collection||!ardSoundsRowTitle(row))ensureARDSoundsShowMetadata(showRef,updateARDSoundsHeader);
 }
 toggle.onclick=()=>{open?expandedMedia.delete(row):expandedMedia.add(row);renderNavigation()};
 const removeSource=()=>{expandedMedia.delete(row);category.rows.splice(index,1);pruneMixedMember(category,row.id);renderNavigation()};
 if(options.mixedParent){
  const buttons=document.createElement('div');buttons.className='actions mixed-member-actions';
  for(const [symbol,offset] of [['↑',-1],['↓',1]]){
   const button=document.createElement('button');button.type='button';button.textContent=symbol;
   button.title=offset<0?t('move_up','Nach oben'):t('move_down','Nach unten');
   button.disabled=options.mixedIndex+offset<0||options.mixedIndex+offset>=options.mixedCount;
   button.onclick=()=>options.mixedMove(options.mixedIndex,offset);buttons.append(button)
  }
  const unlink=document.createElement('button');unlink.type='button';unlink.textContent=t('mixed_unlink_media','Aus Sammlung lösen');
  unlink.title=t('mixed_unlink_hint','Medium behalten und wieder direkt in der Kategorie anzeigen');
  unlink.onclick=()=>{options.mixedParent.source_ref=JSON.stringify(mixedSelectedRows(options.mixedParent).filter(id=>id!==row.id));renderNavigation()};
  const del=document.createElement('button');del.type='button';del.className='danger';del.textContent=t('delete','Löschen');
  del.onclick=()=>{if(window.confirm(t('content_autosave_confirm_delete','Eintrag wirklich löschen?')))removeSource()};
  buttons.append(unlink,del);head.append(toggle,buttons);
 }else head.append(toggle,actions(category.rows,index,removeSource,{
  visibleIndices:options.visibleIndices,
  onMove:direction=>moveVisibleMedia(category,row.id,direction)
 }));
 const grid=document.createElement('div');grid.className='row-grid';grid.hidden=!open;
 if(row.provider==='random-playback'){
  // A launcher has no ID, URL, order, view mode or editable source type.
  // Editing the source allowlist here would create two competing settings UIs.
  row.collection=false;row.source_type='';row.source_ref='';
  grid.append(renderRandomPlaybackSourceSummary());
  box.append(head,grid);return box;
 }
 const language=activeContentLanguage();const labels=ensureLabels(row);
 const flattenMixedLocal=!!(options.mixedParent&&row.provider==='local-library'&&row.source_type==='path');
 const collectionToggle=document.createElement('label');collectionToggle.className='toggle media-collection-toggle';
 const collectionCheckbox=document.createElement('input');collectionCheckbox.type='checkbox';collectionCheckbox.checked=!!row.collection;
 collectionCheckbox.disabled=row.provider==='mixed-collection';
 collectionCheckbox.onchange=()=>{
  row.collection=collectionCheckbox.checked;
  if(row.collection&&!flattenMixedLocal&&!String(labels[language]||'').trim())labels[language]=t('collection_default_name','Meine Sammlung');
  renderNavigation()
 };
 const collectionText=document.createElement('span');collectionText.textContent=flattenMixedLocal?'Lokale Alben direkt in gemischter Sammlung anzeigen':row.provider==='mixed-collection'?t('mixed_always_grouped','Gemischte Sammlung'):t('collection_enabled','Als Sammlung anzeigen');
 collectionToggle.append(collectionCheckbox,collectionText);collectionToggle.hidden=row.provider==='piano'||row.provider==='tonstudio'||row.provider==='games'||row.provider==='coloring-book'||row.provider==='gallery'||row.provider==='random-playback';grid.append(collectionToggle);
 const collectionHint=document.createElement('p');collectionHint.className='hint';collectionHint.style.gridColumn='1/-1';collectionHint.textContent=flattenMixedLocal?'Aktiv: alle direkten Hörspiel- und Albumordner erscheinen neben den anderen Medien dieser Sammlung. Deaktiviert: ein zusätzlicher lokaler Ordner wird angezeigt.':row.provider==='mixed-collection'?'':t('collection_hint','Aus: Inhalte werden direkt mit ihren echten Namen angezeigt. An: Der Sammlungsname erscheint als eigene Karte und öffnet die Inhalte darunter.');collectionHint.hidden=(!flattenMixedLocal&&row.provider==='mixed-collection')||row.provider==='piano'||row.provider==='tonstudio'||row.provider==='games'||row.provider==='coloring-book'||row.provider==='gallery'||row.provider==='random-playback';grid.append(collectionHint);
 if(row.collection&&!flattenMixedLocal){
  grid.append(labeledInput(labels[language]||'',v=>{labels[language]=v;title.textContent=v||labelFor(labels,row.id)},t('collection_name','Sammlungsname'),{maxLength:160}));
  if(open)grid.append(userMediaArtworkEditor('collection',row.id,row.provider));
 }
 if(row.provider==='mixed-collection'){row.collection=true;row.source_type='rows';renderMixedMembers(grid,row,category)}
 const advanced=document.createElement('details');advanced.className='media-advanced';advanced.style.gridColumn='1/-1';
 const advancedSummary=document.createElement('summary');advancedSummary.textContent=t('advanced_settings','Erweiterte Einstellungen');
 const advancedGrid=document.createElement('div');advancedGrid.className='row-grid media-advanced-grid';
 advanced.append(advancedSummary,advancedGrid);
 const providerChoices=Object.entries(providerCatalog)
  .filter(([value,p])=>(!p.disabled||value===row.provider)&&(providerEnabledForContent(value)||value===row.provider))
  .map(([value,p])=>({value,label:t(p.label,value)}))
  .sort((a,b)=>a.label.localeCompare(b.label,locale,{sensitivity:'base'}));
 const providerSelect=labeledSelect(row.provider||'local-library',v=>{row.provider=v;row.source_type=providerCatalog[v].types[0]||'';row.source_ref=v==='mixed-collection'?'[]':v==='resume-list'?'10':'';row.collection=v==='mixed-collection';row.offline_cache_mode='off';row.child_offline_downloads=false;renderNavigation()},t('media_source','Medienquelle'),providerChoices);
 grid.append(providerSelect);
 if(row.provider!=='local-library')grid.append(advanced);
 // Audible rows resolve exactly one selected audiobook, so a row-level
 // sort order would be meaningless. Other providers can still choose their
 // normal item order here.
 if(row.provider==='audible'||row.provider==='ard-sounds'){
  row.sort_mode='manual'
 }else{
  const fileSort=['local-library','nas-library'].includes(row.provider);
  advancedGrid.append(labeledSelect(row.sort_mode||'manual',v=>{row.sort_mode=v},t('row_sort_mode','Sortierung'),[
   {value:'manual',label:fileSort?t('sort_file_default','Standard: natürliche Reihenfolge'):t('sort_manual','Manuell (Reihenfolge wie hinzugefügt)')},
   {value:'alpha_asc',label:t('sort_alpha_asc','Alphabetisch A → Z')},
   {value:'alpha_desc',label:t('sort_alpha_desc','Alphabetisch Z → A')},
   {value:'natural_asc',label:t('sort_natural_asc','Alphanumerisch A → Z (2 vor 10)')},
   {value:'natural_desc',label:t('sort_natural_desc','Alphanumerisch Z → A (10 vor 2)')},
   {value:'numeric_asc',label:t('sort_numeric_asc','Folgenummer aufsteigend')},
   {value:'numeric_desc',label:t('sort_numeric_desc','Folgenummer absteigend')},
   {value:'date_asc',label:fileSort?t('sort_file_modified_asc','Datei geändert: älteste zuerst'):(row.provider==='spotify'?t('sort_release_asc','Erscheinungsdatum: älteste zuerst'):t('sort_date_asc','Hinzugefügt: älteste zuerst'))},
   {value:'date_desc',label:fileSort?t('sort_file_modified_desc','Datei geändert: neueste zuerst'):(row.provider==='spotify'?t('sort_release_desc','Erscheinungsdatum: neueste zuerst'):t('sort_date_desc','Hinzugefügt: neueste zuerst'))}
  ]))
 }
 if(!['inherit','vertical','horizontal','coverflow'].includes(row.display_mode||''))row.display_mode='inherit';
 advancedGrid.append(labeledSelect(row.display_mode||'inherit',v=>{row.display_mode=v},t('media_display_mode','Darstellung der Unteransicht'),[
  {value:'inherit',label:t('content_display_inherit','Erben (global)')},
  {value:'vertical',label:t('content_display_vertical','Vertikal')},
  {value:'horizontal',label:t('content_display_horizontal','Horizontal (klassisch)')},
  {value:'coverflow',label:t('content_display_coverflow','Cover Flow')}
 ]));
 const displayHint=document.createElement('p');displayHint.className='hint';displayHint.style.gridColumn='1/-1';displayHint.textContent=t('media_display_hint','Nur wenn hier ein eigener Modus gewählt wird, überschreibt dieses Medium die globale Inhaltsdarstellung.');advancedGrid.append(displayHint);
 const provider=providerCatalog[row.provider]||providerCatalog['local-library'];
 if(!providerCatalog[row.provider])providerChoices.push({value:row.provider,label:row.provider});
 // Spotify and radio rows keep no row-wide source_type/source_ref at all:
 // each bound item/station (added below via renderSpotifyContentManager or
 // renderRadioStationManager) carries its own identity in its own table
 // (spotify_content_items / radio_stations, see docs/spotify.md's Phase 3B
 // section and the migration-7 comment in store.go), so the generic
 // "Quelltyp" picker below would be vestigial and misleading for either
 // provider.
 if(!['spotify','radio','audible','music-assistant','jellyfin','audiobookshelf','tidal','piano','tonstudio','games','coloring-book','gallery','random-playback','mixed-collection'].includes(row.provider)){
  const types=provider.types.map(value=>({value,label:t(typeKeys[value],value)}));
  if(!row.source_type||!provider.types.includes(row.source_type))row.source_type=provider.types[0];
  advancedGrid.append(labeledSelect(row.source_type,v=>{row.source_type=v;if(v==='library')row.source_ref='';renderNavigation()},t('source_type','Quelltyp'),types));
 }else if(['spotify','radio','music-assistant','jellyfin','audiobookshelf','piano','tonstudio','games','coloring-book','gallery','random-playback'].includes(row.provider)&&(row.source_type||row.source_ref)){
  row.source_type='';row.source_ref='';
 }
 if(row.provider==='local-library'&&row.source_type==='path'){
  const choices=localDirectories.map(directory=>({value:directory.path,label:directory.path}));
  if(row.source_ref&&!choices.some(choice=>choice.value===row.source_ref))choices.unshift({value:row.source_ref,label:row.source_ref});
  if(!row.source_ref&&choices.length)row.source_ref=choices[0].value;
  if(choices.length){grid.append(labeledSelect(row.source_ref||'',v=>{row.source_ref=v;renderNavigation()},t('choose_directory','Ordner auswählen'),choices))}
  else{const info=document.createElement('p');info.className='source-info';info.textContent=t('no_local_directories','Noch keine Unterordner im Medienverzeichnis gefunden.');grid.append(info)}
  const hint=document.createElement('p');hint.className='directory-hint';hint.textContent=localRoot+(row.source_ref?'/'+row.source_ref:'');grid.append(hint)
 }
 if(row.provider==='local-library'){
  grid.append(advanced);
  if(open)grid.append(localMediaToolPanels(row));
 }
 if(row.provider==='nas-library'){
  const choices=nasSources.map(source=>({value:source.ref,label:nasSourceDisplayLabel(source)+(source.available?'':' · '+t('nas_unavailable','nicht verbunden'))}));
  if(row.source_ref&&!choices.some(choice=>choice.value===row.source_ref))choices.unshift({value:row.source_ref,label:t('nas_source_missing','Gespeicherte NAS-Quelle (derzeit nicht verfügbar)')});
  if(!row.source_ref&&choices.length)row.source_ref=choices[0].value;
  if(choices.length)grid.append(labeledSelect(row.source_ref||'',v=>row.source_ref=v,t('nas_media_source','NAS-Medienordner'),choices));
  else{const info=document.createElement('p');info.className='source-info';info.textContent=t('nas_no_media_sources','Noch keine NAS-Medienordner ausgewählt. Unter Netzwerk → NAS zuerst eine Freigabe verbinden und Ordner markieren.');grid.append(info)}
 }else if(row.provider==='resume-list'){
  if(!/^\d+$/.test(String(row.source_ref||'')))row.source_ref='10';
  grid.append(labeledInput(row.source_ref,v=>row.source_ref=v,t('resume_limit','Anzahl der Einträge'),{type:'number',min:1,max:100}));
  const info=document.createElement('p');info.className='source-info';info.textContent=t('resume_hint','Zeigt die zuletzt begonnenen, noch nicht beendeten Medien.');grid.append(info)
 }else if(row.provider==='audible'){
  if(row.source_type!=='collection'&&row.source_type!=='book')row.source_type='book';
  grid.append(labeledSelect(row.source_type,v=>{
   const selected=audibleRowSelection(row);
   if(v==='collection')setAudibleCollectionSelection(row,selected);
   else{row.source_type='book';row.source_ref=selected[0]||''}
   renderNavigation()
  },t('audible_display_mode','Audible-Darstellung'),[
   {value:'book',label:t('audible_mode_book','Einzelnes Hörbuch')},
   {value:'collection',label:t('audible_mode_collection','Mehrere Hörbücher auswählen')}
  ]));
  if(row.source_type==='book'){
   const choices=[{value:'',label:t('audible_choose_book','Hörbuch auswählen …')}].concat(audibleBookChoices());
   if(row.source_ref&&!choices.some(choice=>choice.value===row.source_ref)){
    choices.splice(1,0,{value:row.source_ref,label:t('audible_book_missing','Gespeichertes Hörbuch (derzeit nicht in der Bibliothek)')+' · '+row.source_ref})
   }
   grid.append(labeledSelect(row.source_ref||'',v=>{row.source_ref=v;renderNavigation()},t('audible_book','Hörbuch'),choices));
   const selected=audibleBooks.find(book=>String(book.asin||'')===String(row.source_ref||''));
   if(selected)grid.append(renderAudibleBookPreview(selected));
   else{const info=document.createElement('p');info.className='source-info';info.textContent=audibleBooks.length?t('audible_book_hint','Pro Medium wird genau ein Hörbuch ausgewählt.'):t('audible_books_empty','Noch keine Audible-Bibliothek geladen. Audible verbinden bzw. „Bibliothek prüfen“ ausführen.');grid.append(info)}
   if(row.source_ref){
    const rfidSlot=document.createElement('div');rfidSlot.className='spotify-manager';grid.append(rfidSlot);
    rfidIsEnabled().then(enabled=>renderRFIDAssignControl(rfidSlot,'audible-book',String(row.source_ref),enabled,true));
   }
  }else{
   const selected=audibleRowSelection(row);
   const hint=document.createElement('p');hint.className='source-info';hint.textContent=t('audible_collection_hint','Der Name dieses Mediums wird als Sammlung angezeigt. Beim Antippen öffnet sich eine Zwischenansicht mit den hier gewählten Hörbüchern.');grid.append(hint);
   const available=audibleBookChoices(selected);
   const addRow=document.createElement('div');addRow.className='spotify-resolve-row';addRow.style.gridColumn='1/-1';
   const addSelect=document.createElement('select');addSelect.style.flex='1';
   [{value:'',label:t('audible_choose_book','Hörbuch auswählen …')},...available].forEach(choice=>{const option=document.createElement('option');option.value=choice.value;option.textContent=choice.label;addSelect.append(option)});
   const add=document.createElement('button');add.type='button';add.textContent=t('add','Hinzufügen');add.disabled=!available.length;
   add.onclick=()=>{if(!addSelect.value)return;setAudibleCollectionSelection(row,selected.concat([addSelect.value]));renderNavigation()};
   addRow.append(addSelect,add);grid.append(addRow);
   if(!selected.length){const empty=document.createElement('p');empty.className='hint';empty.textContent=t('audible_collection_empty','Noch kein Hörbuch in dieser Sammlung.');grid.append(empty)}
   const rfidEnabled=rfidIsEnabled();
   selected.forEach((asin,bookIndex)=>{
    const book=audibleBooks.find(item=>String(item.asin||'')===String(asin));
    const line=book?renderAudibleBookPreview(book):document.createElement('div');line.classList.add('audible-collection-item');
    if(!book){line.textContent=t('audible_book_missing','Gespeichertes Hörbuch (derzeit nicht in der Bibliothek)')+' · '+asin}
    const buttons=document.createElement('div');buttons.className='actions';
    const up=document.createElement('button');up.type='button';up.textContent='↑';up.title=t('move_up','Nach oben');up.disabled=bookIndex===0;up.onclick=()=>{const values=audibleRowSelection(row);[values[bookIndex-1],values[bookIndex]]=[values[bookIndex],values[bookIndex-1]];setAudibleCollectionSelection(row,values);renderNavigation()};
    const down=document.createElement('button');down.type='button';down.textContent='↓';down.title=t('move_down','Nach unten');down.disabled=bookIndex===selected.length-1;down.onclick=()=>{const values=audibleRowSelection(row);[values[bookIndex+1],values[bookIndex]]=[values[bookIndex],values[bookIndex+1]];setAudibleCollectionSelection(row,values);renderNavigation()};
    const del=document.createElement('button');del.type='button';del.textContent='✕';del.className='danger';del.title=t('remove','Entfernen');del.onclick=()=>{const values=audibleRowSelection(row);values.splice(bookIndex,1);setAudibleCollectionSelection(row,values);renderNavigation()};
    const rfidSlot=document.createElement('span');rfidSlot.className='audible-rfid-slot';
    rfidEnabled.then(enabled=>renderRFIDAssignControl(rfidSlot,'audible-book',String(asin),enabled,true));
    buttons.append(up,down,del);line.append(rfidSlot,buttons);grid.append(line)
   })
  }
 }else if(row.provider==='podcast'){
  if(row.source_ref){
   const selected=document.createElement('div');selected.className='podcast-selected-preview';selected.style.gridColumn='1/-1';
   const selectedIcon=createProviderIcon('podcast','content-provider-icon');
   const selectedLabel=document.createElement('div');
   const selectedHead=document.createElement('small');selectedHead.textContent=t('podcast_current','Ausgewählter Podcast');
   const selectedName=document.createElement('strong');
   selectedLabel.append(selectedHead,selectedName);selected.append(selectedIcon,selectedLabel);
   const updateSelected=()=>{
    const info=podcastMetadata(row.source_ref);
    selectedName.textContent=info?.title||(!mediaRowHasGenericLabel(row)?labelFor(row.labels,row.id):t('source_podcast','Podcast'));
    if(info?.cover&&selectedIcon.dataset.artwork!==info.cover){
     selectedIcon.dataset.artwork=info.cover;
     selectedIcon.replaceChildren(createAdminArtworkImage(info.cover,'podcast-feed:'+row.source_ref,'podcast','podcast-header-cover'))
    }
   };
   updateSelected();ensurePodcastMetadata(row.source_ref,updateSelected);
   grid.append(selected)
  }
  const appleManager=document.createElement('div');appleManager.className='spotify-manager';
  const appleInfo=document.createElement('p');appleInfo.className='source-info';appleInfo.textContent=t('apple_podcasts_hint','Podcast bei Apple Podcasts suchen. Beim Auswählen wird nur die echte RSS-Feed-URL übernommen; Wiedergabe und Offline-Downloads laufen anschließend direkt über den Podcast-Feed.');
  const appleSearchRow=document.createElement('div');appleSearchRow.className='spotify-resolve-row';
  const appleSearchInput=document.createElement('input');appleSearchInput.type='search';appleSearchInput.maxLength=120;appleSearchInput.placeholder=t('apple_podcasts_search_placeholder','Podcast suchen …');
  const appleSearchButton=document.createElement('button');appleSearchButton.type='button';appleSearchButton.textContent=t('apple_podcasts_search','Apple Podcasts durchsuchen');
  const appleSearchStatus=document.createElement('p');appleSearchStatus.className='hint';appleSearchStatus.hidden=true;
  const appleResults=document.createElement('div');appleResults.className='spotify-items';
  const runAppleSearch=async()=>{
   const query=appleSearchInput.value.trim();
   if(query.length<3){
    appleSearchStatus.hidden=false;appleSearchStatus.textContent=t('apple_podcasts_search_min','Bitte mindestens 3 Zeichen eingeben.');appleResults.replaceChildren();return
   }
   const country=language==='en'?'US':'DE';
   appleSearchButton.disabled=true;appleSearchStatus.hidden=false;appleSearchStatus.textContent=t('apple_podcasts_search_running','Suche läuft …');appleResults.replaceChildren();
   try{
    const data=await request('/api/admin/apple-podcasts/search?q='+encodeURIComponent(query)+'&country='+country);
    const items=data.items||[];
    appleSearchStatus.textContent=items.length?t('apple_podcasts_search_results','{count} Treffer').replace('{count}',items.length):t('apple_podcasts_search_empty','Keine passenden Podcasts gefunden.');
    items.forEach(item=>{
     const line=document.createElement('div');line.className='spotify-item-row';
     line.classList.add('podcast-search-result');
     line.append(createAdminArtworkImage(item.cover||'','podcast-feed:'+item.feed_url,'podcast','podcast-result-cover'));
     const text=document.createElement('div');text.style.flex='1';text.style.minWidth='0';
     const name=document.createElement('strong');name.textContent=item.title||item.feed_url;text.append(name);
     const metaParts=[];if(item.author)metaParts.push(item.author);if(item.genre)metaParts.push(item.genre);if(item.episode_count)metaParts.push(t('apple_podcasts_episode_count','{count} Folgen').replace('{count}',item.episode_count));
     if(metaParts.length){const meta=document.createElement('small');meta.textContent=metaParts.join(' · ');text.append(document.createElement('br'),meta)}
     const choose=document.createElement('button');choose.type='button';
     choose.textContent=t('podcast_replace','Ersetzen');
     choose.title=t('podcast_replace_hint','Aktuellen Podcast durch diesen Treffer ersetzen');
     choose.onclick=()=>{
      if(podcastAlreadyInCategory(category,item.feed_url,row.id)){message(t('podcast_duplicate','Dieser Podcast ist in dieser Kategorie bereits vorhanden.'),true);return}
      row.source_type='feed';row.source_ref=item.feed_url;
      rememberPodcastMetadata(item.feed_url,{title:item.title,cover:item.cover});
      const current=String(labels[language]||'').trim();
      if(mediaRowHasGenericLabel(row)||current===t('source_podcast','Podcast'))labels[language]=item.title||current;
      renderNavigation()
     };
     const append=document.createElement('button');append.type='button';append.className='primary';
     append.textContent=t('podcast_add','Hinzufügen');
     append.title=t('podcast_add_hint','Diesen Podcast zusätzlich in derselben Kategorie anlegen');
     append.onclick=async()=>{
      if(podcastAlreadyInCategory(category,item.feed_url)){message(t('podcast_duplicate','Dieser Podcast ist in dieser Kategorie bereits vorhanden.'),true);return}
      append.disabled=true;choose.disabled=true;
      try{
       await createMediaFromWizard('podcast',category.id,{name:item.title,source_type:'feed',source_ref:item.feed_url,cover:item.cover||''})
      }catch(error){message(error.message,true);append.disabled=false;choose.disabled=false}
     };
     line.append(text,choose,append);appleResults.append(line)
    })
   }catch(e){
    appleSearchStatus.textContent=e.message||t('apple_podcasts_search_error','Suche fehlgeschlagen.');message(e.message,true)
   }finally{appleSearchButton.disabled=false}
  };
  appleSearchButton.onclick=runAppleSearch;appleSearchInput.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();runAppleSearch()}};
  appleSearchRow.append(appleSearchInput,appleSearchButton);appleManager.append(appleInfo,appleSearchRow,appleSearchStatus,appleResults);grid.append(appleManager);
  const addPodcast=document.createElement('button');addPodcast.type='button';
  addPodcast.className='add-media podcast-add-another';
  addPodcast.textContent=t('podcast_add_new','＋ Weiteren Podcast suchen und hinzufügen');
  addPodcast.onclick=()=>openAddMediaWizard(category.id,'podcast');
  grid.append(addPodcast);
  advancedGrid.append(labeledInput(row.source_ref||'',v=>row.source_ref=v,t('podcast_feed_url','Podcast-Feed-URL'),{maxLength:2048,placeholder:'https://…/feed.xml'}));
  const offline=document.createElement('div');offline.className='podcast-offline-settings';
  if(!['off','1','3','5','10','all'].includes(row.offline_cache_mode||''))row.offline_cache_mode='off';
  offline.append(labeledSelect(row.offline_cache_mode||'off',v=>row.offline_cache_mode=v,t('podcast_offline_cache','Automatischer Offline-Cache'),[
   {value:'off',label:t('podcast_cache_off','Aus')},
   {value:'1',label:t('podcast_cache_last_1','Letzte Folge')},
   {value:'3',label:t('podcast_cache_last_3','Letzte 3 Folgen')},
   {value:'5',label:t('podcast_cache_last_5','Letzte 5 Folgen')},
   {value:'10',label:t('podcast_cache_last_10','Letzte 10 Folgen')},
   {value:'all',label:t('podcast_cache_all','Alle verfügbaren Folgen')}
  ]));
  const child=document.createElement('label');child.className='toggle';
  const childBox=document.createElement('input');childBox.type='checkbox';childBox.checked=!!row.child_offline_downloads;childBox.onchange=()=>row.child_offline_downloads=childBox.checked;
  const childText=document.createElement('span');childText.textContent=t('podcast_child_downloads','Kinder dürfen Folgen offline laden und wieder löschen');
  child.append(childBox,childText);offline.append(child);
  const hint=document.createElement('p');hint.className='hint';hint.textContent=t('podcast_offline_hint','Manuell geladene Folgen bleiben angeheftet und werden vom automatischen „Letzte N“-Cache nicht entfernt.');
  offline.append(hint);grid.append(offline)
 }else if(row.provider==='ard-sounds'){
  const sourceRefBeforeEdit=row.source_ref;
  const sourceInput=labeledInput(row.source_ref||'',v=>row.source_ref=v,t('ard_sounds_show_reference','Sendungs-Link / URN'),{maxLength:2048,placeholder:'https://www.ardsounds.de/sendung/…/urn:ard:show:…/'});
  sourceInput.querySelector('input').addEventListener('change',()=>{
   if(row.source_ref===sourceRefBeforeEdit)return;
   if(!row.collection)labels[language]=mediaWizardProviderLabel('ard-sounds');
   renderNavigation()
  });
  grid.append(sourceInput);
  const manager=document.createElement('div');manager.className='spotify-manager';
  const info=document.createElement('p');info.className='source-info';info.textContent=t('ard_sounds_hint','ARD-Sounds-Sendung verknüpfen. Die verfügbaren Folgen werden erst beim Öffnen auf der MuPiBox geladen. Offline gibt es nur bei ausdrücklicher ARD-Freigabe.');
  const searchRow=document.createElement('div');searchRow.className='spotify-resolve-row';
  const searchInput=document.createElement('input');searchInput.type='search';searchInput.maxLength=120;searchInput.placeholder=t('ard_sounds_search_placeholder','Sendung oder Podcast suchen …');
  const searchButton=document.createElement('button');searchButton.type='button';searchButton.textContent=t('ard_sounds_search','ARD Sounds durchsuchen');
  const searchStatus=document.createElement('p');searchStatus.className='hint';searchStatus.hidden=true;
  const results=document.createElement('div');results.className='spotify-items';
  const runSearch=async()=>{
   const query=searchInput.value.trim();
   if(query.length<3){
    searchStatus.hidden=false;searchStatus.textContent=t('ard_sounds_search_min','Bitte mindestens 3 Zeichen eingeben.');results.replaceChildren();return
   }
   searchButton.disabled=true;searchStatus.hidden=false;searchStatus.textContent=t('ard_sounds_search_running','Suche läuft …');results.replaceChildren();
   try{
    const data=await request('/api/admin/ard-sounds/search?q='+encodeURIComponent(query));
    const items=data.items||[];
    searchStatus.textContent=items.length?t('ard_sounds_search_results','{count} Treffer').replace('{count}',items.length):t('ard_sounds_search_empty','Keine passenden Sendungen gefunden.');
    items.forEach(item=>{
     const line=document.createElement('div');line.className='spotify-item-row';
     if(item.cover)line.append(createAdminArtworkImage(item.cover,'ard-search:'+String(item.id||item.title||''),'ard-sounds'))
     const text=document.createElement('div');text.style.flex='1';text.style.minWidth='0';
     const name=document.createElement('strong');name.textContent=item.title||item.id;text.append(name);
     const metaParts=[];if(item.publisher)metaParts.push(item.publisher);if(item.episode_count)metaParts.push(t('ard_sounds_episode_count','{count} Folgen').replace('{count}',item.episode_count));
     if(metaParts.length){const meta=document.createElement('small');meta.textContent=metaParts.join(' · ');text.append(document.createElement('br'),meta)}
     const choose=document.createElement('button');choose.type='button';choose.textContent=t('ard_sounds_select','Auswählen');
     choose.onclick=()=>{
      row.source_type='show';row.source_ref=item.id;
      rememberARDSoundsShowMetadata(item.id,{title:item.title,cover:item.cover});
      if(!row.collection&&item.title)labels[language]=item.title;
      renderNavigation()
     };
     line.append(text,choose);results.append(line)
    })
   }catch(e){
    searchStatus.textContent=e.message||t('ard_sounds_search_error','Suche fehlgeschlagen.');message(e.message,true)
   }finally{searchButton.disabled=false}
  };
  searchButton.onclick=runSearch;searchInput.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();runSearch()}};
  searchRow.append(searchInput,searchButton);manager.append(info,searchRow,searchStatus,results);grid.append(manager);
  rfidIsEnabled().then(enabled=>{
   if(!enabled||!String(row.source_ref||'').trim())return;
   const details=document.createElement('details');details.style.gridColumn='1/-1';
   const summary=document.createElement('summary');summary.textContent=t('rfid_ard_episodes','Folgen mit RFID-Karte verknüpfen');details.append(summary);
   const list=document.createElement('div');list.className='spotify-items';details.append(list);
   let loaded=false;
   details.addEventListener('toggle',async()=>{
    if(!details.open||loaded)return;loaded=true;list.textContent=t('ard_sounds_loading_episodes','Folgen werden geladen …');
    try{
     const data=await request('/api/ard-sounds/show?ref='+encodeURIComponent(row.source_ref));
     list.replaceChildren();
     (data.items||[]).forEach(item=>{
      const line=document.createElement('div');line.className='spotify-item-row';
      if(item.cover)line.append(createAdminArtworkImage(item.cover,'ard-episode:'+String(item.provider_id||item.id||item.name||''),'ard-sounds'))
      const text=document.createElement('span');text.style.flex='1';text.style.minWidth='0';text.textContent=item.name||item.provider_id;
      const slot=document.createElement('span');
      renderRFIDAssignControl(slot,'ard-sounds-episode',item.provider_id,true,!!item.capabilities?.can_bind_rfid);
      line.append(text,slot);list.append(line)
     });
     if(!(data.items||[]).length)list.textContent=t('ard_sounds_no_episodes','Keine Folgen gefunden.')
    }catch(e){list.textContent=e.message;loaded=false}
   });
   grid.append(details)
  })
 }else if(row.provider==='spotify'){
  const managerContainer=document.createElement('div');managerContainer.className='spotify-manager';grid.append(managerContainer);
  renderSpotifyContentManager(managerContainer,row);
 }else if(row.provider==='audiobookshelf'){
  const managerContainer=document.createElement('div');managerContainer.className='spotify-manager';grid.append(managerContainer);
  renderAudiobookshelfContentManager(managerContainer,row);
 }else if(row.provider==='music-assistant'||row.provider==='jellyfin'){
  const managerContainer=document.createElement('div');managerContainer.className='spotify-manager';grid.append(managerContainer);
  renderExternalContentManager(managerContainer,row,row.provider);
 }else if(row.provider==='tidal'){
  const info=document.createElement('p');info.className='source-info';
  info.textContent=adminIntegrations?.tidal?t('tidal_app_row','Kachel der TIDAL-App. Sie erscheint nur, solange die App eingeschaltet ist.'):t('provider_unavailable','Provider not available');
  grid.append(info);
 }else if(row.provider==='radio'){
  const managerContainer=document.createElement('div');managerContainer.className='spotify-manager';grid.append(managerContainer);
  renderRadioStationManager(managerContainer,row);
 }else if(row.provider==='mixed-collection'){
  // Membership is edited in the main media grid above.
 }else if(row.provider==='piano'){
  const info=document.createElement('p');info.className='source-info';info.textContent=t('piano_content_hint','Öffnet die lokale Piano-App. Lieder, Instrument und Lautstärke werden direkt auf der Box gewählt.');grid.append(info)
 }else if(row.provider==='games'){
  const info=document.createElement('p');info.className='source-info';info.textContent=t('games_content_hint','Öffnet die lokale Spiele-App. Klang-Memory läuft vollständig offline direkt auf der Box.');grid.append(info)
 }else if(row.provider==='gallery'){
  const info=document.createElement('p');info.className='source-info';info.textContent=t('gallery_content_hint','Öffnet Fotoalben aus dem lokalen Fotos-Ordner und konfigurierten NAS-Freigaben.');grid.append(info)
 }else if(row.provider==='coloring-book'){
  const info=document.createElement('p');info.className='source-info';info.textContent=t('coloring_book_content_hint','Öffnet die lokale Malbuch-App mit freiem Malen und MuPi-Ausmalbildern.');grid.append(info)
 }else if(row.source_type!=='library'){
  grid.append(labeledInput(row.source_ref||'',v=>row.source_ref=v,sourceReferenceLabel(row.source_type),{maxLength:2048,placeholder:t('source_reference_placeholder','URL, URI, ID oder Pfad')}));
 }else{
  const info=document.createElement('p');info.className='source-info';info.textContent=t('local_library_hint','Verwendet die komplette lokale Medienbibliothek.');grid.append(info)
 }
 if(row.provider==='local-library'||row.provider==='nas-library'){const rfidRowSlot=document.createElement('div');rfidRowSlot.className='spotify-manager';grid.append(rfidRowSlot);renderLocalFolderRFID(rfidRowSlot,row)}
 if((row.provider==='podcast'||row.provider==='tidal'&&['album','playlist','track'].includes(row.source_type))&&!row.collection){
  const rfidSlot=document.createElement('div');rfidSlot.className='spotify-manager';grid.append(rfidSlot);
  void rfidIsEnabled().then(enabled=>renderRFIDAssignControl(rfidSlot,'navigation-row',row.id,enabled,true));
  if(row.provider==='podcast')globalThis.mupiboxPodcastSelection?.(grid,row)
 }
 box.append(head,grid);return box
}
function categoryRowsForDisplay(category){
 const mode=category.sort_mode||'alpha_asc';
 const visible=new Set(categoryTopLevelRows(category).map(row=>row.id));
 const rows=(category.rows||[]).map((row,index)=>({row,index})).filter(entry=>visible.has(entry.row.id));
 if(mode==='manual')return rows;
 const direction=mode==='alpha_desc'?-1:1;
 const language=activeContentLanguage();
 return rows.sort((a,b)=>{
  const rowSortName=row=>row.provider==='podcast'
   ?(podcastMetadata(row.source_ref)?.title||labelFor(row.labels,row.id))
   :row.collection?labelFor(row.labels,row.id):(mediaWizardProviderLabel(row.provider)+' '+row.id);
  const left=rowSortName(a.row),right=rowSortName(b.row);
  const result=left.localeCompare(right,language,{sensitivity:'base',numeric:true});
  return result===0?a.index-b.index:result*direction
 })
}
// Clicking the overview arrows should also work when alphabetic sorting is
// selected. Preserve the exact order currently shown (including its hidden
// mixed-collection members), then apply the move and switch to manual order.
function moveVisibleMedia(category,rowID,direction){
 const visible=categoryRowsForDisplay(category);
 const index=visible.findIndex(entry=>entry.row.id===rowID);
 const target=index+direction;
 if(index<0||target<0||target>=visible.length)return false;
 const reordered=visible.map(entry=>entry.row);
 [reordered[index],reordered[target]]=[reordered[target],reordered[index]];
 const slots=visible.map(entry=>entry.index).sort((a,b)=>a-b);
 slots.forEach((slot,i)=>{category.rows[slot]=reordered[i]});
 category.sort_mode='manual';
 return true
}
// Content editor saves the complete navigation atomically. Serializing writes prevents
// a slow earlier PUT from overwriting a newer user edit. Keep the live object and focus;
// replacing navigation with an older server response would lose intermediate typing.
const NAV_AUTOSAVE_DELAY_MS=900;
let navLastSavedJSON=null,navSaveTimer=null,navSaveInFlight=null,navAutosaveReady=false,navSaveState='idle';
function navSaveStatus(state){
 navSaveState=state;
 const node=$('navigation-save-status'),retry=$('save-navigation');
 if(node){
  const messages={
   idle:['',''],
   pending:['Änderungen noch nicht gespeichert','Changes not saved yet'],
   saving:['Speichert …','Saving …'],
   saved:['Gespeichert','Saved'],
   error:['Speichern fehlgeschlagen – Änderungen sind noch vorhanden. Erneut versuchen.','Save failed – changes are still here. Retry.']
  };
  node.textContent=(messages[state]||messages.idle)[locale==='de'?0:1];
  node.dataset.state=state;
 }
 if(retry){
  // Keep a visible manual save action in Content, even when autosave is on.
  // Keep the manual confirmation available even after autosave has finished.
  retry.hidden=false;
  retry.disabled=state==='saving'||state==='idle';
  retry.setAttribute('aria-busy',String(state==='saving'));
  retry.textContent=state==='saving'?t('navigation_save_saving','Speichert …'):t('save','Speichern');
 }
}
// Rows with own files that were not there before this save.
function newOwnRows(before,after){
 const rows=json=>{try{return (JSON.parse(json).categories||[]).flatMap(c=>c.rows||[])}catch{return []}};
 const known=new Set(rows(before).map(r=>r.id));
 return before?rows(after).filter(r=>(r.provider==='local-library'||r.provider==='nas-library')&&!known.has(r.id)).map(r=>r.id):[];
}
function queueNavigationAutosave(delay=NAV_AUTOSAVE_DELAY_MS){
 if(!navAutosaveReady)return;
 clearTimeout(navSaveTimer);
 if(JSON.stringify(navigation)===navLastSavedJSON&&!navSaveInFlight){
  navSaveStatus('saved');return;
 }
 navSaveStatus('pending');
 navSaveTimer=setTimeout(()=>{void saveNavigationPending()},delay);
}
async function saveNavigationPending(){
 clearTimeout(navSaveTimer);navSaveTimer=null;
 if(!navAutosaveReady)return false;
 // A previous write must finish before the next whole-document PUT can start.
 if(navSaveInFlight)await navSaveInFlight;
 const payload=JSON.stringify(navigation);
 if(payload===navLastSavedJSON){navSaveStatus('saved');return true;}
 navSaveStatus('saving');
 const write=(async()=>{
  try{
   await request('/api/admin/navigation',{method:'PUT',body:payload});
   const added=newOwnRows(navLastSavedJSON,payload);
   navLastSavedJSON=payload;
   if(added.length)void globalThis.mupiboxNewRows?.(added);
   void refreshContentStorage().catch(error=>console.warn('Content storage refresh failed:',error));
   return true
  }catch(error){
   console.error('Content autosave failed:',error);
   return false
  }
 })();
 navSaveInFlight=write;
 const ok=await write;
 if(navSaveInFlight===write)navSaveInFlight=null;
 if(JSON.stringify(navigation)!==payload){
  // Even if the old request failed, the current edit can supersede it.
  queueNavigationAutosave(250);
 }else if(ok)navSaveStatus('saved');
 else navSaveStatus('error');
 return ok;
}
function initNavigationAutosave(){
 const editor=$('navigation-view');
 // Delegate to the stable page container; renderNavigation rebuilds child inputs.
 // A click on Expand/Collapse is ignored because only changed serialized values
 // trigger a PUT. The microtask runs after the controls' own change handlers.
 for(const event of ['input','change','click']){
  editor.addEventListener(event,e=>{
   if(!e.target.closest('#categories')&&e.target.id!=='add-category')return;
   queueMicrotask(()=>queueNavigationAutosave());
  });
 }
 document.addEventListener('visibilitychange',()=>{
  if(document.hidden&&navAutosaveReady&&JSON.stringify(navigation)!==navLastSavedJSON)void saveNavigationPending();
 });
 window.addEventListener('beforeunload',e=>{
  if(!navAutosaveReady||JSON.stringify(navigation)===navLastSavedJSON)return;
  e.preventDefault();e.returnValue='';
 });
}
function renderNavigation(){
 const root=$('categories');root.replaceChildren();
 const language=activeContentLanguage();
 navigation.categories.forEach((category,ci)=>{
  category.rows=category.rows||[];
  const open=expandedCategories.has(category);
  const card=document.createElement('section');card.className='category';card.classList.toggle('is-collapsed',!open);
  const head=document.createElement('div');head.className='category-head';
  const toggle=document.createElement('button');toggle.type='button';toggle.className='content-editor-toggle category-toggle';toggle.title=open?t('collapse','Zuklappen'):t('expand','Aufklappen');
  const chevron=document.createElement('span');chevron.className='content-editor-chevron';chevron.textContent=open?'−':'+';
  const summary=document.createElement('span');summary.className='content-editor-summary';
  const title=document.createElement('strong');title.textContent=labelFor(category.labels,category.id);
  const meta=document.createElement('small');meta.textContent=categoryEditorSummary(category);
  summary.append(title,meta);toggle.append(chevron,categoryProviderIcons(category),summary);
  toggle.onclick=()=>{open?expandedCategories.delete(category):expandedCategories.add(category);renderNavigation()};
  head.append(toggle,actions(navigation.categories,ci,()=>{navigation.categories.splice(ci,1);renderNavigation()}));

  const body=document.createElement('div');body.className='category-body';body.hidden=!open;
  const grid=document.createElement('div');grid.className='category-grid';
  const labels=ensureLabels(category);
  grid.append(labeledInput(labels[language]||'',v=>{labels[language]=v;title.textContent=v||labelFor(labels,category.id)},t('name','Name'),{maxLength:160}));
  const classicCategory=renderClassicCategorySetting(category);if(classicCategory)grid.append(classicCategory);
  if(open)grid.append(categoryPictureEditor(category.id));
  const categoryAdvanced=document.createElement('details');categoryAdvanced.className='media-advanced category-advanced';categoryAdvanced.style.gridColumn='1/-1';
  const categoryAdvancedSummary=document.createElement('summary');categoryAdvancedSummary.textContent=t('advanced_settings','Erweiterte Einstellungen');
  const categoryAdvancedGrid=document.createElement('div');categoryAdvancedGrid.className='category-grid media-advanced-grid';
  categoryAdvancedGrid.append(
   labeledSelect(category.sort_mode||'alpha_asc',v=>{category.sort_mode=v;renderNavigation()},t('category_sort_mode','Medien in Kategorie sortieren'),[
    {value:'alpha_asc',label:t('sort_alpha_asc','Alphabetisch A → Z')},
    {value:'alpha_desc',label:t('sort_alpha_desc','Alphabetisch Z → A')},
    {value:'manual',label:t('sort_manual','Manuell (Reihenfolge wie hinzugefügt)')}
   ])
  );
  categoryAdvanced.append(categoryAdvancedSummary,categoryAdvancedGrid);grid.append(categoryAdvanced);
  const flattenEligible=category.rows.length===1&&category.rows[0].provider==='spotify';
  if(flattenEligible){
   const flatten=document.createElement('label');flatten.className='toggle category-flatten-toggle';
   const checkbox=document.createElement('input');checkbox.type='checkbox';checkbox.checked=!!category.flatten_children;
   checkbox.onchange=()=>{category.flatten_children=checkbox.checked};
   const text=document.createElement('span');text.textContent=t('category_flatten_children','Inhalt des Mediums direkt anzeigen');
   flatten.append(checkbox,text);grid.append(flatten);
   const hint=document.createElement('p');hint.className='hint category-flatten-hint';hint.textContent=t('category_flatten_children_hint','Bei genau einem browsbaren Spotify-Medium zeigt die Home-Zeile dessen Inhalte direkt. Fehlen Cache/Daten oder passt die Kategorie nicht mehr, bleibt automatisch die normale Medienkarte sichtbar.');
   grid.append(hint)
  }else if(category.flatten_children){
   const hint=document.createElement('p');hint.className='hint';hint.textContent=t('category_flatten_inactive_hint','Direktanzeige ist gespeichert, wird für diese Kategorieform aber derzeit nicht angewendet.');
   grid.append(hint)
  }

  const media=document.createElement('div');media.className='rows';
  const mediaTitle=document.createElement('div');mediaTitle.className='rows-title';
  const mediaHeading=document.createElement('h2');mediaHeading.textContent=t('assigned_media','Zugeordnete Medien');
  const mediaCount=document.createElement('span');mediaCount.className='content-count-badge';mediaCount.textContent=contentCountLabel(categoryTopLevelRows(category).length);
  mediaTitle.append(mediaHeading,mediaCount);media.append(mediaTitle);
  if(!categoryTopLevelRows(category).length){
   const empty=document.createElement('p');empty.className='hint content-editor-empty';empty.textContent=t('empty_category','Noch keine Medien zugeordnet.');
   media.append(empty)
  }
  const visibleRows=categoryRowsForDisplay(category);
  const visibleIndices=visibleRows.map(item=>item.index);
  visibleRows.forEach(({row,index})=>media.append(renderMediaSource(row,category,index,{visibleIndices})));
  const add=document.createElement('button');add.type='button';add.className='add-media';add.textContent=t('add_media_here','＋ Medienquelle hier hinzufügen');
  add.onclick=()=>openAddMediaWizard(category.id);
  media.append(add);body.append(grid,media);card.append(head,body);root.append(card)
 });
 renderCommunityCategorySettings();
 queueNavigationAutosave();
}
// runStep: a single Admin bootstrap step (fetch+render, or render alone)
// that must never take down the rest of Admin with it. Each step logs its
// own failure via message() and returns whether it succeeded -- load()
// below runs every step regardless of earlier failures, so one broken
// section (a bad response shape, a DOM/JS bug in one render function)
// degrades to a visible error instead of leaving the entire content area
// blank and "Lade ..." stuck forever (see git history around commit
// 9d1a2c4, which is exactly how the Admin UI broke previously -- a single
// uncaught TypeError inside the one all-or-nothing try block aborted
// bootstrap() before it ever cleared the loading state).
async function runStep(label,fn){
 try{await fn();return true}
 catch(error){console.error('Admin step failed: '+label,error);message(label+': '+error.message,true);return false}
}
async function load(){
 setMupiLoading('bootstrap',true,t('mupi_loading_initializing','MuPiBox wird geladen …'));
 var required=await runStep('settings/navigation',async()=>{
  const [s,n,d,ns,storage]=await Promise.all([request('/api/admin/settings'),request('/api/admin/navigation'),request('/api/admin/local-directories'),request('/api/admin/nas/sources').catch(()=>({sources:[]})),request('/api/admin/storage').catch(()=>null)]);
  settings=s;localDirectories=d.directories||[];localRoot=d.root||localRoot;nasSources=ns.sources||[];navigation=n;contentStorageStatus=storage;
  if(s.admin_language_auto_detect){
   const detected=browserAdminLanguage();
   try{
    const result=await request('/api/admin/settings/admin-language',{method:'PUT',body:JSON.stringify({admin_language:detected})});
    s.admin_language=result.admin_language||detected;s.admin_language_auto_detect=false;settings=s
   }catch(error){console.warn('Admin browser-language detection failed:',error)}
  }
  await setLocale(s.admin_language||'en');
  fillSettings(s);
  if(typeof adminResetDirtyBaselines==='function')adminResetDirtyBaselines();
  renderContentStorage();
  renderNavigation();
  navLastSavedJSON=JSON.stringify(navigation);navAutosaveReady=true;navSaveStatus('saved');
  syncMobileDashboardSettings();
  refreshMobileDashboard(true);
 });
 // Phase 11 round 3, §10: the Admin shell and primary Box settings are
 // already usable at this point -- surface that immediately instead of
 // leaving "Lade..." up while the slower secondary status panels below
 // (measured: /api/admin/system alone can take ~2s, dominated by
 // systemd-analyze) still load. Each remaining panel keeps its own
 // section-specific loading/error state via runStep/message().
 $('state').textContent=required?t('sqlite_connected','SQLite verbunden'):t('error','Fehler');
 setMupiLoading('bootstrap',false);
 // These five are independent of each other (password-state only reads
 // the already-loaded `settings` above) -- run them in parallel instead
 // of one sequential chain, so a slow one (system-status) no longer
 // delays the others behind it.
 await Promise.all([
  runStep('system-sounds',async()=>{await loadSystemSounds()}),
  runStep('password-state',async()=>{renderPasswordState()}),
  runStep('app-pairings',async()=>{await loadAppPairings()}),
  runStep('app-backgrounds',async()=>{await loadAppBackgrounds()}),
  runStep('splash-status',async()=>{await loadSplashStatus()}),
  runStep('splash-designer',async()=>{await loadSplashDesigner()}),
  runStep('system-status',async()=>{
   const sys=await request('/api/admin/system').catch(()=>null);
   systemStatus=sys;
   renderSystemStatus();
  }),
  runStep('samba-status',async()=>{
   const samba=await request('/api/admin/samba').catch(()=>null);
   sambaStatus=samba?.runtime||null;
   renderSambaStatus();
  }),
  runStep('audible-library',async()=>{await loadAudibleLibrary()}),
  runStep('hostname',async()=>{loadHostname()}),
 ]);
}
let aboutLoaded=false;
async function loadAbout(){
 if(aboutLoaded)return;
 try{
  const data=await request('/api/admin/about');
  $('about-product').textContent=data.product||'MuPiBox NG';
  $('about-version').textContent=data.version||'?';
  $('about-license-name').textContent=data.license_name||'—';
  $('about-website').textContent=(data.website||'https://mupibox.de').replace(/^https?:\/\//,'');
  $('about-website').href=data.website||'https://mupibox.de';
  const notificationLicenseList=$('about-notification-sounds-list');
  if(notificationLicenseList){
   notificationLicenseList.replaceChildren();
   (data.notification_sounds||[]).forEach(sound=>{
    const card=document.createElement('div');
    card.className='about-sound-license';
    const header=document.createElement('div'),name=document.createElement('strong'),license=document.createElement('span');
    name.textContent=sound.name||sound.id;
    license.textContent=sound.license||'—';
    license.className='about-sound-license-tag';
    header.append(name,license);
    const origin=document.createElement('small');
    origin.textContent=(locale==='de'?'Urheber/Quelle: ':'Creator/source: ')+(sound.author||'—');
    card.append(header,origin);
    if(sound.source_url&&/^https:\/\/freesound\.org\//.test(sound.source_url)){
     const link=document.createElement('a');
     link.href=sound.source_url;
     link.target='_blank';
     link.rel='noopener noreferrer';
     link.textContent=locale==='de'?'Originalquelle auf Freesound öffnen ↗':'View original on Freesound ↗';
     card.append(link);
    }
    notificationLicenseList.append(card);
   });
  }
  $('about-third-party').textContent=data.third_party_notices||'';
  $('about-license-text').textContent=data.license||'';
  $('about-notice').textContent=data.notice||'';
  const licenseFiles=$('about-license-files');licenseFiles.replaceChildren();
  Object.entries(data.license_texts||{}).sort(([a],[b])=>a.localeCompare(b)).forEach(([name,content])=>{
   const details=document.createElement('details');
   const summary=document.createElement('summary');summary.textContent=t('about_license_text','Lizenztext: {name}').replace('{name}',name);
   const pre=document.createElement('pre');pre.className='legal-text';pre.textContent=content||'';
   details.append(summary,pre);licenseFiles.append(details)
  });
  aboutLoaded=true
 }catch(error){message(t('about_load_error','About information could not be loaded: {error}').replace('{error}',error.message),true)}
}


// Local photo folder selection is persisted independently of box.settings.
// Fetch children lazily so the admin UI never traverses the full media tree.
let galleryLocalSelection={configured:false,paths:[]};
function renderGalleryLocalSummary(){
 const label=$('gallery-local-summary');if(!label)return;
 label.textContent=galleryLocalSelection.configured
  ?t('gallery_local_selected','{count} lokale Fotoordner ausgewählt').replace('{count}',String((galleryLocalSelection.paths||[]).length))
  :t('gallery_local_legacy','Bisherige Alben aus Fotos-Unterordnern aktiv');
}
async function loadGalleryLocalSelection(){
 const data=await request('/api/admin/gallery/local-folders?path=');
 galleryLocalSelection={configured:!!data.configured,paths:data.paths||[]};
 renderGalleryLocalSummary();
 return data
}
async function saveGalleryLocalPath(path,checked){
 const status=$('gallery-local-save-status');
 status.textContent=t('autosave_pending','Speichert …');
 return queueSettingsMutation(async()=>{
  let paths=[...(galleryLocalSelection.paths||[])];
  if(checked){if(!paths.includes(path))paths.push(path)}
  else paths=paths.filter(p=>p!==path);
  try{
   const saved=await request('/api/admin/gallery/local-folders',
    {method:'PUT',body:JSON.stringify({paths})});
   galleryLocalSelection={configured:!!saved.configured,paths:saved.paths||[]};
   renderGalleryLocalSummary();
   status.textContent=t('autosave_saved','Gespeichert');
  }catch(error){
   status.textContent=t('autosave_failed','Speichern fehlgeschlagen');
   message(error.message,true);
   if(!$('gallery-local-browser').hidden)await openGalleryLocalBrowser();
  }
 })
}
function galleryLocalDirectoryRow(directory,depth){
 const node=document.createElement('div');node.className='nas-tree-node';
 const row=document.createElement('div');row.className='nas-tree-row';
 row.style.setProperty('--nas-depth',String(depth));
 const toggle=document.createElement('button');toggle.type='button';toggle.className='nas-tree-toggle';
 toggle.textContent='+';
 toggle.setAttribute('aria-label',t('nas_expand_folder','Ordner aufklappen'));
 const check=document.createElement('input');check.type='checkbox';check.className='nas-tree-check';
 check.checked=(galleryLocalSelection.paths||[]).includes(directory.path);
 check.setAttribute('aria-label',t('gallery_local_mark','Als Fotoalbum verwenden'));
 check.onchange=()=>void saveGalleryLocalPath(directory.path,check.checked);
 const name=document.createElement('button');name.type='button';name.className='nas-tree-name';
 name.textContent=directory.name;name.title=directory.path;
 const children=document.createElement('div');children.className='nas-tree-children';children.hidden=true;
 let loaded=false;
 const expand=async()=>{
  if(!children.hidden){children.hidden=true;toggle.textContent='+';return}
  if(!loaded){
   toggle.disabled=true;toggle.textContent='…';
   try{
    const data=await request('/api/admin/gallery/local-folders?path='+encodeURIComponent(directory.path));
    children.replaceChildren(...(data.directories||[]).map(child=>galleryLocalDirectoryRow(child,depth+1)));
    loaded=true
   }catch(error){message(error.message,true);toggle.textContent='+';return}
   finally{toggle.disabled=false}
  }
  if(!children.childNodes.length){toggle.textContent='·';toggle.disabled=true;return}
  children.hidden=false;toggle.textContent='−'
 };
 toggle.onclick=expand;name.onclick=expand;
 row.append(toggle,check,name);node.append(row,children);
 return node
}
async function openGalleryLocalBrowser(){
 try{
  const data=await loadGalleryLocalSelection();
  $('gallery-local-browser').hidden=false;
  $('gallery-local-root-path').textContent=data.root||'/srv/mupibox/music';
  $('gallery-local-root').checked=galleryLocalSelection.paths.includes('');
  $('gallery-local-save-status').textContent='';
  $('gallery-local-directories').replaceChildren(...(data.directories||[]).map(dir=>galleryLocalDirectoryRow(dir,0)));
 }catch(error){message(error.message,true)}
}

// Dedicated photo directory selection reuses the existing mounted NAS and
// safe folder-browse endpoint. Neither SMB credentials nor music paths are
// changed by this editor.
function renderGalleryNASMounts(){
 const container=$('gallery-nas-mounts');if(!container)return;
 container.replaceChildren();
 if(!nasMounts.length){
  const p=document.createElement('p');p.className='hint';
  p.textContent=t('gallery_nas_none','Bitte zuerst unter NAS eine Freigabe einrichten.');
  container.append(p);return
 }
 nasMounts.forEach(mount=>{
  const row=document.createElement('div');row.className='device-row nas-row';
  const summary=document.createElement('span');
  const name=document.createElement('strong');name.textContent=mount.name||mount.id;
  const detail=document.createElement('small');
  detail.textContent=mount.gallery_paths_configured
   ?t('gallery_nas_selected','{count} ausgewählte Fotoordner').replace('{count}',String((mount.gallery_paths||[]).length))
   :t('gallery_nas_legacy','Bisherige Fotos-Unterordner aktiv');
  summary.append(name,document.createElement('br'),detail);
  const button=document.createElement('button');button.type='button';
  button.textContent=t('gallery_nas_choose','Fotoordner wählen');
  button.disabled=!mount.enabled||!mount.status?.mounted;
  button.onclick=()=>openGalleryNASBrowser(mount.id);
  row.append(summary,button);container.append(row)
 })
}
async function saveGalleryNASPath(id,path,checked){
 const status=$('gallery-nas-save-status');
 if(status)status.textContent=t('autosave_pending','Speichert …');
 return queueSettingsMutation(async()=>{
  const mount=nasMountByID(id);if(!mount)return;
  let paths=[...(mount.gallery_paths||[])];
  if(checked){if(!paths.includes(path))paths.push(path)}
  else paths=paths.filter(p=>p!==path);
  try{
   const saved=await request('/api/admin/nas/'+encodeURIComponent(id)+'/gallery-paths',
    {method:'PUT',body:JSON.stringify({paths})});
   Object.assign(mount,saved);
   renderGalleryNASMounts();
   if(status)status.textContent=t('autosave_saved','Gespeichert');
  }catch(error){
   if(status)status.textContent=t('autosave_failed','Speichern fehlgeschlagen');
   message(error.message,true);
   if(galleryNASBrowseID===id)await openGalleryNASBrowser(id)
  }
 })
}
function galleryNASDirectoryRow(id,directory,depth){
 const mount=nasMountByID(id);
 const node=document.createElement('div');node.className='nas-tree-node';
 const row=document.createElement('div');row.className='nas-tree-row';
 row.style.setProperty('--nas-depth',String(depth));
 const toggle=document.createElement('button');toggle.type='button';toggle.className='nas-tree-toggle';
 toggle.textContent='+';toggle.setAttribute('aria-label',t('nas_expand_folder','Ordner aufklappen'));
 const check=document.createElement('input');check.type='checkbox';check.className='nas-tree-check';
 check.checked=(mount?.gallery_paths||[]).includes(directory.path);
 check.setAttribute('aria-label',t('gallery_nas_mark','Als Fotoalbum verwenden'));
 check.onchange=()=>{void saveGalleryNASPath(id,directory.path,check.checked)};
 const name=document.createElement('button');name.type='button';name.className='nas-tree-name';
 name.textContent=directory.name;name.title=directory.path;
 const children=document.createElement('div');children.className='nas-tree-children';children.hidden=true;
 let loaded=false;
 const open=async()=>{
  if(!children.hidden){children.hidden=true;toggle.textContent='+';return}
  if(!loaded){
   toggle.disabled=true;toggle.textContent='…';
   try{
    const data=await request('/api/admin/nas/'+encodeURIComponent(id)+'/browse?path='+encodeURIComponent(directory.path));
    children.replaceChildren(...(data.directories||[]).map(child=>galleryNASDirectoryRow(id,child,depth+1)));
    loaded=true
   }catch(error){message(error.message,true);toggle.textContent='+';return}
   finally{toggle.disabled=false}
  }
  if(!children.childNodes.length){toggle.textContent='·';toggle.disabled=true;return}
  children.hidden=false;toggle.textContent='−'
 };
 toggle.onclick=open;name.onclick=open;
 row.append(toggle,check,name);node.append(row,children);return node
}
async function openGalleryNASBrowser(id){
 const mount=nasMountByID(id);if(!mount)return;
 try{
  const data=await request('/api/admin/nas/'+encodeURIComponent(id)+'/browse?path=');
  galleryNASBrowseID=id;
  $('gallery-nas-browser').hidden=false;
  $('gallery-nas-browser-title').textContent=mount.name||id;
  $('gallery-nas-path').textContent='\\\\'+mount.server+'\\'+mount.share;
  $('gallery-nas-root').checked=(mount.gallery_paths||[]).includes('');
  $('gallery-nas-save-status').textContent='';
  $('gallery-nas-directories').replaceChildren(...(data.directories||[]).map(dir=>galleryNASDirectoryRow(id,dir,0)));
 }catch(error){message(error.message,true)}
}

function nasSourceDisplayLabel(source){
 return source.label+(source.filtered_parent?' · '+t('nas_filtered_parent_label','Only checked subfolders'):'')
}
function nasMountByID(id){return nasMounts.find(item=>item.id===id)||null}
function nasStatusText(item){
 const status=item?.status||{};
 if(status.mounted)return t('nas_connected','Verbunden');
 if(status.error)return t('nas_error','Fehler')+': '+status.error;
 if(item?.enabled&&item?.ssid&&status.current_ssid!==item.ssid)return t('nas_waiting_ssid','Wartet auf WLAN')+' '+item.ssid;
 return item?.enabled?t('nas_disconnected','Nicht verbunden'):t('disabled','Deaktiviert')
}
function renderNASMounts(){
 const root=$('nas-list');if(!root)return;root.replaceChildren();
 if(!nasMounts.length){const p=document.createElement('p');p.className='hint';p.textContent=t('nas_empty','Noch keine NAS-Freigabe eingerichtet.');root.append(p);return}
 nasMounts.forEach(item=>{
  const row=document.createElement('div');row.className='device-row nas-row';
  const text=document.createElement('span');
  const title=document.createElement('strong');title.textContent=item.name||item.id;
  const localCopy=item.local_copy||{};
  const localCopyText=(localCopy.selected||0)>0
   ?' · '+t('nas_local_copy_summary','Lokal: {count} Auswahl · {size}').replace('{count}',localCopy.selected||0).replace('{size}',formatBytes(Number(localCopy.local_bytes||0)))+(localCopy.copies||[]).map(copy=>nasMirrorPausedText(copy.code)).filter((text,i,all)=>text&&all.indexOf(text)===i).map(text=>' · '+text).join('')
   :'';
  const detail=document.createElement('small');detail.textContent=nasLocation(item)+' · '+nasStatusText(item)+' · '+((item.media_paths||[]).includes('')?t('nas_selected_whole','Gesamte Freigabe'):t('nas_selected_count','{count} NAS-Medienordner').replace('{count}',(item.media_paths||[]).length))+' · '+t('nas_scan_excluded_count','{count} Scan-Ausschlüsse').replace('{count}',(item.music_exclude_paths||[]).length)+localCopyText;
  text.append(title,document.createElement('br'),detail);
  const actions=document.createElement('div');actions.className='toolbar';
  const browse=document.createElement('button');browse.type='button';browse.textContent=t('nas_choose_folders','Ordner wählen');browse.disabled=!item.status?.mounted;browse.onclick=()=>openNASBrowser(item.id,'');
  const sync=document.createElement('button');sync.type='button';sync.textContent=t('nas_copy_update','Lokale Kopien aktualisieren');sync.hidden=!(localCopy.selected>0);sync.disabled=!item.status?.mounted;sync.onclick=()=>runNASLocalCopy(item.id);
  const edit=document.createElement('button');edit.type='button';edit.textContent=t('edit','Bearbeiten');edit.onclick=()=>openNASEditor(item);
  const del=document.createElement('button');del.type='button';del.className='danger';del.textContent=t('delete','Löschen');del.onclick=()=>deleteNASMount(item.id);
  actions.append(browse,sync,edit,del);row.append(text,actions);root.append(row)
 })
}
function toggleNASCredentials(){
 const guest=$('nas-auth').value==='guest';
 $('nas-credentials').hidden=guest
}
function toggleNASProtocol(){
 const webdav=$('nas-protocol').value==='webdav';
 $('nas-smb-fields').hidden=webdav;$('nas-webdav-fields').hidden=!webdav;$('nas-domain-field').hidden=webdav
}
// SMB shares show as \\server\share, WebDAV shares as their URL.
function nasLocation(item){
 return item?.protocol==='webdav'?String(item.url||''):'\\\\'+(item?.server||'')+'\\'+(item?.share||'')
}
function openNASEditor(item=null){
 nasEditID=item?.id||'';
 $('nas-editor').hidden=false;
 $('nas-editor-title').textContent=item?t('nas_edit','NAS-Freigabe bearbeiten'):t('nas_new','Neue NAS-Freigabe');
 $('nas-name').value=item?.name||'';
 $('nas-protocol').value=item?.protocol==='webdav'?'webdav':'smb';
 $('nas-url').value=item?.url||'';
 $('nas-insecure-tls').checked=!!item?.insecure_tls;
 $('nas-server').value=item?.server||'';
 $('nas-share').value=item?.share||'';
 $('nas-auth').value=item?.auth_mode||'password';
 $('nas-username').value=item?.username||'';
 $('nas-domain').value=item?.domain||'';
 $('nas-password').value='';
 $('nas-ssid').value=item?.ssid||'';
 $('nas-enabled').checked=item?!!item.enabled:true;
 toggleNASCredentials();toggleNASProtocol()
}
function closeNASEditor(){nasEditID='';$('nas-editor').hidden=true;$('nas-password').value=''}
function nasRequestBody(item){
 return {
  name:$('nas-name').value.trim(),protocol:$('nas-protocol').value,url:$('nas-url').value.trim(),insecure_tls:$('nas-insecure-tls').checked,
  server:$('nas-server').value.trim(),share:$('nas-share').value.trim(),
  auth_mode:$('nas-auth').value,username:$('nas-username').value.trim(),domain:$('nas-domain').value.trim(),
  password:$('nas-password').value,ssid:$('nas-ssid').value.trim(),enabled:$('nas-enabled').checked,
  media_paths:item?.media_paths||[],local_copies:item?.local_copies||[]
 }
}
async function saveNASMount(){
 if(!authState.protected){message(t('admin_password_required_for_credentials','Zum Ändern von Zugangsdaten muss zuerst ein Admin-Passwort eingerichtet werden.'),true);return}
 const existing=nasEditID?nasMountByID(nasEditID):null;
 try{
  const path=nasEditID?'/api/admin/nas/'+encodeURIComponent(nasEditID):'/api/admin/nas';
  await request(path,{method:nasEditID?'PUT':'POST',body:JSON.stringify(nasRequestBody(existing))});
  closeNASEditor();message(t('nas_saved','NAS-Freigabe gespeichert.'));
  await loadNASMounts();setTimeout(()=>loadNASMounts().catch(()=>{}),1400)
 }catch(error){message(error.message,true)}
}
async function deleteNASMount(id){
 if(!confirm(t('nas_delete_confirm','NAS-Freigabe wirklich löschen? Die Dateien auf dem NAS und bereits in die lokale Musikbibliothek kopierte Dateien bleiben unverändert.')))return;
 try{await request('/api/admin/nas/'+encodeURIComponent(id),{method:'DELETE'});if(nasBrowseID===id)closeNASBrowser();await loadNASMounts();message(t('nas_deleted','NAS-Freigabe gelöscht.'))}catch(error){message(error.message,true)}
}
async function loadNASSources(){
 try{const data=await request('/api/admin/nas/sources');nasSources=data.sources||[]}catch(_){nasSources=[]}
}
async function loadNASMounts(){
 const data=await request('/api/admin/nas');nasMounts=data.mounts||[];renderNASMounts();renderGalleryNASMounts();
 if(typeof loadNASTrash==='function')void loadNASTrash();
 void loadGalleryLocalSelection().catch(()=>{});
 await loadNASSources()
}
function renderNASScanStatus(status){
 const panel=$('nas-scan-status');if(!panel)return;
 const state=String(status?.state||'idle');
 panel.hidden=state==='idle';if(panel.hidden)return;
 panel.dataset.state=state;
 const busy=state==='scanning'||state==='queued';
 const names={queued:['nas_scan_queued','NAS-Scan vorgemerkt'],scanning:['nas_scan_running','NAS-Medien werden eingelesen'],complete:['nas_scan_complete','NAS-Scan abgeschlossen'],partial:['nas_scan_partial','NAS-Scan mit Fehlern beendet'],error:['nas_scan_error','NAS-Scan fehlgeschlagen']};
 const label=names[state]||names.scanning;
 $('nas-scan-title').textContent=t(label[0],label[1]);
 const progress=$('nas-scan-progress');
 if(busy)progress.removeAttribute('value');else progress.value=1;
 const secs=status?.started_at?Math.max(0,Math.round((new Date(status.finished_at||Date.now()).getTime()-new Date(status.started_at).getTime())/1000)):0;
 const elapsed=Number.isFinite(secs)?secs:0;
 $('nas-scan-time').textContent=elapsed?t('nas_scan_elapsed','Dauer: {seconds} s').replace('{seconds}',String(elapsed)):'';
 const fmt=new Intl.NumberFormat(locale||'de');
 const counts=t('nas_scan_counts','{dirs} Ordner · {files} Dateien geprüft · {audio} Audiodateien erkannt')
  .replace('{dirs}',fmt.format(status?.directories||0)).replace('{files}',fmt.format(status?.files||0)).replace('{audio}',fmt.format(status?.audio_files||0));
 const sourceCount=status?.sources_total>0?t('nas_scan_sources',' · Quellen: {done}/{total}').replace('{done}',status.sources_complete||0).replace('{total}',status.sources_total):'';
 // Tags are only read for files not yet in the metadata cache (first scan).
 const tagCount=status?.tags_queued>0?t('nas_scan_tags',' · Titelinfos gelesen: {done}/{total}').replace('{done}',fmt.format(status.tags_read||0)).replace('{total}',fmt.format(status.tags_queued)):'';
 $('nas-scan-counts').textContent=counts+sourceCount+tagCount;
 let detail='';
 if(state==='queued')detail=t('nas_scan_waiting','Wartet auf laufende NAS-Arbeiten …');
 else if(state==='scanning'&&status.phase==='preparing')detail=t('nas_scan_local','Lokale Bibliothek wird vorbereitet …');
 else if(state==='scanning'&&status.phase==='finalizing')detail=t('nas_scan_finishing','Medienindex wird übernommen …');
 else if(state==='scanning')detail=(status.nas_name||'NAS')+(status.path?' · '+status.path:'');
 else if(status.error)detail=status.error;
 else detail=t('nas_scan_done_hint','Die Medienbibliothek ist aktualisiert.');
 $('nas-scan-path').textContent=detail;
}
async function pollNASScanStatus(){
 try{renderNASScanStatus(await request('/api/admin/nas/scan-status'))}catch(_){ /* old boxes without scan endpoint */ }
}
function stopNASScanPolling(){if(nasScanPollTimer){clearInterval(nasScanPollTimer);nasScanPollTimer=null}}
function startNASScanPolling(){stopNASScanPolling();void pollNASScanStatus();nasScanPollTimer=setVisibleInterval(pollNASScanStatus,2000)}
function stopNASLocalCopyPolling(){if(nasLocalCopyPollTimer){clearInterval(nasLocalCopyPollTimer);nasLocalCopyPollTimer=null}}
function closeNASBrowser(){stopNASLocalCopyPolling();nasBrowseID='';nasBrowsePath='';$('nas-browser').hidden=true}
function nasMirrorPausedText(code){
 if(code==='mirror_paused_empty')return t('nas_mirror_paused_empty','Spiegeln angehalten: Der NAS-Ordner ist leer. Auf der Box wurde nichts entfernt.');
 if(code==='mirror_paused_many')return t('nas_mirror_paused_many','Spiegeln angehalten: Auf dem NAS fehlt mehr als die Hälfte der Dateien. Ist das gewollt, drücke „Lokale Kopien aktualisieren“.');
 return ''
}
function nasLocalCopyStateLabel(state,progress=0,bytes=0,target='',code=''){
 if(state==='error'&&nasMirrorPausedText(code))return nasMirrorPausedText(code);
 if(state==='copying')return t('nas_copy_copying','Kopiert … {progress} %').replace('{progress}',progress||0);
 if(state==='scanning')return t('nas_copy_scanning','Prüfe Dateien …');
 if(state==='queued')return t('nas_copy_queued','Warteschlange');
 if(state==='copied')return t('nas_copy_ready','Lokal · {size}').replace('{size}',formatBytes(Number(bytes||0)))+(target?' · '+target:'');
 if(state==='error')return t('nas_copy_error','Kopierfehler');
 if(state==='waiting')return t('nas_copy_waiting','Wartet auf NAS');
 return ''
}
function nasLocalCopyModeLabel(mode){
 if(mode==='once')return t('nas_copy_once','Einmal kopieren');
 if(mode==='sync')return t('nas_copy_sync','Lokal halten & synchronisieren');
 if(mode==='mirror')return t('nas_copy_mirror','NAS spiegeln (auch Löschungen)');
 return t('nas_copy_none','Nicht kopieren')
}
function updateNASLocalCopyStatusUI(summary){
 const rootStatus=$('nas-local-copy-root-status');
 const copies=summary?.copies||[];
 const byPath=new Map(copies.map(item=>[item.path,item]));
 if(rootStatus){
  const root=byPath.get('');
  rootStatus.textContent=root?nasLocalCopyStateLabel(root.state,root.progress,root.local_bytes,root.target,root.code):''
 }
 document.querySelectorAll('[data-nas-copy-status-path]').forEach(node=>{
  const status=byPath.get(node.dataset.nasCopyStatusPath);
  if(status)node.textContent=nasLocalCopyStateLabel(status.state,status.progress,status.local_bytes,status.target,status.code);
 });
}
async function pollNASLocalCopyStatus(){
 if(!nasBrowseID)return;
 try{
  const summary=await request('/api/admin/nas/'+encodeURIComponent(nasBrowseID)+'/local-copy/status');
  const item=nasMountByID(nasBrowseID);if(item)item.local_copy=summary;
  updateNASLocalCopyStatusUI(summary)
 }catch(_){}
}
function startNASLocalCopyPolling(){stopNASLocalCopyPolling();pollNASLocalCopyStatus();nasLocalCopyPollTimer=setVisibleInterval(pollNASLocalCopyStatus,2000)}
async function runNASLocalCopy(id,path=null){
 try{
  await request('/api/admin/nas/'+encodeURIComponent(id)+'/local-copy/run',{method:'POST',body:JSON.stringify(path===null?{}:{path})});
  message(t('nas_copy_started','Kopieren in die lokale Musikbibliothek gestartet.'));
  if(nasBrowseID===id)startNASLocalCopyPolling();
  setTimeout(()=>loadNASMounts().catch(()=>{}),800)
 }catch(error){message(error.message,true)}
}
function confirmNASMirror(mode){
 return mode!=='mirror'||confirm(t('nas_mirror_confirm','Die Box entfernt dann auch Dateien, die auf dem NAS gelöscht wurden. Sie liegen 30 Tage im Papierkorb. Einschalten?'))
}
async function setNASLocalCopy(id,path,mode){
 try{
  const data=await request('/api/admin/nas/'+encodeURIComponent(id)+'/local-copy',{method:'POST',body:JSON.stringify({path,mode,delete_local:false})});
  const item=nasMountByID(id);if(item&&data.mount)Object.assign(item,data.mount,{local_copy:data.local_copy||item.local_copy});
  await loadNASMounts();
  if(nasBrowseID===id)await openNASBrowser(id,'');
  if(mode==='once')message(t('nas_copy_once_started','Ordner wird einmalig in die lokale Musikbibliothek kopiert.'));
  else if(mode==='sync')message(t('nas_copy_sync_enabled','Ordner wird lokal kopiert und künftig synchronisiert.'));
  else if(mode==='mirror')message(t('nas_mirror_enabled','Die Box spiegelt den Ordner jetzt vom NAS.'));
  else message(t('nas_copy_unlinked','NAS-Kopierverknüpfung beendet. Bereits lokale Dateien bleiben erhalten.'))
 }catch(error){message(error.message,true);if(nasBrowseID===id)await openNASBrowser(id,'').catch(()=>{})}
}
async function copySelectedNASMediaPaths(){
 const item=nasMountByID(nasBrowseID);if(!item)return;
 const paths=item.media_paths||[];
 if(!paths.length){message(t('nas_copy_selected_empty','Bitte zuerst mindestens einen NAS-Medienordner anhaken.'),true);return}
 const mode=$('nas-copy-selected-mode').value||'once';
 if(!confirmNASMirror(mode))return;
 const summary=paths.length===1?paths[0]:t('nas_copy_selected_count','{count} markierte Ordner').replace('{count}',paths.length);
 if(!confirm(t('nas_copy_selected_confirm','{selection} lokal übernehmen? Die bisherige Lokal-Auswahl wird dadurch ersetzt.').replace('{selection}',summary)))return;
 const button=$('nas-copy-selected');button.disabled=true;
 try{
  const data=await request('/api/admin/nas/'+encodeURIComponent(nasBrowseID)+'/local-copy/selected',{method:'POST',body:JSON.stringify({mode})});
  if(data.mount)Object.assign(item,data.mount,{local_copy:data.local_copy||item.local_copy});
  message(mode==='mirror'?t('nas_mirror_enabled','Die Box spiegelt den Ordner jetzt vom NAS.'):mode==='sync'?t('nas_copy_selected_sync_started','Markierte Ordner werden lokal kopiert und künftig synchronisiert.'):t('nas_copy_selected_once_started','Markierte Ordner werden einmalig lokal kopiert.'));
  await loadNASMounts();
  if(nasBrowseID)await openNASBrowser(nasBrowseID,'')
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
function nasCopyModeSelect(id,directory){
 const select=document.createElement('select');select.className='nas-tree-copy-mode';
 [['',t('nas_copy_none','Nicht kopieren')],['once',t('nas_copy_once','Einmal kopieren')],['sync',t('nas_copy_sync','Lokal halten & synchronisieren')],['mirror',t('nas_copy_mirror','NAS spiegeln (auch Löschungen)')]].forEach(([value,label])=>{const option=document.createElement('option');option.value=value;option.textContent=label;select.append(option)});
 select.value=directory.local_copy_mode||'';select.disabled=!!directory.local_copy_inherited;
 select.title=directory.local_copy_inherited?t('nas_copy_inherited','Wird über einen übergeordneten Ordner lokal kopiert'):t('nas_copy_mode','In lokale Musikbibliothek kopieren');
 select.onchange=()=>{if(!confirmNASMirror(select.value)){select.value=directory.local_copy_mode||'';return}setNASLocalCopy(id,directory.path,select.value)};
 return select
}
async function setNASMusicExclusion(id,path,enabled){
 const item=nasMountByID(id);if(!item)return;
 let paths=[...(item.music_exclude_paths||[])];
 if(enabled){if(!paths.includes(path))paths.push(path)}
 else paths=paths.filter(x=>x!==path);
 try{
  const updated=await request('/api/admin/nas/'+encodeURIComponent(id)+'/music-exclusions',
   {method:'PUT',body:JSON.stringify({paths})});
  Object.assign(item,updated);
  renderNASMounts();
  void pollNASScanStatus();
 }catch(error){
  message(error.message,true);
  if(nasBrowseID===id)await openNASBrowser(id,'')
 }
}
function nasTreeRow(id,directory,selected,depth){
 // Legacy "whole share" (media path "") covers every folder; single ticks
 // would be normalised away by the backend, so show them as inherited.
 const wholeShare=selected.includes('');
 const node=document.createElement('div');node.className='nas-tree-node';node.dataset.path=directory.path;node.setAttribute('role','treeitem');node.setAttribute('aria-expanded','false');
 const row=document.createElement('div');row.className='nas-tree-row';row.style.setProperty('--nas-depth',String(depth));
 const toggle=document.createElement('button');toggle.type='button';toggle.className='nas-tree-toggle';toggle.textContent='+';toggle.setAttribute('aria-label',t('nas_expand_folder','Ordner aufklappen'));
 const check=document.createElement('input');check.type='checkbox';check.className='nas-tree-check';
 const inherited=wholeShare||selected.some(path=>path!==''&&directory.path.startsWith(path+'/'));
 check.checked=inherited||selected.includes(directory.path);
 check.indeterminate=!check.checked&&selected.some(path=>path.startsWith(directory.path+'/'));
 check.disabled=inherited;check.setAttribute('aria-label',t('nas_select_folder','Ordner direkt vom NAS als Medienquelle verwenden'));
 if(inherited)check.title=t('nas_root_legacy_inherited','Bereits über den übergeordneten Ordner ausgewählt');
 else if(check.indeterminate)check.title=t('nas_partially_selected','Einige Unterordner ausgewählt');
 const copyMode=nasCopyModeSelect(id,directory);
 // This checkbox changes only the MUSIC scanner, not the photo gallery.
 const excluded=document.createElement('input');excluded.type='checkbox';
 excluded.className='nas-tree-skip-scan';
 excluded.checked=(nasMountByID(id)?.music_exclude_paths||[]).includes(directory.path);
 excluded.title=t('nas_scan_skip_folder','Diesen Verzeichnisbaum beim Musikscan auslassen');
 excluded.setAttribute('aria-label',excluded.title);
 excluded.onchange=()=>void setNASMusicExclusion(id,directory.path,excluded.checked);
 const name=document.createElement('button');name.type='button';name.className='nas-tree-name';name.textContent=directory.name;name.title=directory.path;
 const copyStatus=document.createElement('small');copyStatus.className='nas-tree-copy-status';copyStatus.dataset.nasCopyStatusPath=directory.path;
 copyStatus.textContent=directory.local_copy_inherited?t('nas_copy_inherited','Über übergeordneten Ordner'):nasLocalCopyStateLabel(directory.local_copy_state,directory.local_copy_progress,directory.local_copy_bytes,directory.local_copy_target);
 const children=document.createElement('div');children.className='nas-tree-children';children.hidden=true;children.setAttribute('role','group');
 let loaded=false,leaf=false;
 const toggleNode=async()=>{
  if(leaf)return;
  if(!children.hidden){children.hidden=true;toggle.textContent='+';node.setAttribute('aria-expanded','false');return}
  if(!loaded){
   toggle.disabled=true;toggle.textContent='…';
   try{
    const data=await request('/api/admin/nas/'+encodeURIComponent(id)+'/browse?path='+encodeURIComponent(directory.path));
    const dirs=data.directories||[];
    children.replaceChildren(...dirs.map(child=>nasTreeRow(id,child,nasMountByID(id)?.media_paths||[],depth+1)));
    loaded=true;
    if(!dirs.length){leaf=true;toggle.textContent='·';toggle.classList.add('leaf');node.setAttribute('aria-expanded','false')}
   }catch(error){message(error.message,true);toggle.textContent='+';return}
   finally{toggle.disabled=leaf}
  }
  if(leaf)return;
  children.hidden=false;toggle.textContent='−';node.setAttribute('aria-expanded','true')
 };
 toggle.onclick=toggleNode;name.onclick=toggleNode;
 check.onchange=()=>setNASMediaPath(id,directory.path,check.checked);
 row.append(toggle,check,excluded,copyMode,name,copyStatus);node.append(row,children);return node
}
async function openNASBrowser(id,path=''){
 try{
  const data=await request('/api/admin/nas/'+encodeURIComponent(id)+'/browse?path=');
  nasBrowseID=id;nasBrowsePath='';
  const item=nasMountByID(id);$('nas-browser').hidden=false;$('nas-browser-title').textContent=item?.name||id;
  $('nas-browser-path').textContent=nasLocation(item);
  const selected=item?.media_paths||[];$('nas-root-legacy').hidden=!selected.includes('');
  const rootMode=$('nas-local-copy-current');rootMode.value=data.local_copy_mode||'';rootMode.disabled=!!data.local_copy_inherited;
  $('nas-local-copy-root-status').textContent=nasLocalCopyStateLabel(data.local_copy_state,data.local_copy_progress,data.local_copy_bytes,data.local_copy_target);
  $('nas-local-copy-run-current').hidden=!((item?.local_copies||[]).length);
  const root=$('nas-browser-directories');root.replaceChildren(...(data.directories||[]).map(directory=>nasTreeRow(id,directory,selected,0)));
  startNASLocalCopyPolling()
 }catch(error){message(error.message,true)}
}
async function setNASMediaPath(id,path,enabled){
 const item=nasMountByID(id);if(!item)return;
 let paths=[...(item.media_paths||[])];
 if(enabled){if(!paths.includes(path))paths.push(path)}else paths=paths.filter(value=>value!==path);
 const body={name:item.name,protocol:item.protocol||'smb',url:item.url||'',insecure_tls:!!item.insecure_tls,server:item.server,share:item.share,auth_mode:item.auth_mode,username:item.username||'',domain:item.domain||'',password:'',ssid:item.ssid||'',enabled:!!item.enabled,media_paths:paths,local_copies:item.local_copies||[]};
 try{
  await request('/api/admin/nas/'+encodeURIComponent(id),{method:'PUT',body:JSON.stringify(body)});
  void pollNASScanStatus();
  item.media_paths=paths;renderNASMounts();await loadNASSources();renderNavigation()
 }catch(error){message(error.message,true);await openNASBrowser(id,'').catch(()=>{})}
}
async function rescanNAS(){
 try{await request('/api/admin/nas/rescan',{method:'POST'});void pollNASScanStatus();message(t('nas_rescan_scheduled','NAS-Medien werden im Hintergrund neu eingelesen.'));setTimeout(()=>loadNASMounts().catch(()=>{}),1200)}catch(error){message(error.message,true)}
}

function resetAdminContentScroll(){
 // The desktop sidebar is an independent scroll container: keep its position.
 // Only reset the document/content area when navigating to a new page/tab.
 window.scrollTo(0,0);
 const main=$('admin-main');
 if(main&&main.scrollTop)main.scrollTop=0;
 // Browsers may restore the old scroll when handling a hash change. Reassert
 // after the new view and its subview have been laid out.
 requestAnimationFrame(()=>{
  window.scrollTo(0,0);
  if(main&&main.scrollTop)main.scrollTop=0;
 });
}
let mqttSettingsLoading=false;
async function loadMQTTSettings(save=false){
 if(mqttSettingsLoading)return;
 mqttSettingsLoading=true;
 $('mqtt-save').disabled=true;$('mqtt-refresh').disabled=true;
 try{
  const get=id=>$('mqtt-'+id);
  const payload={enabled:get('enabled').checked,host:get('host').value.trim(),port:Number(get('port').value),tls:get('tls').checked,username:get('username').value,prefix:get('prefix').value.trim(),interval:Number(get('interval').value),control:get('control').checked,notify:get('notify').checked,power:get('power').checked,discovery:get('discovery').checked,screenshot:get('screenshot').checked,parental:get('parental').checked,classic:get('classic').checked,classic_discovery:get('classic_discovery').checked,classic_topic:get('classic_topic').value.trim(),client_id:get('client_id').value.trim(),device_name:get('device_name').value.trim(),discovery_prefix:get('discovery_prefix').value.trim(),idle_interval:Number(get('idle_interval').value),keep_alive:Number(get('keep_alive').value)};
  if(get('clear-password').checked)payload.password='';
  else if(get('password').value!=='')payload.password=get('password').value;
  const response=await request('/api/admin/smart-home/mqtt',save?{method:'PUT',body:JSON.stringify(payload)}:{});
  const c=response.settings;
  for(const id of ['enabled','tls','control','notify','power','discovery','parental','screenshot','classic','classic_discovery'])get(id).checked=Boolean(c[id]);
  for(const id of ['host','port','username','prefix','interval','classic_topic','client_id','device_name'])get(id).value=c[id]??'';
  get('idle_interval').value=c.idle_interval||c.interval;get('keep_alive').value=c.keep_alive||20;get('discovery_prefix').value=c.discovery_prefix||'homeassistant';
  get('password').value='';get('clear-password').checked=false;
  get('status').textContent=t('mqtt_status_'+response.status,response.status)+(response.password_set?' · '+t('mqtt_password_saved','Password saved'):'');
 }catch(e){$('mqtt-status').textContent=e.message;}
 finally{mqttSettingsLoading=false;$('mqtt-save').disabled=false;$('mqtt-refresh').disabled=false;}
}
$('mqtt-save').addEventListener('click',()=>void loadMQTTSettings(true));
$('mqtt-refresh').addEventListener('click',()=>void loadMQTTSettings());
let telegramSettingsLoading=false;
async function loadTelegramSettings(save=false){
 if(telegramSettingsLoading)return;
 telegramSettingsLoading=true;
 const get=id=>$('telegram-'+id);
 get('save').disabled=true;get('refresh').disabled=true;
 try{
  const payload={enabled:get('enabled').checked,chats:get('chats').value.split(/[\s,;]+/).filter(Boolean),control:get('control').checked,notify:get('notify').checked,power:get('power').checked,screenshot:get('screenshot').checked,parental:get('parental').checked,maintenance:get('maintenance').checked,playback_alerts:get('playback_alerts').checked,auto_screenshot:get('auto_screenshot').checked,system_alerts:get('system_alerts').checked,weekly_report:get('weekly_report').checked,account:get('account').checked,detailed_report:get('detailed_report').checked};
  if(get('clear-token').checked)payload.token='';else if(get('token').value)payload.token=get('token').value;
  const response=await request('/api/admin/smart-home/telegram',save?{method:'PUT',body:JSON.stringify(payload)}:{});
  const c=response.settings;
  for(const id of ['enabled','control','notify','power','parental','screenshot','maintenance','playback_alerts','auto_screenshot','system_alerts','weekly_report','account','detailed_report'])get(id).checked=Boolean(c[id]);
  get('chats').value=(c.chats||[]).join(', ');get('token').value='';get('clear-token').checked=false;
  get('status').textContent=t('mqtt_status_'+response.status,response.status)+(response.token_set?' · '+t('telegram_token_saved','Token saved'):'');
 }catch(e){get('status').textContent=e.message}
 finally{telegramSettingsLoading=false;get('save').disabled=false;get('refresh').disabled=false}
}
$('telegram-save').addEventListener('click',()=>void loadTelegramSettings(true));
$('telegram-refresh').addEventListener('click',()=>void loadTelegramSettings());
$('telegram-discover').addEventListener('click',async()=>{
 const b=$('telegram-discover'),out=$('telegram-discovery-result');b.disabled=true;
 try{const r=await request('/api/admin/smart-home/telegram/discover',{method:'POST'});out.textContent=(r.chat_ids||[]).join(', ')||t('telegram_no_chats','No private chats found. Send /start to your bot.');}
 catch(e){out.textContent=e.message}finally{b.disabled=false}
});
$('telegram-test').addEventListener('click',async()=>{
 const b=$('telegram-test'),out=$('telegram-discovery-result');b.disabled=true;
 try{const r=await request('/api/admin/smart-home/telegram/test',{method:'POST'});out.textContent=t('telegram_test_sent','Test message sent')+' ('+r.sent+'/'+r.total+')';}
 catch(e){out.textContent=e.message}finally{b.disabled=false}
});
function showView(name,subview=''){
 const requestedSubview=subview||adminDefaultSubview(name);
 if(adminRouteBlocked(name,requestedSubview)){
  const fallback=adminExpertFallbackRoute(name,requestedSubview);
  navigateAdmin(fallback.view,fallback.subview);return;
 }
 // A pending update check or poll must not cover unrelated Admin pages.
 if(name!=='maintenance'||requestedSubview!=='updates'){
  setMupiLoading('update',false);
  setMupiLoading('os-package',false);
  setMupiLoading('dietpi',false);
 }
 if(name!=='maintenance'||requestedSubview!=='updates'){clearTimeout(osPackagePollTimer);osPackagePollTimer=null}
 updateMobileNav(name,requestedSubview);
 if(name==='navigation'&&navigation&&navigation.categories){renderNavigation();updateRFIDContentHint()}
 if(name==='rfid-cards'){loadRFIDBindings();loadRFIDStatus()}
 if(name==='library-browser'&&window.MuPiLibrary)window.MuPiLibrary.mount($('admin-library-browser'),{admin:true})
 if(name==='library-browser'&&$('cd-import-panel').open)setTimeout(cdImportRefresh,0);else clearTimeout(cdImportPoll)
 if(name==='library-browser'&&$('abs-import-panel').open)setTimeout(absImportRefresh,0);else{clearTimeout(absImportPoll);absImportClearCredentials()}
 if(name==='mqtt')void loadMQTTSettings();
 if(name==='telegram')void loadTelegramSettings();
 if(name==='profiles'){syncProfileAccess();void loadParentProfiles();}
 if(name==='providers'&&requestedSubview==='gallery'){void loadGalleryUpload();void loadGalleryImmichStatus();void loadGalleryNextcloud()}
 document.querySelectorAll('[data-admin-view]').forEach(view=>view.hidden=view.dataset.adminView!==name);
 const activeSubview=name==='settings'
  ?(document.querySelector('[data-admin-view="settings"]').dataset.activeSubview=requestedSubview,
    typeof renderAdminSettingsLanding==='function'&&renderAdminSettingsLanding(requestedSubview),requestedSubview)
  :renderAdminSubview(name,requestedSubview);
 resetAdminContentScroll();
 renderAdminGroupNav(name,activeSubview||requestedSubview);
 if(typeof renderAdminPath==='function')renderAdminPath(name,activeSubview||requestedSubview);
 if(typeof loadAdminDashboard==='function')void loadAdminDashboard();
 if(typeof renderClassicPageOutline==='function')renderClassicPageOutline(name,activeSubview||requestedSubview);
 clearTimeout(mobileDashboardTimer);
 quickDiagnosticsGeneration++;
 if(name==='quick'&&!document.hidden){
  void refreshMobileDashboard(true);
  void refreshQuickDiagnostics();
 }
 if(name==='system'){
  if(!systemStatus)refreshSystem();refreshRemoteDisplayStatus(true);refreshScreenCastStatus(true);loadBootloader();
  if(activeSubview==='status')startSystemMetricsPolling();else stopSystemMetricsPolling()
 }else{stopScreenshotLive();stopRemoteDisplayClient();stopScreenCastPolling();stopSystemMetricsPolling()}
 if(name==='tts')enterTTSView();else leaveTTSView();
 if(name==='hardware'){
  if(activeSubview==='power-setup')void loadPowerSetupStatus();
  loadDisplayStatus();loadAudioStatus();
  if(field('bluetooth_enabled').checked)refreshBluetoothList(true);
  else{$('bluetooth-status').hidden=true;window.bluetoothKnownDevices={};clearBluetoothDiscovery();renderBluetoothKnown([],true)}
  if(field('mupihat_enabled').checked){loadMuPiHATCoreStatus();startMuPiHATPolling()}else stopMuPiHATPolling();
  if(activeSubview==='onoff-shim'&&field('onoff_shim_enabled').checked){renderOnOffShimBehaviour();loadOnOffShimStatus()}
  if(activeSubview==='mupihat'&&field('mupihat_enabled').checked)loadMuPiHATBatteryHistory();
  loadRFIDStatus()
 }else stopMuPiHATPolling();
 if(name!=='rfid-cards')stopRFIDLearnPolling();
 if(name==='providers'){startNASScanPolling();loadNASMounts().catch(error=>message(error.message,true));loadSpotifyAuthStatus();void loadSpotifySmartSync();startSpotifyLimitPolling();loadExternalProviderStatus('music-assistant');loadExternalProviderStatus('jellyfin');loadMusicAssistantPlayers(true);loadJellyfinUsers().then(loadJellyfinLibraries);loadAudibleStatus();loadSendspinStatus()}
 else{stopNASLocalCopyPolling();stopNASScanPolling()}
 if(name==='box'){loadHostname();loadTimezone();if(activeSubview==='app'){void loadAppPairings();toggleParentalUI()}}
 if(name==='maintenance'&&activeSubview==='diagnostics')void loadBugReportDetails();
 else if(name==='maintenance'){loadAlphaUpdateStatus();loadReleaseHistory();if(activeSubview==='logs'){loadLogSettings();if(!$('logs-output').dataset.rendered){updateLogControls();loadLogs()}}if(activeSubview==='updates'){openUpdatesPage();void pollOSPackages()}}
 if(name==='about')loadAbout();
 if(name==='network'){loadSambaStatus()}
 if(typeof adminConfirmActiveRoute==='function')adminConfirmActiveRoute(location.hash);
 if(typeof renderAdminPersistentSave==='function')renderAdminPersistentSave();
 if(typeof updateNGTerminalRoute==='function')updateNGTerminalRoute(name,activeSubview||requestedSubview);
 document.dispatchEvent(new CustomEvent('mupibox-admin-route',{detail:{view:name,subview:activeSubview||requestedSubview}}));
}
initAdminNavigation();
initAdminGlobalSearch();
document.querySelectorAll('#admin-nav button[data-group]').forEach(button=>button.onclick=()=>{
 const group=button.dataset.group;
 if(group==='dashboard')navigateAdmin('quick','');
 else if(group==='content')navigateAdmin('navigation','');
 else if(group==='settings')navigateAdmin('settings','');
 else if(group==='app')navigateAdmin('box','app');
});
window.addEventListener('hashchange',restoreAdminRoute);
field('admin_language').addEventListener('change',()=>{const language=field('admin_language').value;queueSettingsMutation(()=>saveAdminLanguage(language))});
field('ui_size').addEventListener('change',()=>persistSettingsScope('ui-size',null,true));
field('display_layout_mode').addEventListener('change',()=>persistSettingsScope('display-layout',null,true));
$('theme-preview-orientation').addEventListener('change',event=>{$('theme-preview').dataset.orientation=event.target.value});
['startup_volume','max_volume'].forEach(name=>field(name).addEventListener('input',updateStartupVolumePreview));
field('clock_format').addEventListener('change',()=>{syncClockFormatPreview();persistSettingsScope('clock-format',null,true)});
field('content_display_mode').addEventListener('change',()=>{updateContentDisplayPreview();persistSettingsScope('content-display',null,true)});
field('content_search_enabled').addEventListener('change',()=>persistSettingsScope('content-display',null,true));
document.querySelectorAll('[data-content-display-choice]').forEach(choice=>choice.addEventListener('click',()=>{field('content_display_mode').value=choice.dataset.contentDisplayChoice;field('content_display_mode').dispatchEvent(new Event('change',{bubbles:true}))}));
field('player_mode').addEventListener('change',()=>{updatePlayerModePreview();updateMiniPlayerSizePreview()});
field('mini_player_size').addEventListener('change',updateMiniPlayerSizePreview);
document.querySelectorAll('[data-mini-player-size]').forEach(button=>button.addEventListener('click',()=>{field('mini_player_size').value=button.dataset.miniPlayerSize;updateMiniPlayerSizePreview()}));
document.querySelectorAll('[data-player-mode-choice]').forEach(choice=>choice.addEventListener('click',()=>{field('player_mode').value=choice.dataset.playerModeChoice;updatePlayerModePreview();updateMiniPlayerSizePreview()}));
field('theme').addEventListener('change',()=>{
 const selected=field('theme').value;
 if(selected!=='custom'){
  lastNonCustomTheme=selected;
  if(field('custom_theme_template')&&THEME_CUSTOM_PRESETS[selected])field('custom_theme_template').value=selected
 }else if(field('custom_theme_template')&&THEME_CUSTOM_PRESETS[lastNonCustomTheme]){
  field('custom_theme_template').value=lastNonCustomTheme
 }
 updateCustomThemeUI();persistSettingsScope('theme',null,true)
});
document.querySelectorAll('[data-turbo-seconds]').forEach(button=>button.addEventListener('click',()=>{
 const input=field('initial_turbo_seconds');if(!input)return;
 input.value=button.dataset.turboSeconds;
 input.dispatchEvent(new Event('input',{bubbles:true}));
 input.dispatchEvent(new Event('change',{bubbles:true}));
 document.querySelectorAll('[data-turbo-seconds]').forEach(b=>b.setAttribute('aria-pressed',String(b===button)));
}));
field('initial_turbo_seconds')?.addEventListener('input',()=>{
 const value=field('initial_turbo_seconds').value;
 document.querySelectorAll('[data-turbo-seconds]').forEach(b=>b.setAttribute('aria-pressed',String(b.dataset.turboSeconds===value)));
});
$('custom-theme-template-load')?.addEventListener('click',loadCustomThemeTemplate);
document.querySelectorAll('#custom-theme-editor input,#custom-theme-editor select').forEach(input=>input.addEventListener('input',updateCustomThemeUI));
document.querySelectorAll('.ct-choice[data-ct-field]').forEach(button=>button.addEventListener('click',()=>{
 const select=field(button.dataset.ctField);if(!select)return;
 select.value=button.dataset.ctValue;select.dispatchEvent(new Event('input',{bubbles:true}))
}));
$('custom-theme-reset')?.addEventListener('click',()=>{fillCustomTheme(CUSTOM_THEME_DEFAULTS);field('theme').value='custom';updateCustomThemeUI()});
$('custom-theme-export')?.addEventListener('click',async()=>{
 const button=$('custom-theme-export'),status=$('custom-theme-export-status');
 const name=$('custom-theme-export-name').value.trim(),id=$('custom-theme-export-id').value.trim();
 if(!/^[a-z][a-z0-9-]*(?:\.[a-z0-9-]+)+$/.test(id)||id.length>100||!name||name.length>100){
  status.textContent='Bitte einen Namen und eine gültige ID wie community.mein-theme angeben.';
  return;
 }
 button.disabled=true;status.textContent='Paket wird erstellt …';
 try{
  const response=await fetch('/api/admin/themes/custom/export',{
   method:'POST',credentials:'same-origin',cache:'no-store',
   headers:{'Content-Type':'application/json'},
   body:JSON.stringify({id,name,custom_theme:readCustomTheme()})
  });
  if(!response.ok){
   const result=await response.json().catch(()=>({}));
   throw new Error(result.error||'HTTP '+response.status);
  }
  const blob=await response.blob();
  if(!blob.size||blob.size>24*1024*1024)throw new Error('Ungültiges Theme-Paket');
  const url=URL.createObjectURL(blob),link=document.createElement('a');
  link.href=url;link.download=id+'.mupitheme';link.hidden=true;
  document.body.appendChild(link);link.click();link.remove();
  setTimeout(()=>URL.revokeObjectURL(url),1000);
  status.textContent='Theme-Paket erstellt. Es kann über Community-Themes installiert werden.';
 }catch(error){status.textContent='Export fehlgeschlagen: '+error.message}
 finally{button.disabled=false}
});
field('app_background_source').addEventListener('change',toggleAppBackgroundUI);
field('app_background_adjustment').addEventListener('input',renderAppBackgroundPreview);
function fillEffects(display){
 const d=display||{};
 let mode=d.effects_mode||(d.snow_effect==='always'?'snow':d.snow_effect==='december'?'snow-december':'off');
 let seasons=Array.isArray(d.effects_seasons)?d.effects_seasons:(mode==='auto'?['christmas','newyear','carnival','summer','autumn']:[]);
 if(mode==='snow-december'){mode='auto';seasons=['christmas']}
 for(const input of document.querySelectorAll('[name="effects_mode"]'))input.checked=input.value===mode;
 for(const input of document.querySelectorAll('[data-effect-season]'))input.checked=seasons.includes(input.dataset.effectSeason);
 field('effects_birthdays').value=(d.effects_birthdays||[]).map(d=>d.slice(3)+'.'+d.slice(0,2)+'.').join('\n');
 field('effects_intensity').value=d.effects_intensity||'low';
 document.dispatchEvent(new Event('mupibox-effects-settings'));
}
function readEffects(){
 const mode=document.querySelector('[name="effects_mode"]:checked')?.value||'off';
 const seasons=[...document.querySelectorAll('[data-effect-season]:checked')].map(e=>e.dataset.effectSeason);
 const birthdays=field('effects_birthdays').value.split(/\r?\n/).map(s=>s.trim()).filter(Boolean).map(s=>{
  const m=/^(\d{1,2})\.(\d{1,2})\.?$/.exec(s);
  return m?m[2].padStart(2,'0')+'-'+m[1].padStart(2,'0'):'invalid';
 });
 return {effects_mode:mode,effects_seasons:seasons,effects_birthdays:birthdays,effects_intensity:field('effects_intensity').value,snow_effect:mode==='snow'?'always':mode==='auto'&&seasons.includes('christmas')?'december':'off'};
}
$('effects-settings').addEventListener('change',e=>{
 const season=e.target.dataset.effectSeason;
 if(e.target.checked&&(season==='halloween'||season==='ghosts'))field('effects_season_'+(season==='ghosts'?'halloween':'ghosts')).checked=false;
 document.dispatchEvent(new Event('mupibox-effects-settings'));
});
field('effects_birthdays').addEventListener('input',()=>document.dispatchEvent(new Event('mupibox-effects-settings')));
field('splash_mode').addEventListener('change',()=>{toggleSplashSourceUI();if(field('splash_mode').value!=='designer')persistSettingsScope('splash-mode',null,true)});
field('samba_enabled').addEventListener('change',toggleSamba);
field('samba_mode').addEventListener('change',toggleSamba);
$('nas-add').addEventListener('click',()=>openNASEditor());
$('nas-rescan').addEventListener('click',rescanNAS);
$('nas-save').addEventListener('click',saveNASMount);
$('nas-cancel').addEventListener('click',closeNASEditor);
$('nas-auth').addEventListener('change',toggleNASCredentials);
$('nas-protocol').addEventListener('change',toggleNASProtocol);
$('nas-browser-close').addEventListener('click',closeNASBrowser);
$('nas-root-legacy-convert').addEventListener('click',async()=>{
 const id=nasBrowseID;if(!id)return;
 if(!confirm(t('nas_root_legacy_confirm','Danach werden nur noch die Ordner verwendet, die du unten anhakst. Bis dahin sind keine NAS-Medien aktiv. Umstellen?')))return;
 await setNASMediaPath(id,'',false);
 await openNASBrowser(id,'').catch(()=>{})
});
$('nas-copy-selected').addEventListener('click',copySelectedNASMediaPaths);
$('nas-local-copy-current').addEventListener('change',()=>{
 const select=$('nas-local-copy-current'),mode=select.value;
 if(mode&&!confirm(t('nas_copy_root_confirm','Wirklich die komplette NAS-Freigabe lokal kopieren? Das kann sehr viele Daten umfassen.'))){select.value='';return}
 if(!confirmNASMirror(mode)){select.value='';return}
 setNASLocalCopy(nasBrowseID,'',mode)
});
$('nas-local-copy-run-current').addEventListener('click',()=>runNASLocalCopy(nasBrowseID,null));
field('mupihat_enabled').addEventListener('change',toggleMuPiHATUI);
field('mupihat_battery').addEventListener('change',fillBatteryProfile);field('mupihat_current').addEventListener('change',updateInputLimitHint);
field('parental_enabled').addEventListener('change',toggleParentalUI);
field('parental_schedule_enabled').addEventListener('change',toggleParentalUI);
field('parental_daily_limits_enabled').addEventListener('change',toggleParentalUI);
field('parental_sleep_release_mode').addEventListener('change',toggleParentalUI);
field('parental_game_limits_enabled').addEventListener('change',toggleParentalUI);
$('display-night-place-search')?.addEventListener('click',()=>void searchNightPlace());
$('display-add-night-window')?.addEventListener('click',()=>{displayNightWindows.push({enabled:true,weekdays:['mon','tue','wed','thu','fri','sat','sun'],start:'20:00',end:'07:00'});renderDisplayNightWindows();toggleDisplayPowerUI()});
$('idle-add-playing')?.addEventListener('click',()=>addIdleStep('playing'));
$('idle-add-stopped')?.addEventListener('click',()=>addIdleStep('stopped'));
$('screensaver-gallery-reload')?.addEventListener('click',loadScreensaverGalleryAlbums);
['screensaver_style','screensaver_background','screensaver_color_mode','screensaver_color','screensaver_pixel_size','screensaver_length','screensaver_speed_ms','screensaver_turbo_enabled','screensaver_turbo_chance'].forEach(name=>{
 const control=field(name);if(!control)return;
 control.addEventListener(control.type==='checkbox'||control.tagName==='SELECT'?'change':'input',()=>{if(name==='screensaver_color_mode'||name==='screensaver_style')toggleDisplayPowerUI();if(field('screensaver_style').value==='pixel-worm')resetScreensaverPreview()})
});
field('display_night_enabled')?.addEventListener('change',toggleDisplayPowerUI);
$('parental-add-quiet').addEventListener('click',()=>{parentalQuietWindows.push({name:t('parental_quiet_default_name','Ruhezeit'),enabled:true,weekdays:['mon','tue','wed','thu','fri'],start:'20:00',end:'07:00'});renderParentalQuietWindows();toggleParentalUI()});
$('parental-quiet-now').addEventListener('click',()=>runParentalAction('quiet_now'));
$('parental-resume-now').addEventListener('click',()=>runParentalAction('resume_now'));
$('parental-extend-15').addEventListener('click',()=>runParentalAction('extend_today',15));
$('parental-extend-30').addEventListener('click',()=>runParentalAction('extend_today',30));
$('parental-game-extend-15').addEventListener('click',()=>runParentalAction('extend_games_today',15));
$('parental-game-extend-30').addEventListener('click',()=>runParentalAction('extend_games_today',30));
$('parental-game-reset').addEventListener('click',()=>runParentalAction('reset_games_today'));
$('parental-override-30').addEventListener('click',()=>runParentalAction('allow_override',30));
$('parental-sleep-start').addEventListener('click',()=>runParentalAction('sleep_timer',Number($('parental-sleep-minutes').value||60),{sleep_action:$('parental-sleep-action').value}));
$('parental-sleep-cancel').addEventListener('click',()=>runParentalAction('cancel_sleep_timer'));
$('parental-parent-pairing').addEventListener('click',createParentPairingCode);
$('parental-open-security').addEventListener('click',()=>navigateAdmin('box','security'));
$('spotify-open-security').addEventListener('click',()=>navigateAdmin('box','security'));
function formatDuration(ms){if(!ms)return '—';return ms>=1000?(ms/1000).toFixed(2)+' s':ms+' ms'}
function statusItem(label,value){const item=document.createElement('div');const title=document.createElement('small');title.textContent=label;const content=document.createElement('strong');content.textContent=value;item.append(title,content);return item}
function adapterDisplayName(adapter){
 if(!adapter)return t('network_none','Keine aktive Verbindung');
 if(adapter.kind==='ethernet')return t('adapter_ethernet','Ethernet');
 if(adapter.onboard)return t('adapter_wifi_onboard','Onboard-WLAN');
 const driver=(adapter.driver||'').toLowerCase();
 if(driver.includes('rtl8192cu'))return t('adapter_wifi_edimax','USB-WLAN – Edimax');
 if(driver.includes('rtw88_8822bu')||driver.includes('8822bu'))return t('adapter_wifi_techkey','USB-WLAN – Techkey');
 return t('adapter_wifi_usb','USB-WLAN');
}
function renderSystemStatus(){
 if(!systemStatus)return;
 const sdOverclockSettings=$('sd-overclock-settings');
 if(sdOverclockSettings)sdOverclockSettings.hidden=!systemStatus.sd_overclock_supported;
 const turbo=Number(systemStatus.initial_turbo_seconds||0);
 const summary=$('system-summary');
 const perfActual=$('performance-actual-values');
 if(perfActual){
  perfActual.replaceChildren(
   statusItem(t('performance_current_governor','CPU aktuell'),(systemStatus.cpu_governors||[]).join(', ')||'—'),
   statusItem(t('performance_current_turbo','Boot-Turbo aktuell'),
     turbo?t('seconds_value','{value} Sekunden').replace('{value}',turbo):t('disabled','Deaktiviert')),
   statusItem(t('performance_current_swap','Swap aktuell'),systemStatus.swap_active?t('yes','Ja'):t('no','Nein'))
  );
 }
 summary.replaceChildren(statusItem(t('device_model','Gerät'),systemStatus.model||'—'),statusItem(t('network_backend','Netzwerk-Backend'),systemStatus.network_backend||'—'),statusItem(t('swap_active','Swap aktiv'),systemStatus.swap_active?t('yes','Ja'):t('no','Nein')),statusItem(t('wait_online','Wait-online'),systemStatus.wait_online||'—'),statusItem(t('cpu_governor','CPU-Governor'),(systemStatus.cpu_governors||[]).join(', ')||'—'),statusItem(t('initial_turbo','Initial Turbo'),turbo?t('seconds_value','{value} Sekunden').replace('{value}',turbo):t('disabled','Deaktiviert')));
 $('boot-total').textContent=t('boot_total','Gesamte Bootzeit: {duration}').replace('{duration}',formatDuration(systemStatus.boot?.total_ms));
 const units=$('boot-units');units.replaceChildren();(systemStatus.boot?.top_units||[]).forEach(item=>{const row=document.createElement('div');const name=document.createElement('span');name.textContent=item.unit;const duration=document.createElement('strong');duration.textContent=formatDuration(item.duration_ms);row.append(name,duration);units.append(row)})
}

function formatUptime(seconds){
 const total=Math.max(0,Math.floor(Number(seconds)||0)),days=Math.floor(total/86400),hours=Math.floor((total%86400)/3600),minutes=Math.floor((total%3600)/60);
 if(days)return t('system_uptime_days','{days} T {hours} Std').replace('{days}',days).replace('{hours}',hours);
 if(hours)return t('system_uptime_hours','{hours} Std {minutes} Min').replace('{hours}',hours).replace('{minutes}',minutes);
 return t('system_uptime_minutes','{minutes} Min').replace('{minutes}',minutes)
}
function systemMetricPercent(value){return Number.isFinite(Number(value))?Number(value).toFixed(1)+' %':'—'}
function systemMetricRangeLabel(){
 const meta=SYSTEM_METRIC_RANGES.get(systemMetricsWindowMs)||SYSTEM_METRIC_RANGES.get(300000);
 return t(meta[0],meta[1])
}
function updateSystemMetricsRangeUI(){
 const group=document.querySelector('.system-chart-range');
 if(group)group.setAttribute('aria-label',t('system_chart_range','Zeitachse'));
 document.querySelectorAll('[data-system-metrics-range]').forEach(button=>button.setAttribute('aria-pressed',Number(button.dataset.systemMetricsRange)===systemMetricsWindowMs?'true':'false'));
 const label=systemMetricRangeLabel();
 document.querySelectorAll('.system-chart-window').forEach(el=>el.textContent=label)
}
function systemMetricWindowSamples(){
 const now=Date.now(),cutoff=now-systemMetricsWindowMs;
 let samples=systemMetricsHistory.filter(item=>Number(item._ts)>=cutoff&&Number(item._ts)<=now+5000);
 if(samples.length>SYSTEM_METRICS_CHART_POINTS){
  const step=Math.ceil(samples.length/SYSTEM_METRICS_CHART_POINTS),reduced=[];
  for(let i=0;i<samples.length;i+=step)reduced.push(samples[i]);
  const last=samples[samples.length-1];
  if(reduced[reduced.length-1]!==last)reduced.push(last);
  samples=reduced
 }
 return {samples,now,cutoff}
}
function updateSystemMetricChart(id,key,maxValue=100){
 const line=$(id);if(!line)return;
 const windowData=systemMetricWindowSamples();
 let samples=windowData.samples;
 if(!samples.length){line.setAttribute('points','');return}
 if(samples.length===1){
  const only=samples[0];
  samples=[{...only,_ts:Math.max(windowData.cutoff,Number(only._ts)-3000)},only]
 }
 const points=samples.map(item=>{
  const value=Math.max(0,Math.min(maxValue,Number(item[key])||0));
  const x=Math.max(0,Math.min(100,(Number(item._ts)-windowData.cutoff)*100/systemMetricsWindowMs));
  const y=40-(value/maxValue*40);
  return x.toFixed(2)+','+y.toFixed(2)
 }).join(' ');
 line.setAttribute('points',points)
}
function renderSystemMetricCharts(){
 updateSystemMetricChart('system-cpu-chart','cpu_percent');
 updateSystemMetricChart('system-ram-chart','ram_percent');
 updateSystemMetricChart('system-disk-chart','disk_percent');
 updateSystemMetricChart('system-temp-chart','temperature_c');
 updateSystemMetricsRangeUI()
}
function setSystemMetricsWindow(value){
 const next=Number(value);
 if(!SYSTEM_METRIC_RANGES.has(next)||next===systemMetricsWindowMs)return;
 systemMetricsWindowMs=next;
 renderSystemMetricCharts()
}
function renderSystemMetrics(data){
 if(!data)return;
 const now=Date.now(),parsed=Date.parse(data.collected_at||'');
 const sample={...data,_ts:Number.isFinite(parsed)?parsed:now};
 const cutoff=now-SYSTEM_METRICS_RETENTION_MS;
 systemMetricsHistory=systemMetricsHistory.filter(item=>Number(item._ts)>=cutoff);
 systemMetricsHistory.push(sample);
 if(systemMetricsHistory.length>SYSTEM_METRICS_MAX_SAMPLES)systemMetricsHistory.splice(0,systemMetricsHistory.length-SYSTEM_METRICS_MAX_SAMPLES);
 const temperature=Number(data.temperature_c)>0?Number(data.temperature_c).toFixed(1)+' °C':'—';
 const cpu=systemMetricPercent(data.cpu_percent),ram=systemMetricPercent(data.ram_percent),disk=systemMetricPercent(data.disk_percent);
 $('system-live-summary').replaceChildren(
  statusItem(t('system_cpu_usage','CPU-Auslastung'),cpu+' · '+t('system_cpu_cores','{value} Kerne').replace('{value}',data.cpu_cores||'—')),
  statusItem(t('system_ram_usage','RAM-Auslastung'),ram+' · '+formatBytes(data.ram_used_bytes)+' / '+formatBytes(data.ram_total_bytes)),
  statusItem(t('system_disk_usage','Speicherauslastung'),disk+' · '+formatBytes(data.disk_used_bytes)+' / '+formatBytes(data.disk_total_bytes)),
  statusItem(t('system_cpu_temperature','CPU-Temperatur'),temperature)
 );
 $('system-live-details').replaceChildren(
  statusItem(t('system_load','System-Load'),[data.load_1,data.load_5,data.load_15].map(value=>Number(value||0).toFixed(1)).join(' / ')),
  statusItem(t('system_cpu_clock','CPU-Takt'),Number(data.cpu_freq_mhz)>0?Number(data.cpu_freq_mhz).toFixed(0)+' MHz':'—'),
  statusItem(t('system_uptime','Uptime'),formatUptime(data.uptime_seconds)),
  statusItem(t('system_swap_usage','Swap'),data.swap_total_bytes?formatBytes(data.swap_used_bytes)+' / '+formatBytes(data.swap_total_bytes):t('disabled','Deaktiviert'))
 );
 $('system-cpu-value').textContent=cpu;$('system-ram-value').textContent=ram;$('system-disk-value').textContent=disk;$('system-temp-value').textContent=temperature;
 renderSystemMetricCharts()
}
async function refreshSystemMetrics(silent=true){
 try{renderSystemMetrics(await request('/api/admin/system/metrics'))}
 catch(error){if(!silent)message(error.message,true)}
}
function startSystemMetricsPolling(){
 if(systemMetricsTimer)return;
 refreshSystemMetrics(true);systemMetricsTimer=setVisibleInterval(()=>refreshSystemMetrics(true),3000)
}
function stopSystemMetricsPolling(){if(systemMetricsTimer){clearInterval(systemMetricsTimer);systemMetricsTimer=null}}
document.querySelectorAll('[data-system-metrics-range]').forEach(button=>button.addEventListener('click',()=>setSystemMetricsWindow(button.dataset.systemMetricsRange)));
updateSystemMetricsRangeUI();

let screenshotTimer=null;
function stopScreenshotLive(){if(screenshotTimer){clearInterval(screenshotTimer);screenshotTimer=null}$('screenshot-live').checked=false}
function captureScreenshot(){const image=$('screenshot-image');const error=$('screenshot-error');image.onerror=()=>{image.hidden=true;error.hidden=false;stopScreenshotLive()};image.onload=()=>{image.hidden=false;error.hidden=true;if(image.naturalWidth&&image.naturalHeight)image.style.aspectRatio=image.naturalWidth+'/'+image.naturalHeight};image.src='/api/admin/screenshot?_='+Date.now()}
function setScreenshotLive(enabled){if(screenshotTimer)clearInterval(screenshotTimer);screenshotTimer=null;if(enabled){captureScreenshot();screenshotTimer=setVisibleInterval(captureScreenshot,2000)}}

let remoteFrameActive=false,remoteFrameTimer=null,remoteStatusTimer=null,remoteCountdownTimer=null;
let remotePointerId=null,remotePointerHeartbeat=null,remoteLastPoint={x:0,y:0},remoteLastMoveAt=0;
let remoteTouchQueue=Promise.resolve();

function remoteDisplayRemaining(){
 if(!remoteDisplayStatus?.enabled||!remoteDisplayStatus.expires_at)return 0;
 return Math.max(0,Math.ceil((new Date(remoteDisplayStatus.expires_at).getTime()-Date.now())/1000))
}
function remoteDisplayTime(seconds){const m=Math.floor(seconds/60),s=seconds%60;return m+':'+String(s).padStart(2,'0')}
function renderRemoteDisplayStatus(){
 const status=remoteDisplayStatus||{},enabled=!!status.enabled,needsPassword=!!status.requires_password;
 if(enabled&&$('screenshot-live').checked)stopScreenshotLive();
 $('screenshot-live').disabled=enabled;
 $('remote-display-enable').disabled=enabled||needsPassword;
 $('remote-display-disable').disabled=!enabled;
 $('remote-display-fullscreen').disabled=!enabled||!status.frame_ready;
 const shell=$('remote-display-shell'),image=$('remote-display-image'),placeholder=$('remote-display-placeholder'),error=$('remote-display-error');
 shell.classList.toggle('remote-active',enabled);shell.setAttribute('aria-disabled',enabled?'false':'true');
 // KMS capture is native portrait on Touch Display 2, while Qt Quick rotates
 // its scene into landscape. Undo that orientation in the remote preview only.
 const rotation=[90,180,270].includes(Number(status.rotation))?Number(status.rotation):0;
 image.style.transform=rotation?'rotate('+(-rotation)+'deg)':'';
 fitRemoteDisplayFrame();
 if(!enabled){image.hidden=true;placeholder.hidden=false}
 if(needsPassword)placeholder.textContent=t('remote_display_password_required','Für Remote Display muss zuerst ein Admin-Passwort gesetzt werden.');
 else if(!enabled)placeholder.textContent=t('remote_display_placeholder','Remote Display ist deaktiviert.');
 else if(!status.frame_ready)placeholder.textContent=t('remote_display_waiting','Livebild wird gestartet …');
 error.hidden=!status.error;error.textContent=status.error||'';
 updateRemoteDisplayClock()
}
// Fit the actual JPEG dimensions, not a hard-coded 5:3 panel. The agent's
// touch range (800x480) remains a normalized coordinate protocol.
function fitRemoteDisplayFrame(){
 const shell=$('remote-display-shell'),image=$('remote-display-image');
 const w=image.naturalWidth,h=image.naturalHeight;
 if(!w||!h)return;
 const rotation=Number(remoteDisplayStatus?.rotation)||0,swap=rotation===90||rotation===270;
 const vw=swap?h:w,vh=swap?w:h;
 shell.style.setProperty('--remote-view-ratio',String(vw/vh));
 shell.style.setProperty('--remote-view-max',vw<vh?'480px':'800px');
 const scale=Math.min(shell.clientWidth/vw,shell.clientHeight/vh);
 if(scale>0){image.style.width=(w*scale)+'px';image.style.height=(h*scale)+'px'}
}
function updateRemoteDisplayClock(){
 const state=$('remote-display-state'),status=remoteDisplayStatus||{};
 if(status.requires_password){state.textContent=t('remote_display_password_state','Admin-Passwort erforderlich');return}
 if(!status.enabled){state.textContent=t('remote_display_off','Deaktiviert');return}
 const remaining=remoteDisplayRemaining();
 state.textContent=t('remote_display_active','Aktiv · noch {time} · {fps} FPS').replace('{time}',remoteDisplayTime(remaining)).replace('{fps}',status.fps||15)
}
function stopRemoteDisplayClient(){
 remoteFrameActive=false;
 remoteFrameFailures=0;
 if(remoteFrameTimer){clearTimeout(remoteFrameTimer);remoteFrameTimer=null}
 if(remoteStatusTimer){clearInterval(remoteStatusTimer);remoteStatusTimer=null}
 if(remoteCountdownTimer){clearInterval(remoteCountdownTimer);remoteCountdownTimer=null}
 if(remotePointerHeartbeat){clearInterval(remotePointerHeartbeat);remotePointerHeartbeat=null}
 if(remotePointerId!==null){queueRemoteTouch('cancel',remoteLastPoint.x,remoteLastPoint.y);remotePointerId=null}
}
let remoteFrameFailures=0;
function loadRemoteDisplayFrame(){
 if(!remoteFrameActive||!remoteDisplayStatus?.enabled)return;
 const image=$('remote-display-image'),placeholder=$('remote-display-placeholder');
 image.onload=()=>{if(!remoteFrameActive)return;remoteFrameFailures=0;const error=$('remote-display-error');if(!remoteDisplayStatus.error){error.hidden=true;error.textContent=''}image.hidden=false;placeholder.hidden=true;fitRemoteDisplayFrame();remoteDisplayStatus.frame_ready=true;$('remote-display-fullscreen').disabled=false;const fps=Math.max(1,Math.min(30,Number(remoteDisplayStatus?.fps||15)));remoteFrameTimer=setTimeout(loadRemoteDisplayFrame,Math.max(40,Math.round(1000/fps)))};
 image.onerror=()=>{if(!remoteFrameActive)return;
  remoteFrameFailures++;
  if(remoteFrameFailures>=3){
   const err=$('remote-display-error');
   err.hidden=false;
   err.textContent=remoteDisplayStatus.error||t('remote_display_frame_unavailable','Livebild nicht lesbar. Anmeldung und Bildschirmaufnahme prüfen.');
   image.hidden=true;placeholder.hidden=false;
   placeholder.textContent=t('remote_display_waiting','Livebild wird erneut angefordert …');
   $('remote-display-fullscreen').disabled=true;
  }
  remoteFrameTimer=setTimeout(loadRemoteDisplayFrame,Math.min(2000,500*remoteFrameFailures))
 };
 image.src='/api/admin/remote-display/frame?_='+Date.now()
}
function startRemoteDisplayClient(){
 if(remoteFrameActive||!remoteDisplayStatus?.enabled)return;
 remoteFrameActive=true;loadRemoteDisplayFrame();
 remoteStatusTimer=setVisibleInterval(()=>refreshRemoteDisplayStatus(true),5000);
 remoteCountdownTimer=setInterval(()=>{updateRemoteDisplayClock();if(remoteDisplayRemaining()<=0)refreshRemoteDisplayStatus(true)},1000)
}
async function refreshRemoteDisplayStatus(silent=false){
 try{
  remoteDisplayStatus=await request('/api/admin/remote-display');renderRemoteDisplayStatus();
  if(remoteDisplayStatus.enabled)startRemoteDisplayClient();else stopRemoteDisplayClient()
 }catch(error){if(!silent)message(error.message,true)}
}
async function setRemoteDisplay(enabled){
 const button=$(enabled?'remote-display-enable':'remote-display-disable');button.disabled=true;
 try{
  remoteDisplayStatus=await request('/api/admin/remote-display',{method:'PUT',body:JSON.stringify({enabled})});
  renderRemoteDisplayStatus();
  if(enabled){startRemoteDisplayClient();message(t('remote_display_enabled','Remote Display ist für 15 Minuten aktiv.'))}
  else{stopRemoteDisplayClient();message(t('remote_display_disabled','Remote Display wurde deaktiviert.'))}
 }catch(error){message(error.message,true);await refreshRemoteDisplayStatus(true)}
}
// Convert a point in the upright preview back into the native KMS plane.
// The virtual evdev device keeps its existing normalized 800x480 range.
function remoteNativeTouchPoint(u,v,rotation){
 u=Math.max(0,Math.min(1,u));v=Math.max(0,Math.min(1,v));
 let x=u,y=v;
 if(rotation===90){x=1-v;y=u}
 else if(rotation===180){x=1-u;y=1-v}
 else if(rotation===270){x=v;y=1-u}
 return {x:Math.round(x*799),y:Math.round(y*479)}
}
function remoteDisplayPoint(event){
 const rect=$('remote-display-image').getBoundingClientRect();
 if(!rect.width||!rect.height)return remoteLastPoint;
 return remoteNativeTouchPoint((event.clientX-rect.left)/rect.width,
  (event.clientY-rect.top)/rect.height,Number(remoteDisplayStatus?.rotation)||0)
}
function queueRemoteTouch(phase,x,y){
 if(!remoteDisplayStatus?.enabled)return;
 remoteTouchQueue=remoteTouchQueue.catch(()=>{}).then(()=>request('/api/admin/remote-display/touch',{method:'POST',body:JSON.stringify({phase,x,y})})).catch(error=>{const el=$('remote-display-error');el.textContent=error.message;el.hidden=false})
}
function remotePointerDown(event){
 if(!remoteDisplayStatus?.enabled||remotePointerId!==null)return;
 event.preventDefault();remotePointerId=event.pointerId;remoteLastPoint=remoteDisplayPoint(event);remoteLastMoveAt=performance.now();
 $('remote-display-image').setPointerCapture?.(event.pointerId);queueRemoteTouch('down',remoteLastPoint.x,remoteLastPoint.y);
 remotePointerHeartbeat=setInterval(()=>{if(remotePointerId!==null)queueRemoteTouch('move',remoteLastPoint.x,remoteLastPoint.y)},500)
}
function remotePointerMove(event){
 if(event.pointerId!==remotePointerId)return;event.preventDefault();remoteLastPoint=remoteDisplayPoint(event);
 const now=performance.now();if(now-remoteLastMoveAt>=40){remoteLastMoveAt=now;queueRemoteTouch('move',remoteLastPoint.x,remoteLastPoint.y)}
}
function remotePointerEnd(event,phase='up'){
 if(event.pointerId!==remotePointerId)return;event.preventDefault();remoteLastPoint=remoteDisplayPoint(event);
 if(remotePointerHeartbeat){clearInterval(remotePointerHeartbeat);remotePointerHeartbeat=null}
 queueRemoteTouch(phase,remoteLastPoint.x,remoteLastPoint.y);remotePointerId=null
}

function stopScreenCastPolling(){if(screenCastPollTimer){clearInterval(screenCastPollTimer);screenCastPollTimer=null}}
function startScreenCastPolling(){if(screenCastPollTimer)return;screenCastPollTimer=setVisibleInterval(()=>refreshScreenCastStatus(true),1500)}
function screenCastElapsed(){
 if(!screenCastStatus?.recording||!screenCastStatus.started_at)return 0;
 return Math.max(0,Math.floor((Date.now()-new Date(screenCastStatus.started_at).getTime())/1000))
}
function renderScreenCastStatus(){
 const status=screenCastStatus||{},recording=!!status.recording;
 $('screencast-start').disabled=recording;
 $('screencast-stop').disabled=!recording;
 $('screencast-record-audio').disabled=recording;
 const state=$('screencast-state');
 state.textContent=recording
  ?t('screencast_recording','Aufnahme läuft · {time} · {fps} FPS').replace('{time}',remoteDisplayTime(screenCastElapsed())).replace('{fps}',status.fps||15)
   + (status.audio_recording ? ' · '+t('screencast_audio_active','mit Spielton') : '')
  :t('screencast_idle','Nicht aktiv') + (status.has_audio ? ' · '+t('screencast_audio_saved','MP4 mit Spielton') : '');
 const file=$('screencast-file');
 if(status.file_name){
  const full=[status.directory||'',status.file_name].filter(Boolean).join('/');
  file.textContent=t('screencast_saved_as','Gespeichert: {path}').replace('{path}',full);
  file.hidden=false
 }else file.hidden=true;
 const error=$('screencast-error');
 error.hidden=!(status.error||status.audio_error);error.textContent=status.error||status.audio_error||'';
 if(recording)startScreenCastPolling();else stopScreenCastPolling()
}
async function refreshScreenCastStatus(silent=false){
 try{screenCastStatus=await request('/api/admin/screencast');renderScreenCastStatus()}
 catch(error){if(!silent)message(error.message,true)}
}
async function setScreenCast(recording){
 const button=$(recording?'screencast-start':'screencast-stop');button.disabled=true;
 try{
  screenCastStatus=await request('/api/admin/screencast/'+(recording?'start':'stop'),{
   method:'POST',
   ...(recording ? {body:JSON.stringify({record_audio:!!$('screencast-record-audio').checked})} : {})
  });
  renderScreenCastStatus();
  if(screenCastStatus.audio_error) message(screenCastStatus.audio_error,true);
  else message(t(recording?'screencast_started':'screencast_stopped',recording?'Screencast-Aufnahme gestartet.':'Screencast gespeichert.'))
 }catch(error){
  message(error.message||t(recording?'screencast_start_error':'screencast_stop_error',recording?'Screencast konnte nicht gestartet werden.':'Screencast konnte nicht beendet werden.'),true);
  await refreshScreenCastStatus(true)
 }
}

async function refreshSystem(){const button=$('refresh-system');button.disabled=true;try{systemStatus=await request('/api/admin/system');renderSystemStatus();message(t('analysis_updated','Systemanalyse aktualisiert.'))}catch(error){message(error.message,true)}finally{button.disabled=false}}
async function powerAction(action){const key=action==='reboot'?'reboot_confirm':'shutdown_confirm';const fallback=action==='reboot'?'MuPiBox jetzt neu starten?':'MuPiBox jetzt sicher herunterfahren?';if(!window.confirm(t(key,fallback)))return;const button=$(action==='reboot'?'reboot-box':'shutdown-box');button.disabled=true;try{await request('/api/admin/system/power',{method:'POST',body:JSON.stringify({action})});message(t(action==='reboot'?'reboot_scheduled':'shutdown_scheduled',action==='reboot'?'Neustart wurde ausgelöst.':'Herunterfahren wurde ausgelöst.'));}catch(error){button.disabled=false;message(error.message,true)}}
async function offerRebootAfterChange(savedKey,savedFallback){
 message(t(savedKey,savedFallback));
 if(!window.confirm(t('reboot_required_prompt','Diese Änderung wird erst nach einem Neustart vollständig wirksam. MuPiBox jetzt neu starten?')))return;
 try{
  await request('/api/admin/system/power',{method:'POST',body:JSON.stringify({action:'reboot'})});
  message(t('reboot_scheduled','Neustart wurde ausgelöst.'))
 }catch(error){message(error.message,true)}
}
function wifiBars(percent){const level=percent>=75?4:percent>=50?3:percent>=25?2:1;return '▂▄▆█'.slice(0,level)}
function rememberBluetoothDevices(devices){
 window.bluetoothKnownDevices=window.bluetoothKnownDevices||{};
 devices.forEach(d=>{window.bluetoothKnownDevices[d.address]=d.name||d.address})
}
function renderBluetoothRows(root,devices,emptyText){
 root.replaceChildren();rememberBluetoothDevices(devices);
 if(!devices.length){const empty=document.createElement('p');empty.className='hint';empty.textContent=emptyText;root.append(empty);return}
 devices.forEach(device=>{
  const row=document.createElement('div');row.className='device-row bt-device-row';
  const info=document.createElement('div');info.className='bt-device-info';
  const name=document.createElement('span');name.textContent=(device.connected?'● ':'')+(device.name||device.address)+(device.connected&&device.audio_sink?' · '+t('bluetooth_audio_output','Audioausgang'):'');
  const address=document.createElement('small');address.textContent=device.address;info.append(name,address);
  const actions=document.createElement('div');actions.className='toolbar';
  const rename=document.createElement('button');rename.type='button';rename.className='bt-action';rename.textContent=t('bluetooth_rename','Name');rename.onclick=()=>renameBluetoothDevice(device);actions.append(rename);
  const known=device.paired||device.connected;const action=known?(device.connected?'disconnect':'connect'):'pair';const button=document.createElement('button');button.type='button';button.className='bt-action';button.textContent=t('bluetooth_'+action,action);button.onclick=()=>bluetoothAction(action,device.address);actions.append(button);
  if(device.paired){const remove=document.createElement('button');remove.type='button';remove.className='danger bt-action';remove.textContent=t('bluetooth_remove','Entfernen');remove.onclick=()=>bluetoothAction('remove',device.address);actions.append(remove)}
  row.append(info,actions);root.append(row)
 })
}
async function renameBluetoothDevice(device){
 const address=String(device.address||'').toUpperCase();if(!address)return;
 const names=settings?.bluetooth?.device_names||{};
 const current=names[address]||((device.name&&!/^unknown$/i.test(device.name))?device.name:'');
 const entered=window.prompt(t('bluetooth_rename_prompt','Eigener Anzeigename für dieses Bluetooth-Gerät. Leer lassen, um wieder den automatisch erkannten Namen zu verwenden.'),current);
 if(entered===null)return;
 const value=entered.trim().slice(0,80);
 const next=JSON.parse(JSON.stringify(settings||{}));
 next.bluetooth={...(next.bluetooth||{}),device_names:{...((next.bluetooth||{}).device_names||{})}};
 if(value)next.bluetooth.device_names[address]=value;else delete next.bluetooth.device_names[address];
 try{
  next.output=(await request('/api/admin/settings')).output;
  const result=await request('/api/admin/settings',{method:'PUT',body:JSON.stringify(next)});
  settings=result.settings;
  message(value?t('bluetooth_name_saved','Bluetooth-Name gespeichert.'):t('bluetooth_name_reset','Eigener Bluetooth-Name entfernt.'));
  await refreshBluetoothList(false);
  if(window.bluetoothDiscoveredDevices?.length){
   window.bluetoothDiscoveredDevices=window.bluetoothDiscoveredDevices.map(item=>item.address===address?{...item,name:value||item.name}:item);
   renderBluetoothDiscovery(window.bluetoothDiscoveredDevices)
  }
 }catch(error){message(error.message,true)}
}
// Two headphones that play at the same time: both choices or none are stored.
function renderBluetoothPair(devices){
 const pair=settings?.output?.bluetooth_pair||[];
 const headphones=devices.filter(device=>device.paired&&device.audio_sink);
 pair.forEach(address=>{if(!headphones.some(device=>device.address===address))headphones.push({address,name:bluetoothDeviceName(address)})});
 $('bluetooth-pair').hidden=headphones.length<2;
 ['bluetooth-pair-first','bluetooth-pair-second'].forEach((id,index)=>{
  const select=$(id);if(document.activeElement===select)return;
  select.replaceChildren(new Option(t('bluetooth_pair_none','Keiner'),''),...headphones.map(device=>new Option(device.name||device.address,device.address)));
  select.value=pair[index]||''
 })
}
async function saveBluetoothPair(){
 const first=$('bluetooth-pair-first').value,second=$('bluetooth-pair-second').value;
 if(first===second&&first){message(t('bluetooth_pair_same','Bitte zwei verschiedene Kopfhörer wählen.'),true);return}
 // One choice alone changes nothing; clearing one of two removes the pair.
 const configured=settings?.output?.bluetooth_pair||[];
 if(!configured.length&&(!first||!second))return;
 try{
  const next=await request('/api/admin/settings');
  next.output={...(next.output||{}),bluetooth_pair:first&&second?[first,second]:[],bluetooth_pair_active:false};
  const result=await request('/api/admin/settings',{method:'PUT',body:JSON.stringify(next)});
  settings=result.settings;
  message(first&&second?t('bluetooth_pair_saved','Gespeichert. An der Box unter „Wiedergabe auf …“ auswählen.'):t('bluetooth_pair_removed','Das Kopfhörerpaar ist entfernt.'));
  await refreshBluetoothList(false)
 }catch(error){message(error.message,true)}
}
function renderBluetoothKnown(devices,resetNames=false){
 if(resetNames)window.bluetoothKnownDevices={};
 renderBluetoothRows($('bluetooth-devices'),devices,t('no_paired_bluetooth_devices','Noch keine Geräte gekoppelt oder verbunden.'))
 renderBluetoothPair(devices)
}
function renderBluetoothDiscovery(devices){
 window.bluetoothDiscoveredDevices=devices;
 $('bluetooth-discovery').hidden=false;
 renderBluetoothRows($('bluetooth-discovered-devices'),devices,t('no_new_bluetooth_devices','Keine neuen Geräte gefunden.'))
}
function clearBluetoothDiscovery(){
 window.bluetoothDiscoveredDevices=[];
 $('bluetooth-discovery').hidden=true;
 $('bluetooth-discovered-devices').replaceChildren()
}
// Runs one Bluetooth command with a visible progress line (text, spinner, elapsed seconds),
// disables the Bluetooth buttons meanwhile and leaves the result (ok/error) on screen.
async function withBluetoothProgress(text,work,doneText){
 const box=$('bluetooth-status'),label=$('bluetooth-status-text'),spinner=box.querySelector('.bt-spinner'),progress=$('bluetooth-progress');
 const buttons=[...document.querySelectorAll('#scan-bluetooth,#bluetooth-devices button,#bluetooth-discovered-devices button')];
 const started=Date.now();
 const tick=()=>{label.textContent=text+' ('+Math.round((Date.now()-started)/1000)+' s)'};
 box.className='bt-status running';box.hidden=false;spinner.hidden=false;progress.hidden=false;tick();
 const timer=setInterval(tick,1000);buttons.forEach(b=>b.disabled=true);
 try{const result=await work();clearInterval(timer);spinner.hidden=true;progress.hidden=true;box.className='bt-status ok';label.textContent=doneText||t('bluetooth_action_done','Bluetooth-Aktion abgeschlossen.');return result}
 catch(error){clearInterval(timer);spinner.hidden=true;progress.hidden=true;box.className='bt-status err';label.textContent=error.message;throw error}
 finally{clearInterval(timer);buttons.forEach(b=>b.disabled=false)}
}
async function scanBluetooth(){
 if(bluetoothSettingsBusy){message(t('bluetooth_wait_ready','Bluetooth wird noch aktiviert. Bitte warten, bis „Bluetooth ist bereit“ angezeigt wird.'),true);return}
 if(!field('bluetooth_enabled').checked){message(t('bluetooth_disabled_scan','Bluetooth ist ausgeschaltet.'),true);return}
 try{await withBluetoothProgress(t('bluetooth_status_scan','Suche nach Geräten … (ca. 10 s)'),async()=>{
  const data=await request('/api/connectivity/bluetooth?scan=1');
  renderBluetoothDiscovery((data.devices||[]).filter(device=>!device.paired&&!device.connected));
  await refreshBluetoothList(false);
  return data
 },t('bluetooth_done_scan','Suche abgeschlossen.'))}catch(error){message(error.message,true)}
}
function bluetoothDeviceName(address){return (window.bluetoothKnownDevices||{})[address]||address}
async function bluetoothAction(action,address){
 const name=bluetoothDeviceName(address);
 const status={pair:t('bluetooth_status_pair','Koppeln mit {name} … Gerät im Kopplungsmodus lassen (bis zu 60 s)'),connect:t('bluetooth_status_connect','Verbinde mit {name} …'),disconnect:t('bluetooth_status_disconnect','Trenne {name} …'),remove:t('bluetooth_status_remove','Entferne {name} …')}[action]||'…';
 const done={pair:t('bluetooth_done_pair','{name}: gekoppelt und verbunden.'),connect:t('bluetooth_done_connect','{name}: verbunden.'),disconnect:t('bluetooth_done_disconnect','{name}: getrennt.'),remove:t('bluetooth_done_remove','{name}: entfernt.')}[action];
 try{
  await withBluetoothProgress(status.replace('{name}',name),()=>request('/api/connectivity/bluetooth/command',{method:'POST',body:JSON.stringify({action,address})}),(done||'').replace('{name}',name));
  if(action==='pair'&&window.bluetoothDiscoveredDevices){
   renderBluetoothDiscovery(window.bluetoothDiscoveredDevices.filter(device=>device.address!==address))
  }
  setTimeout(()=>{refreshBluetoothList(false)},600)
 }catch(error){message(error.message,true)}
}
// Known devices stay visible permanently; discovery results are a separate, optional list.
async function refreshBluetoothList(reset=false){
 if(reset){if(!bluetoothSettingsBusy)$('bluetooth-status').hidden=true;window.bluetoothKnownDevices={};clearBluetoothDiscovery()}
 try{const data=await request('/api/connectivity/bluetooth');renderBluetoothKnown(data.devices||[],reset)}catch(error){/* keep the last result visible */}
}

function showLogin(){setMupiLoading('bootstrap',false);setMupiLoading('dashboard',false);setMupiLoading('update',false);quickDiagnosticsGeneration++;quickUpdateCheckGeneration++;setQuickUpdateCandidate(null);setQuickUpdateState('unknown');clearTimeout(mobileDashboardTimer);$('admin-quick-panel').hidden=true;authState.authenticated=false;document.body.classList.remove('admin-authenticated');stopScreenshotLive();stopRemoteDisplayClient();stopSystemMetricsPolling();$('login-view').hidden=false;$('login-form').hidden=false;$('setup-form').hidden=true;$('admin-nav').hidden=true;$('admin-group-nav').hidden=true;$('admin-main').hidden=true;$('state').textContent=t('login_required','Anmeldung erforderlich');$('login-password').focus();document.dispatchEvent(new Event('mupibox-admin-logout'))}
// showSetup asks for the first Admin password: until it exists the box
// answers nothing else (FINDING-011), so this replaces the whole Admin.
function showSetup(){showLogin();authState.setup_required=true;$('login-form').hidden=true;$('setup-form').hidden=false;$('state').textContent=t('admin_setup_title','Admin-Passwort festlegen');$('setup-password').focus()}
function showAdmin(){authState.authenticated=true;setTimeout(()=>{void checkQuickUpdateAvailability()},1500);document.body.classList.add('admin-authenticated');syncAdminPresentationTheme();primeAdminRouteShell();void refreshAdminBuildRoutes();$('login-view').hidden=true;$('admin-nav').hidden=false;$('admin-group-nav').hidden=false;$('admin-main').hidden=false}
function renderPasswordState(){
 if(!settings)return;
 const protectedMode=!!authState.protected;
 $('password-warning').hidden=protectedMode;
 $('current-password-label').hidden=!protectedMode;
 $('disable-password').hidden=!protectedMode||!!authState.password_required;
 $('logout').hidden=!protectedMode;
 $('password-state').textContent=protectedMode?t('password_active','Passwortschutz ist aktiv.'):t('password_inactive','Noch kein Admin-Passwort gesetzt.');
 $('save-password').textContent=t(protectedMode?'change_password':'save_password',protectedMode?'Passwort ändern':'Passwort setzen');
 $('system-password-protection-hint').hidden=protectedMode;
 $('system-password-account').disabled=!protectedMode;
 $('system-password-new').disabled=!protectedMode;
 $('system-password-confirm').disabled=!protectedMode;
 $('save-system-password').disabled=!protectedMode;
 toggleParentalUI()
}
function appPairingIsIOS(){
 const ua=navigator.userAgent||'',platform=navigator.platform||'';
 return /iPhone|iPad|iPod/i.test(ua)||(platform==='MacIntel'&&Number(navigator.maxTouchPoints)>1)
}
function appPairingLocalURL(code){
 return location.origin+'/app/#pair='+appPairPayload(code)
}
function appPairPayload(code){
 const hostname=($('hostname-current')?.textContent||'').trim().toLowerCase();
 const validHostname=/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(hostname);
 const port=location.port||'8090';
 const preferred=validHostname?'http://'+hostname+'.local:'+port:location.origin;
 const payload=JSON.stringify({v:1,url:preferred,fallback_url:location.origin,code});
 const bytes=new TextEncoder().encode(payload);
 let binary='';bytes.forEach(byte=>binary+=String.fromCharCode(byte));
 return btoa(binary).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'')
}
function renderAppPairings(pairings=[]){
 const root=$('app-pairing-list');if(!root)return;root.replaceChildren();
 if(!pairings.length){const p=document.createElement('p');p.className='hint';p.textContent=t('app_pairing_none','Noch keine App verbunden.');root.append(p);return}
 pairings.forEach(item=>{
  const row=document.createElement('div');row.className='app-pairing-row';
  const text=document.createElement('span');
  const name=document.createElement('strong');name.textContent=item.name||t('app_pairing_device','MuPiBox App');
  const created=document.createElement('small');created.textContent=t('app_pairing_created','Verbunden: {date}').replace('{date}',new Date(item.created_at).toLocaleString());
  const scope=document.createElement('small');scope.textContent=item.scope==='parent'?t('app_pairing_scope_parent','Elternrechte'):t('app_pairing_scope_control','Steuerung');
  const remote=document.createElement('small');remote.textContent=item.remote_enabled?t('app_pairing_remote','Fernzugriff: Ende-zu-Ende verschlüsselt'):t('app_pairing_local_only','Nur lokal');
  text.append(name,scope,remote,created);
  const actions=document.createElement('div');actions.className='app-pairing-actions';
  const rename=document.createElement('button');rename.type='button';rename.textContent=t('app_pairing_rename','Name');
  rename.onclick=async()=>{const value=window.prompt(t('app_pairing_rename_prompt','Anzeigename für dieses Smartphone / diese App:'),item.name||'');if(value===null)return;rename.disabled=true;try{await request('/api/admin/app/pairings/'+encodeURIComponent(item.id),{method:'PUT',body:JSON.stringify({name:value.trim()})});await loadAppPairings();message(t('app_pairing_renamed','App-Name gespeichert.'))}catch(error){message(error.message,true)}finally{rename.disabled=false}};
  const revoke=document.createElement('button');revoke.type='button';revoke.className='danger';revoke.textContent=t('app_pairing_revoke','Verbindung trennen');
  revoke.onclick=async()=>{if(!window.confirm(t('app_pairing_revoke_confirm','Diese App wirklich von der Box trennen?')))return;revoke.disabled=true;try{await request('/api/admin/app/pairings/'+encodeURIComponent(item.id),{method:'DELETE'});await loadAppPairings();message(t('app_pairing_revoked','App-Verbindung getrennt.'))}catch(error){message(error.message,true)}finally{revoke.disabled=false}};
  actions.append(rename,revoke);row.append(text,actions);root.append(row)
 })
}
async function loadAppPairings(){
 try{const data=await request('/api/admin/app/pairings');renderAppPairings(data.pairings||[])}
 catch(error){const root=$('app-pairing-list');if(root){root.replaceChildren();const p=document.createElement('p');p.className='hint';p.textContent=error.message;root.append(p)}}
}
async function createAppPairingCode(){
 const button=$('app-pairing-create');button.disabled=true;
 try{
  const data=await request('/api/admin/app/pairing-code',{method:'POST',body:'{}'});
  const code=String(data.code||'');
  $('app-pairing-code').textContent=code.replace(/(\d{3})(\d{3})/,'$1 $2');
  $('app-pairing-expiry').textContent=t('app_pairing_expires','Gültig bis {time}.').replace('{time}',new Date(data.expires_at).toLocaleTimeString([], {hour:'2-digit',minute:'2-digit'}));
  $('app-pairing-open').href=appPairingLocalURL(code);
  $('app-pairing-central').href='https://app.mupibox.de/#pair='+appPairPayload(code);
  $('app-pairing-code-wrap').hidden=false;
  message(t('app_pairing_ready','Verbindungscode erstellt.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
async function login(event){event.preventDefault();const button=$('login-form').querySelector('button');button.disabled=true;try{await request('/api/admin/login',{method:'POST',body:JSON.stringify({password:$('login-password').value})});$('login-password').value='';authState={...authState,protected:true,authenticated:true,setup_required:false};await loadAdminExpertMode();showAdmin();await load();restoreAdminRoute();document.dispatchEvent(new Event('mupibox-admin-ready'))}catch(error){message(t('login_failed','Anmeldung fehlgeschlagen.'),true)}finally{button.disabled=false}}
function adminPasswordProblem(next,confirm){if([...next].length<6)return t('password_too_short','Das Passwort muss mindestens 6 Zeichen enthalten.');if(!/\p{L}/u.test(next)||!/\p{Nd}/u.test(next))return t('password_needs_letters_digits','Das Passwort muss Buchstaben und Zahlen enthalten.');if(next!==confirm)return t('password_mismatch','Die neuen Passwörter stimmen nicht überein.');return ''}
async function setupPassword(event){event.preventDefault();const next=$('setup-password').value;const problem=adminPasswordProblem(next,$('setup-password-confirm').value);if(problem){message(problem,true);return}const button=$('setup-form').querySelector('button');button.disabled=true;try{await request('/api/admin/password',{method:'PUT',body:JSON.stringify({current_password:'',new_password:next})});$('setup-password').value='';$('setup-password-confirm').value='';authState={...authState,protected:true,authenticated:true,setup_required:false};await loadAdminExpertMode();showAdmin();await load();restoreAdminRoute();document.dispatchEvent(new Event('mupibox-admin-ready'));message(t('password_saved','Admin-Passwort gespeichert.'))}catch(error){message(error.message,true)}finally{button.disabled=false}}
async function savePassword(){const current=$('current-password').value;const next=$('new-password').value;const confirm=$('confirm-password').value;if([...next].length<6){message(t('password_too_short','Das Passwort muss mindestens 6 Zeichen enthalten.'),true);return}if(!/\p{L}/u.test(next)||!/\p{Nd}/u.test(next)){message(t('password_needs_letters_digits','Das Passwort muss Buchstaben und Zahlen enthalten.'),true);return}if(next!==confirm){message(t('password_mismatch','Die neuen Passwörter stimmen nicht überein.'),true);return}const button=$('save-password');button.disabled=true;try{await request('/api/admin/password',{method:'PUT',body:JSON.stringify({current_password:current,new_password:next})});$('current-password').value='';$('new-password').value='';$('confirm-password').value='';authState={...authState,protected:true,authenticated:true,setup_required:false};renderPasswordState();message(t('password_saved','Admin-Passwort gespeichert.'))}catch(error){message(error.message,true)}finally{button.disabled=false}}
async function disablePassword(){
 const current=$('current-password').value;
 if(!current){message(t('password_current_required','Bitte das aktuelle Admin-Passwort eingeben.'),true);return}
 if(!window.confirm(t('password_disable_confirm','Passwortschutz wirklich deaktivieren? Das Adminportal ist danach im lokalen Netzwerk ohne Anmeldung erreichbar.')))return;
 const button=$('disable-password');button.disabled=true;
 try{
  await request('/api/admin/password',{method:'DELETE',body:JSON.stringify({current_password:current})});
  $('current-password').value='';$('new-password').value='';$('confirm-password').value='';
  authState={protected:false,authenticated:true};
  renderPasswordState();
  message(t('password_disabled','Passwortschutz deaktiviert.'))
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
async function saveSystemPassword(){
 if(!authState.protected){message(t('system_access_requires_admin','Zum Ändern von Systempasswörtern muss zuerst ein Admin-Passwort gesetzt werden.'),true);return}
 const password=$('system-password-new').value,confirm=$('system-password-confirm').value;
 const bytes=new TextEncoder().encode(password).length;
 if(bytes<8||bytes>100){message(t('system_access_password_length','Das Systempasswort muss 8–100 Byte lang sein.'),true);return}
 if(password.includes(':')||password.includes('\n')||password.includes('\r')){message(t('system_access_password_chars','Doppelpunkte und Zeilenumbrüche sind im Systempasswort nicht zulässig.'),true);return}
 if(password!==confirm){message(t('system_access_password_mismatch','Die Systempasswörter stimmen nicht überein.'),true);return}
 const selected=$('system-password-account').value;
 const accounts=selected==='both'?['root','dietpi']:[selected];
 if(!window.confirm(t('system_access_confirm','Linux-Passwort für {accounts} wirklich ändern?').replace('{accounts}',accounts.join(' + '))))return;
 const button=$('save-system-password');button.disabled=true;
 try{
  await request('/api/admin/system/password',{method:'PUT',body:JSON.stringify({accounts,password})});
  $('system-password-new').value='';$('system-password-confirm').value='';
  message(t('system_access_saved','Systempasswort geändert.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=!authState.protected}
}
async function logout(){try{await request('/api/admin/logout',{method:'POST'});showLogin()}catch(error){message(error.message,true)}}
// What parents have to do themselves after a restore, or an empty text.
function restoredAppsNotes(apps){
 if(!apps)return '';
 const names=list=>(list||[]).map(app=>app.name||app.id).filter((name,i,all)=>all.indexOf(name)===i).join(', ');
 const notes=[];
 const add=(key,fallback,list)=>{const text=names(list);if(text)notes.push(t(key,fallback).replace('{apps}',()=>text))};
 const skipped=apps.skipped||[],because=reason=>skipped.filter(app=>app.reason===reason);
 add('restore_apps_missing','Nicht installiert: {apps}. Diese Apps bitte im Community Store neu installieren.',skipped.filter(app=>app.reason!=='incompatible'&&app.reason!=='password'));
 add('restore_apps_incompatible','Diese Apps brauchen eine neuere MuPiBox-Version: {apps}. Bitte zuerst die Box aktualisieren.',because('incompatible'));
 if(because('password').length)notes.push(t('restore_apps_password','Community-Apps wurden nicht übernommen, weil im Backup kein Admin-Passwort gesetzt ist.'));
 add('restore_apps_setup','Noch ausgeschaltet, bis der Dienst eingerichtet ist: {apps}',apps.off);
 add('restore_apps_partial','Nicht vollständig übernommen: {apps}',(apps.problems||[]).concat((apps.themes||[]).filter(theme=>theme.reason)));
 if(apps.home_assistant_token_needed)notes.push(t('restore_ha_token','Bitte den Home-Assistant-Token neu eingeben.'));
 return notes.join('\n\n');
}
async function restoreBackup(){
 const file=$('restore-file').files[0];
 if(!file){message(t('restore_choose_file','Bitte zuerst eine Backup-Datei auswählen.'),true);return}
 const contentsOnly=$('restore-contents-only').checked;
 if(!window.confirm(contentsOnly?t('restore_contents_confirm','Inhalte werden ersetzt, Einstellungen dieser Box bleiben erhalten. Fortfahren?'):t('restore_confirm','Einstellungen und Fortschritt werden durch das Backup ersetzt. Wirklich fortfahren?')))return;
 const button=$('restore-backup');button.disabled=true;
 const form=new FormData();form.append('backup',file);
 const includeMedia=$('restore-media').checked;
 try{
  const restoreURL='/api/admin/restore?include_media='+String(includeMedia)+'&contents_only='+String(contentsOnly);
  let result=await request(restoreURL,{method:'POST',body:form});
  if(result.classic_preview){
   const report=result.report||{};
   const text=t('classic_restore_preview','Das ist ein Backup einer Classic-Box. Übernommen wird nur die Mediathek.\n\nEinträge: {entries}\nDavon übertragbar: {converted}\nNicht übertragbar: {skipped}\nKategorien: {categories}\nAudio- und Bilddateien im Backup: {files}\n\nBei mehreren Benutzern zählt nur der zuletzt aktive. Anmeldungen, Einstellungen, Karten, Hörpositionen und Kinderprofile werden hier nicht übernommen.\n\nDie Inhalte dieser Box werden ersetzt, ihre Einstellungen bleiben. Bewahre das Classic-Backup auf.\n\nMediathek jetzt übernehmen?')
    .replace('{entries}',String(report.entries||0)).replace('{converted}',String(report.converted||0)).replace('{skipped}',String(report.skipped||0)).replace('{categories}',String(report.categories||0)).replace('{files}',String(report.media_files||0));
   if(!window.confirm(text))return;
   result=await request(restoreURL+'&classic_import=true',{method:'POST',body:form});
  }
  $('restore-file').value='';
  if(result.login_required)showLogin();
  message(result.contents_only?t('restore_contents_done','Inhalte übernommen. Die Einstellungen und Anmeldedaten dieser Box bleiben erhalten.'):t('restore_done','Backup wiederhergestellt. Bitte mit dem Passwort aus dem Backup anmelden.'));
  // A message would be gone before anybody has logged in again.
  const notes=restoredAppsNotes(result.apps);
  if(notes)window.alert(notes);
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
// Legacy Git/GitHub update endpoints remain backend-only for development.
// Quick Links update notice: use the backend's exact eligibility result
// (manifest selection, configured channel and installed-version comparison).
// The POST check only reads the manifest; it never installs software.
// Only the first authenticated Admin visit of each local calendar day checks
// the update manifest automatically. Manual checks and channel changes bypass
// this daily cache. A failed check is never displayed as "up to date".
const QUICK_UPDATE_DAY_KEY='mupibox-admin-daily-update-v1';
const QUICK_UPDATE_RETRY_MS=5*60*1000;
let quickUpdateLastCheck=0,quickUpdateCheckInFlight=false,quickUpdateCheckGeneration=0;
let quickUpdateState='unknown';
function quickUpdateDay(){
 const d=new Date(),pad=n=>String(n).padStart(2,'0');
 return d.getFullYear()+'-'+pad(d.getMonth()+1)+'-'+pad(d.getDate());
}
function setQuickUpdateState(state){
 quickUpdateState=state;
 const link=document.querySelector('.classic-version-link');
 if(link&&typeof renderClassicVersion==='function')renderClassicVersion(link);
}
function readQuickUpdateDaily(){
 try{
  const entry=JSON.parse(localStorage.getItem(QUICK_UPDATE_DAY_KEY)||'null');
  if(!entry||entry.day!==quickUpdateDay()||!classicInstalledVersion||entry.installedVersion!==classicInstalledVersion)return null;
  if(entry.state==='current'&&!entry.releaseVersion)return entry;
  if(entry.state==='available'&&typeof entry.releaseVersion==='string'&&entry.releaseVersion)return entry;
 }catch(_){/* Storage may be unavailable in private browsing. */}
 return null;
}
function storeQuickUpdateDaily(state,installedVersion,releaseVersion='',day=quickUpdateDay()){
 if(!installedVersion||!['available','current'].includes(state))return;
 try{localStorage.setItem(QUICK_UPDATE_DAY_KEY,JSON.stringify({day,installedVersion,state,releaseVersion}));}
 catch(_){/* Continue using the in-memory result. */}
}
function clearQuickUpdateDaily(){try{localStorage.removeItem(QUICK_UPDATE_DAY_KEY)}catch(_){}}

function renderQuickUpdateNotice(){
 const version=quickUpdateAvailable?.version||'';
 document.querySelectorAll('#admin-nav .admin-quick-update').forEach(button=>{
  button.hidden=!version;
  const label=button.querySelector('strong'),detail=button.querySelector('small');
  if(label)label.textContent=t('admin_quick_update','Neues Update');
  if(detail)detail.textContent=version;
  button.setAttribute('aria-label',t('admin_quick_update','Neues Update')+(version?' · '+version:''));
 });
 const mobile=$('mobile-quick-update'),mobileVersion=$('mobile-quick-update-version');
 if(mobile)mobile.hidden=!version;
 if(mobileVersion)mobileVersion.textContent=version;
 if(typeof renderMobileMore==='function')renderMobileMore();
 const badge=document.querySelector('.classic-version-link');
 if(badge&&typeof renderClassicVersion==='function')renderClassicVersion(badge);
}
function setQuickUpdateCandidate(release){
 quickUpdateAvailable=release?.version?release:null;
 renderQuickUpdateNotice();
 if(quickUpdateAvailable)setQuickUpdateState('available')
}
// The update page leads with one card: checking, available (one big
// "Update now" button), current, running or failed.
function renderUpdateHero(state,version=''){
 const hero=$('update-hero');if(!hero)return;
 hero.dataset.state=state;
 const titles={checking:t('update_hero_checking','Suche nach Updates …'),available:t('update_hero_available','Update verfügbar: {version}'),current:t('update_hero_current','MuPiBox ist aktuell'),running:t('update_hero_running','Update läuft …'),failed:t('update_hero_failed','Update fehlgeschlagen'),complete:t('update_complete','Update abgeschlossen.')};
 $('update-hero-title').textContent=(titles[state]||'').replace('{version}',version);
}
// Opening the update page uses the check the admin page already ran in the
// background, or checks now when that is older than five minutes.
function openUpdatesPage(){
 if($('update-hero')?.dataset.state==='running')return;
 if(quickUpdateAvailable?.version&&!quickUpdateAvailable.notes){void checkAlphaUpdate();return}
 if(quickUpdateAvailable){showQuickUpdateCandidateInSettings();return}
 if(quickUpdateState==='checking'){renderUpdateHero('checking');return}
 if(quickUpdateState==='running'){renderUpdateHero('running');return}
 if(quickUpdateState==='error'){renderUpdateHero('failed');return}
 if(quickUpdateState!=='current'||!quickUpdateLastCheck){void checkAlphaUpdate();return}
 renderUpdateHero('current')
}
function showQuickUpdateCandidateInSettings(){
 if(!quickUpdateAvailable||!authState.authenticated)return;
 // The details are the existing update page; do not start installation.
 alphaUpdateRelease=quickUpdateAvailable;
 renderUpdateHero('available',quickUpdateAvailable.version);
 $('alpha-update-install').disabled=false;
 $('alpha-update-detail').textContent=t('alpha_update_available','Verfügbar: {version}').replace('{version}',quickUpdateAvailable.version);
 showReleaseNotes($('alpha-update-notes'),quickUpdateAvailable.notes||'')
}
function openQuickUpdatePage(){
 navigateAdmin('maintenance','updates');
 showQuickUpdateCandidateInSettings()
}
async function checkQuickUpdateAvailability(force=false){
 if(!authState.authenticated||document.hidden||quickUpdateCheckInFlight)return;
 if(!classicInstalledVersion&&typeof loadClassicVersion==='function'){
  await loadClassicVersion();
  if(!authState.authenticated||document.hidden||quickUpdateCheckInFlight)return;
 }
 if(!force){
  const cached=readQuickUpdateDaily();
  if(cached){
   quickUpdateLastCheck=Date.now();
   setQuickUpdateCandidate(cached.state==='available'?{version:cached.releaseVersion}:null);
   setQuickUpdateState(cached.state);
   return;
  }
  // A failed network check can be retried after five minutes, not repeatedly
  // from every visibility/focus event while offline.
  if(quickUpdateState==='error'&&Date.now()-quickUpdateLastCheck<QUICK_UPDATE_RETRY_MS)return;
 }
 quickUpdateCheckInFlight=true;
 quickUpdateLastCheck=Date.now();
 const checkedDay=quickUpdateDay();
 setQuickUpdateState('checking');
 const generation=++quickUpdateCheckGeneration;
 try{
  // Compare against the selected channel and installed release. The status
  // response also lets us distinguish updates in progress from available ones.
  const status=await request('/api/admin/system/update/status');
  if(!authState.authenticated||generation!==quickUpdateCheckGeneration)return;
  if(status.status?.state==='running'){
   setQuickUpdateCandidate(null);setQuickUpdateState('running');return;
  }
  const result=await request('/api/admin/system/update/check',{method:'POST'});
  if(!authState.authenticated||generation!==quickUpdateCheckGeneration)return;
  const release=result.update_available&&result.release?.version?result.release:null;
  const state=release?'available':'current';
  setQuickUpdateCandidate(release);
  setQuickUpdateState(state);
  storeQuickUpdateDaily(state,classicInstalledVersion||status.current_version||status.status?.current_version||'',release?.version||'',checkedDay);
 }catch(error){
  if(authState.authenticated&&generation===quickUpdateCheckGeneration){
   setQuickUpdateCandidate(null);
   setQuickUpdateState('error');
   console.warn('Update availability check failed:',error);
  }
 }finally{
  quickUpdateCheckInFlight=false;
  if(authState.authenticated&&!document.hidden&&quickUpdateLastCheck===0)void checkQuickUpdateAvailability();
 }
}
function invalidateQuickUpdateCheck(){
 quickUpdateCheckGeneration++;
 quickUpdateLastCheck=0;
 clearQuickUpdateDaily();
 setQuickUpdateCandidate(null);
 setQuickUpdateState('unknown');
 // Wait for any previous check before refreshing against a new channel.
 if(!quickUpdateCheckInFlight)void checkQuickUpdateAvailability(true)
}
let dietPiLastPoll=0,dietPiPolling=false,dietPiJobBusy=false,dietPiStartingUntil=0,dietPiStartedAt=0,dietPiStartMode="install";
function renderDietPiUpdate(data){
 const job=data.job||{};
 const jobRunning=job.state==='running';
 // Ignore the previous completed job while systemd starts the new worker.
 const freshJob=job.updated_at&&dietPiStartedAt&&job.updated_at>=dietPiStartedAt;
 if(jobRunning||freshJob){dietPiStartingUntil=0;dietPiStartedAt=0}
 const expired=dietPiStartedAt&&dietPiStartingUntil<=Date.now()&&!jobRunning;
 if(expired){dietPiStartedAt=0;dietPiStartingUntil=0}
 const pending=!jobRunning&&dietPiStartingUntil>Date.now();
 const busy=jobRunning||pending;
 const wasBusy=dietPiJobBusy;
 dietPiJobBusy=busy;
 const current=data.installed||'—',available=data.available||'';
 $('os-package-dietpi').textContent=current;
 const badge=$('dietpi-update-badge'),status=$('dietpi-update-state');
 const updateAvailable=!!data.update_available;
 badge.hidden=!updateAvailable;
 badge.dataset.state=updateAvailable?'available':'current';
 if(updateAvailable)badge.textContent=t('dietpi_update_available','Update verfügbar: {version}').replace('{version}',available);
 $('dietpi-update-check').disabled=busy;
 $('dietpi-update-install').disabled=busy||!updateAvailable;
 $('dietpi-update-log').textContent=data.log||'';
 const overlayTitle=(job.mode==='check'&&!pending)||(pending&&dietPiStartMode==='check')
  ?t('dietpi_update_overlay_check','DietPi wird geprüft …')
  :t('dietpi_update_overlay_install','DietPi wird aktualisiert …');
 setMupiLoading('dietpi',busy&&osPackageVisible(),overlayTitle,
  pending?t('dietpi_update_starting','DietPi-Wartung wird gestartet …'):(job.step||''),null,true);
 if(!busy&&wasBusy){
  if(job.state==='failed'||job.state==='interrupted')message(t('dietpi_update_failed','DietPi-Update fehlgeschlagen.'),true);
  else if(job.state==='completed')message(t('dietpi_update_completed','DietPi-Wartung abgeschlossen.'));
 }
 if(expired){
  status.textContent=t('dietpi_update_start_unconfirmed','DietPi-Wartung konnte nicht bestätigt werden. Dienst und Protokoll prüfen.');
 }else if(pending){
  status.textContent=t('dietpi_update_starting','DietPi-Wartung wird gestartet …');
 }else if(job.state==='running'){
  status.textContent=t('dietpi_update_running','DietPi-Wartung läuft …')+' '+(job.step||'');
 }else if(job.state==='failed'||job.state==='interrupted'){
  status.textContent=t('dietpi_update_failed','DietPi-Aktualisierung nicht abgeschlossen. Protokoll prüfen.')+' '+(job.error||job.step||'');
 }else if(job.state==='completed'&&job.mode==='install'){
  status.textContent=t('dietpi_update_completed','DietPi-Aktualisierung abgeschlossen. Prüfe, ob ein Neustart nötig ist.');
 }else if(updateAvailable){
  status.textContent=t('dietpi_update_found','Installiert: {current} · Verfügbar: {version}')
   .replace('{current}',current).replace('{version}',available);
 }else if(data.supported){
  status.textContent=t('dietpi_update_current','Kein neuerer DietPi-Stand im lokalen Cache. Mit Prüfen aktualisieren.');
 }else{
  status.textContent=t('dietpi_update_unavailable','DietPi konnte nicht erkannt werden.');
 }
}
async function pollDietPiUpdate(force=false){
 if(!osPackageVisible()){setMupiLoading('dietpi',false);return}
 if(dietPiPolling)return;
 if(!force&&Date.now()-dietPiLastPoll<4000)return;
 dietPiPolling=true;dietPiLastPoll=Date.now();
 try{
  const data=await request('/api/admin/system/dietpi');
  renderDietPiUpdate(data);
 }catch(error){
  $('dietpi-update-state').textContent=error.message;
  if(dietPiStartingUntil<Date.now()){dietPiJobBusy=false;setMupiLoading('dietpi',false)}
 }finally{dietPiPolling=false}
}
async function startDietPiUpdate(mode){
 if(osPackageWasBusy||osPackagePendingStart>Date.now()||dietPiJobBusy){
  message(t('dietpi_update_busy','Another system update is running.'),true);return
 }
 if(mode==='install'){
  const prompt=t('dietpi_update_confirm',
   'Offizielles DietPi-Update installieren? Systempakete können sich ändern und ein Neustart kann nötig sein. MuPiBox hat dafür keinen automatischen Rollback. Erstelle vorher ein Systembackup.');
  if(!window.confirm(prompt))return;
 }
 dietPiStartingUntil=Date.now()+8000;
 dietPiStartedAt=Math.floor(Date.now()/1000);
 dietPiStartMode=mode;
 dietPiJobBusy=true;
 setMupiLoading('dietpi',osPackageVisible(),
  mode==='check'?t('dietpi_update_overlay_check','DietPi wird geprüft …'):
   t('dietpi_update_overlay_install','DietPi wird aktualisiert …'),
  t('dietpi_update_starting','DietPi-Wartung wird gestartet …'),null,true);
 $('dietpi-update-check').disabled=true;
 $('dietpi-update-install').disabled=true;
 $('dietpi-update-state').textContent=t('dietpi_update_starting','DietPi-Wartung wird gestartet …');
 try{
  await request('/api/admin/system/dietpi/start',{method:'POST',body:JSON.stringify({mode})});
  dietPiLastPoll=0;
  clearTimeout(osPackagePollTimer);osPackagePollTimer=setTimeout(pollOSPackages,250);
 }catch(error){
  dietPiStartingUntil=0;dietPiJobBusy=false;
  setMupiLoading('dietpi',false);
  message(error.message,true);void pollDietPiUpdate(true)
 }
}
$('dietpi-update-check').onclick=()=>startDietPiUpdate('check');
$('dietpi-update-install').onclick=()=>startDietPiUpdate('install');

let osPackagePollTimer=null;
let osPackageWasBusy=false;
let osPackagePendingStart=0;
function osPackageVisible(){return adminUpdatePageVisible()}
function osPackageResult(job,plan,valid){
 const result=$('os-package-result');
 result.hidden=!['ready','completed','failed'].includes(job.state||'');
 if(result.hidden)return;
 result.dataset.state=job.state;
 const title=$('os-package-result-title'),description=$('os-package-result-description');
 if(job.state==='failed'){
  title.textContent=t('os_package_result_failed','Paketaktualisierung fehlgeschlagen');
  description.textContent=job.error||job.step||t('os_package_unknown_failure','APT-Protokoll auf Details prüfen.');
 }else if(job.state==='ready'){
  const std=plan?.upgrade?.count||0,extended=plan?.full_upgrade?.count||0;
  title.textContent=std===0&&extended===0
   ?t('os_package_result_current','Betriebssystem ist aktuell')
   :t('os_package_result_ready','Paketprüfung abgeschlossen');
  description.textContent=std===0&&extended===0
   ?t('os_package_result_no_updates','Für das Betriebssystem sind keine Paketupdates verfügbar.')
   :t('os_package_result_pending','Verfügbar: {standard} Standard-Updates und {extended} erweiterte Updates.')
     .replace('{standard}',std).replace('{extended}',extended);
 }else{
  title.textContent=t('os_package_result_installed','Betriebssystem-Update abgeschlossen');
  description.textContent=t('os_package_result_updated_count','{count} Pakete aktualisiert.').replace('{count}',job.changed||0)
   +' '+(job.reboot_required?t('os_package_reboot_required','Neustart erforderlich.')
          :job.reboot_recommended?t('os_package_reboot_recommended','Neustart empfohlen.')
          :t('os_package_result_finished','Keine weiteren Schritte erforderlich.'));
 }
 if(job.updated_at){
  description.textContent+=' · '+new Date(job.updated_at*1000).toLocaleString()
 }
}
function renderOSPackage(data){
 const job=data.job||{},plan=data.preview||{};
 const busy=job.state==='running';
 const valid=!!data.preview_valid;
 const standard=plan.upgrade||{},full=plan.full_upgrade||{};
 $('os-package-debian').textContent=plan.debian||job.debian||'—';
 if(!$('os-package-dietpi').textContent||$('os-package-dietpi').textContent==='—')$('os-package-dietpi').textContent=plan.dietpi||job.dietpi||'—';
 $('os-package-count').textContent=valid?String(standard.count||0):'—';
 $('os-package-full-count').textContent=valid?String(full.count||0):'—';
 $('os-package-check').disabled=busy||dietPiJobBusy;
 $('os-package-upgrade').disabled=busy||dietPiJobBusy||!valid||!(standard.count>0);
 $('os-package-full-upgrade').disabled=busy||dietPiJobBusy||!valid||!(full.count>0)||!!full.remove_count;
 const progress=$('os-package-progress');
 progress.hidden=!busy;
 if(busy){if(Number.isInteger(job.progress))progress.value=job.progress;else progress.removeAttribute('value')}
 const messages={running:t('os_package_running','Paketverwaltung arbeitet …'),ready:t('os_package_ready','Prüfung abgeschlossen.'),completed:t('os_package_completed','Paketaktualisierung abgeschlossen.'),failed:t('os_package_failed','Paketaktualisierung fehlgeschlagen.')};
 let note=messages[job.state]||t('os_package_initial','Noch keine Paketprüfung durchgeführt.');
 if(job.state==='running'&&job.step)note+=' '+job.step;
 if(!busy&&valid)note+=' '+t('os_package_checked_at','Geprüft:')+' '+new Date(plan.checked_at*1000).toLocaleString();
 $('os-package-state').textContent=note;
 const warning=$('os-package-warning');
 warning.hidden=!(valid&&full.remove_count>0);
 if(!warning.hidden)warning.textContent=t('os_package_removals','Erweitertes Upgrade gesperrt: Es würde Pakete entfernen: ')+(full.remove_packages||[]).join(', ');
 $('os-package-list').textContent=valid?
  t('os_package_standard_list','Standard-Upgrade:')+' '+(standard.packages||[]).join(', ')+'\n'+
  t('os_package_full_list','Erweitertes Upgrade:')+' '+(full.packages||[]).join(', '):'';
 $('os-package-log').textContent=data.log||'';
 osPackageResult(job,plan,valid);
 const active=busy||osPackagePendingStart>Date.now();
 setMupiLoading('os-package',active&&osPackageVisible(),
  job.mode==='check'?t('os_package_overlay_check','Betriebssystem wird geprüft …'):
    t('os_package_overlay_upgrade','Betriebssystem wird aktualisiert …'),
  busy?job.step||'':t('os_package_starting','Paketverwaltung startet …'),
  busy&&Number.isInteger(job.progress)?job.progress:null,true);
 if(!busy&&osPackageWasBusy&&['ready','completed','failed'].includes(job.state)){
  if(job.state==='failed')message(t('os_package_result_failed','Paketaktualisierung fehlgeschlagen'),true);
  else if(job.state==='ready')message(t('os_package_result_ready','Paketprüfung abgeschlossen'));
  else message(t('os_package_result_installed','Betriebssystem-Update abgeschlossen'));
 }
 osPackageWasBusy=busy;
 if(busy)osPackagePendingStart=0;
 return active
}
async function pollOSPackages(){
 if(!osPackageVisible()){
  clearTimeout(osPackagePollTimer);osPackagePollTimer=null;
  setMupiLoading('os-package',false);setMupiLoading('dietpi',false);return
 }
 await pollDietPiUpdate();
 try{
  const data=await request('/api/admin/system/os-packages');
  // systemctl starts a job asynchronously. Keep the overlay up until its new
  // status appears, instead of flashing the last completed check as success.
  if(osPackagePendingStart>Date.now()&&data.job?.state!=='running'){
   clearTimeout(osPackagePollTimer);osPackagePollTimer=setTimeout(pollOSPackages,650);return
  }
  const active=renderOSPackage(data);
  clearTimeout(osPackagePollTimer);
  osPackagePollTimer=setTimeout(pollOSPackages,(active||dietPiJobBusy)?950:6000)
 }catch(error){
  $('os-package-state').textContent=error.message;
  clearTimeout(osPackagePollTimer);
  osPackagePollTimer=setTimeout(pollOSPackages,4000)
 }
}
async function startOSPackage(mode){
 if(dietPiJobBusy){message(t('dietpi_update_busy','DietPi maintenance is running.'),true);return}
 const prompt=mode==='check'?null:mode==='upgrade'
   ?t('os_package_confirm_upgrade','Debian-Pakete aktualisieren? Die Wiedergabe kann beeinträchtigt werden.'):
    t('os_package_confirm_full','Erweitertes Upgrade ausführen? Die Paketliste wurde simuliert; Paketentfernungen sind blockiert.');
 if(prompt&&!window.confirm(prompt))return;
 $('os-package-check').disabled=true;
 $('os-package-upgrade').disabled=true;
 $('os-package-full-upgrade').disabled=true;
 $('os-package-result').hidden=true;
 $('os-package-state').textContent=t('os_package_starting','Paketverwaltung startet …');
 osPackagePendingStart=Date.now()+1500;
 osPackageWasBusy=true;
 setMupiLoading('os-package',osPackageVisible(),
  mode==='check'?t('os_package_overlay_check','Betriebssystem wird geprüft …'):
   t('os_package_overlay_upgrade','Betriebssystem wird aktualisiert …'),
  t('os_package_starting','Paketverwaltung startet …'),null,true);
 try{
  await request('/api/admin/system/os-packages/start',{method:'POST',body:JSON.stringify({mode})});
  clearTimeout(osPackagePollTimer);
  osPackagePollTimer=setTimeout(pollOSPackages,250)
 }catch(error){
  osPackagePendingStart=0;osPackageWasBusy=false;
  setMupiLoading('os-package',false);
  message(error.message,true);void pollOSPackages()
 }
}
$('os-package-check').onclick=()=>startOSPackage('check');
$('os-package-upgrade').onclick=()=>startOSPackage('upgrade');
$('os-package-full-upgrade').onclick=()=>startOSPackage('full-upgrade');

let alphaUpdateRelease=null,alphaUpdatePollTimer=null,alphaUpdateSavedSource='';
const alphaUpdateStageKeys={preparing:'update_stage_preparing',downloading:'update_stage_downloading',verifying:'update_stage_verifying',backing_up:'update_stage_backup',staging:'update_stage_staging',installing:'update_stage_installing',migrating:'update_stage_migrating',restarting:'update_stage_restarting',health_check:'update_stage_health',rollback:'update_stage_rollback',complete:'update_stage_complete',failed:'update_stage_failed'};
function alphaUpdateStageLabel(stage){const key=alphaUpdateStageKeys[stage];return key?t(key,stage):stage||''}
function setAlphaUpdateBusy(busy){$('alpha-update-channel').disabled=busy;$('alpha-update-manifest').disabled=busy;$('alpha-update-save').disabled=busy;$('alpha-update-check').disabled=busy;$('alpha-update-install').disabled=busy||!alphaUpdateRelease;document.querySelectorAll('.release-switch-version').forEach(button=>button.disabled=busy)}
function renderAlphaUpdateStatus(data,syncInputs=true){
 const status=data.status||{},current=data.current_version||status.current_version||'?';
 if(syncInputs){$('alpha-update-channel').value=data.channel||'auto';$('alpha-update-manifest').value=data.manifest_source||'https://releases.mupibox.de/manifest.json'}
 alphaUpdateSavedSource=data.manifest_source||'';
 if($('alpha-manifest-warning'))$('alpha-manifest-warning').hidden=data.official_source!==false;
 $('update-installed-version').textContent=current;
 $('update-channel-display').textContent=data.channel||'auto';
 const showTarget=(status.state==='running'||status.state==='failed')&&status.target_version;
 $('alpha-update-state').textContent=t('alpha_update_current','Installierte Version: {version}').replace('{version}',current)+(showTarget?' · '+t('update_target','Ziel: {version}').replace('{version}',status.target_version):'');
 const detail=$('alpha-update-detail'),progress=$('alpha-update-progress'),running=status.state==='running';
 setAlphaUpdateBusy(running);
 setMupiLoading('update',running&&adminUpdatePageVisible(),
  alphaUpdateStageLabel(status.stage)||t('mupi_loading_updating','MuPiBox wird aktualisiert …'),
  status.target_version||'',Number.isInteger(status.progress)?status.progress:null,true);
 if(running){setQuickUpdateState('running');renderUpdateHero('running',status.target_version||'')}
 else if(status.state==='complete'){clearQuickUpdateDaily();setQuickUpdateState('unknown');renderUpdateHero('complete')}
 else if(status.state==='failed')renderUpdateHero('failed');
 if(running){
  progress.hidden=false;
  if(Number.isInteger(status.progress)){progress.value=status.progress;detail.textContent=alphaUpdateStageLabel(status.stage)+' · '+status.progress+' %'}
  else{progress.removeAttribute('value');detail.textContent=alphaUpdateStageLabel(status.stage)}
 }else if(status.state==='complete'){
  progress.hidden=false;progress.value=100;detail.textContent=t('update_complete','Update abgeschlossen.');alphaUpdateRelease=null;setAlphaUpdateBusy(false);quickUpdateLastCheck=0;loadReleaseHistory()
 }else if(status.state==='failed'){
  progress.hidden=true;detail.textContent=updateFailureText(status);alphaUpdateRelease=null;setAlphaUpdateBusy(false)
 }else{progress.hidden=true;detail.textContent=''}
 // Asynchronous status fetches happen after navigation and must not erase the
 // verified update candidate that the user clicked in Quick Links.
 if(!running&&status.state!=='complete'&&status.state!=='failed'&&quickUpdateAvailable)showQuickUpdateCandidateInSettings();
 return running
}
function scheduleAlphaUpdatePoll(delay=1000){clearTimeout(alphaUpdatePollTimer);alphaUpdatePollTimer=setTimeout(pollAlphaUpdateStatus,delay)}
async function pollAlphaUpdateStatus(){
 try{const data=await request('/api/admin/system/update/status');if(renderAlphaUpdateStatus(data,false))scheduleAlphaUpdatePoll()}
 catch(error){
  const reconnect=t('update_reconnecting','MuPiBox startet Dienste neu – Verbindung wird wiederhergestellt …');
  $('alpha-update-detail').textContent=reconnect;
  if(mupiLoadingTasks.has('update')&&adminUpdatePageVisible())setMupiLoading('update',true,reconnect,'',null,true);
  scheduleAlphaUpdatePoll(1500)
 }
}
async function loadAlphaUpdateStatus(){try{const data=await request('/api/admin/system/update/status');if(renderAlphaUpdateStatus(data,true))scheduleAlphaUpdatePoll()}catch(error){message(error.message,true)}}
// A manifest source other than releases.mupibox.de must be confirmed once
// when it is entered (FINDING-012); an already saved one is not asked again.
function alphaOfficialManifestSource(source){if(!source)return true;try{const url=new URL(source);return url.protocol==='https:'&&url.hostname==='releases.mupibox.de'}catch{return false}}
async function saveAlphaUpdateChannel(){const source=$('alpha-update-manifest').value.trim();const payload={channel:$('alpha-update-channel').value,manifest_source:source};if(!alphaOfficialManifestSource(source)&&source!==alphaUpdateSavedSource){if(!window.confirm(t('alpha_manifest_confirm','Eigene Update-Quelle wirklich verwenden? Updates daraus werden mit vollen Systemrechten installiert und nur geprüft, wenn die Quelle eine gültige Signatur veröffentlicht. Nur vertrauenswürdige Quellen verwenden.')))return;payload.confirm_custom_source=true}try{const data=await request('/api/admin/system/update/channel',{method:'POST',body:JSON.stringify(payload)});alphaUpdateSavedSource=data.manifest_source||'';message(t('alpha_update_saved','Update-Kanal gespeichert.'));$('alpha-update-channel').value=data.channel;$('alpha-update-manifest').value=data.manifest_source||'';$('update-channel-display').textContent=data.channel||'auto';invalidateQuickUpdateCheck();await loadReleaseHistory()}catch(error){message(error.message,true)}}
function showReleaseNotes(target,notes){
 target.replaceChildren();
 const text=(notes||'').trim();
 target.hidden=!text;
 if(!text)return;
 const body=document.createElement('div');
 body.className='release-notes-text';
 body.textContent=text;
 target.append(body)
}
function formatReleaseDate(value){
 if(!value)return '';
 try{return new Date(value).toLocaleDateString(locale==='de'?'de-DE':'en-GB',{year:'numeric',month:'short',day:'2-digit'})}
 catch{return value}
}
function renderReleaseHistory(releases,currentVersion,currentChannel){
 const list=$('release-history-list'),empty=$('release-history-empty');
 list.replaceChildren();
 empty.hidden=releases.length>0;
 releases.forEach(entry=>{
  const details=document.createElement('details');details.className='release-history-item';
  const summary=document.createElement('summary');
  const version=document.createElement('strong');version.textContent=entry.version||'?';
  const channel=document.createElement('span');channel.className='release-channel';channel.textContent=entry.channel||'';
  const date=document.createElement('span');date.className='release-date';date.textContent=formatReleaseDate(entry.published_at);
  summary.append(version,channel,date);
  const installed=entry.version===currentVersion;
  if(installed){const badge=document.createElement('span');badge.className='release-installed';badge.textContent=t('release_installed','Installiert');summary.append(badge);details.open=true}
  const notes=document.createElement('div');notes.className='release-notes-text';notes.textContent=(entry.notes||'').trim()||t('release_notes_missing','Keine Release Notes.');
  details.append(summary,notes);
  if(!installed&&(currentChannel==='auto'||entry.channel===currentChannel)){
   const actions=document.createElement('div');actions.className='toolbar release-version-actions';
   const button=document.createElement('button');button.type='button';button.className='primary release-switch-version';button.textContent=t('release_switch_version','Zu dieser Version wechseln');button.onclick=()=>installReleaseVersion(entry.version);
   actions.append(button);details.append(actions)
  }
  list.append(details)
 })
}
async function loadReleaseHistory(){
 try{
  const data=await request('/api/admin/system/update/history');
  renderReleaseHistory(data.history?.releases||[],data.current_version||'',data.channel||'auto')
 }catch(error){
  $('release-history-list').replaceChildren();
  $('release-history-empty').hidden=false;
  $('release-history-empty').textContent=t('release_history_error','Versionsverlauf konnte nicht geladen werden: {error}').replace('{error}',error.message)
 }
}
async function checkAlphaUpdate(){
 $('alpha-update-install').disabled=true;alphaUpdateRelease=null;showReleaseNotes($('alpha-update-notes'),'');
 renderUpdateHero('checking');$('alpha-update-detail').textContent='';
 try{
  const data=await request('/api/admin/system/update/check',{method:'POST'});
  setQuickUpdateCandidate(data.update_available&&data.release?.version?data.release:null);
  quickUpdateLastCheck=Date.now();
  const manualRelease=data.update_available&&data.release?.version?data.release:null;
  const manualState=manualRelease?'available':'current';
  setQuickUpdateState(manualState);
  storeQuickUpdateDaily(manualState,classicInstalledVersion||'',manualRelease?.version||'');
  if(data.update_available&&data.release){
   alphaUpdateRelease=data.release;$('alpha-update-install').disabled=false;
   renderUpdateHero('available',data.release.version);
   $('alpha-update-detail').textContent=t('alpha_update_available','Verfügbar: {version}').replace('{version}',data.release.version);
   showReleaseNotes($('alpha-update-notes'),data.release.notes)
  }else{renderUpdateHero('current');$('alpha-update-detail').textContent=t('alpha_update_none','Kein neueres Update verfügbar.')}
 }catch(error){setQuickUpdateState('error');renderUpdateHero('failed');$('alpha-update-detail').textContent=error.message;message(error.message,true)}
}
async function installReleaseVersion(version){
 if(!version)return;
 if(!window.confirm(t('release_switch_confirm','Wirklich zu Version {version} wechseln? Vor der Aktivierung wird automatisch ein Konfigurationsbackup erstellt.').replace('{version}',version)))return;
 try{
  await request('/api/admin/system/update/install',{method:'POST',body:JSON.stringify({version})});
  alphaUpdateRelease=null;setQuickUpdateCandidate(null);setAlphaUpdateBusy(true);
  $('alpha-update-detail').textContent=t('update_switch_started','Versionswechsel zu {version} wurde gestartet.').replace('{version}',version);
  scheduleAlphaUpdatePoll(500)
 }catch(error){setAlphaUpdateBusy(false);message(error.message,true)}
}
async function installAlphaUpdate(){
 if(!alphaUpdateRelease)return;
 if(!window.confirm(t('update_confirm','Die Box startet ihre Dienste während des Versionswechsels neu. Fortfahren?')))return;
 setMupiLoading('update',adminUpdatePageVisible(),t('mupi_loading_updating','MuPiBox wird aktualisiert …'),alphaUpdateRelease.version,null,true);
 try{
  await request('/api/admin/system/update/install',{method:'POST',body:JSON.stringify({version:alphaUpdateRelease.version})});
  setAlphaUpdateBusy(true);setQuickUpdateCandidate(null);
  $('alpha-update-detail').textContent=t('update_started','Update wurde gestartet.');
  scheduleAlphaUpdatePoll(500)
 }catch(error){setMupiLoading('update',false);setAlphaUpdateBusy(false);message(error.message,true)}
}

async function bootstrap(){await setLocale('en');try{authState=await request('/api/admin/auth');if(authState.setup_required){await setLocale(browserAdminLanguage());showSetup();return}if(authState.protected&&!authState.authenticated){showLogin();return}await loadAdminExpertMode();showAdmin();await load();restoreAdminRoute();document.dispatchEvent(new Event('mupibox-admin-ready'))}catch(error){setMupiLoading('bootstrap',false);$('state').textContent=t('error','Fehler');message(error.message,true)}}

field('player_seek_buttons').addEventListener('change',syncPlayerSeekButtonsUI);
field('player_visualizer_style').addEventListener('change',syncPlayerVisualizerUI);
field('karaoke_enabled').addEventListener('change',syncKaraokeUI);
['button_sound_id','start_sound_id','shutdown_sound_id','battery_warning_sound_id'].forEach(name=>field(name)?.addEventListener('change',updateSystemSoundLicense));
$('preview-button-sound').onclick=()=>previewSystemSound('button_sound_id');
$('preview-start-sound').onclick=()=>previewSystemSound('start_sound_id');
$('preview-shutdown-sound').onclick=()=>previewSystemSound('shutdown_sound_id');
$('preview-battery-sound').onclick=()=>previewSystemSound('battery_warning_sound_id');
$('restore-start-sound').onclick=()=>restoreSystemSoundDefault('start_sound_id','startup_soft_retro');
$('restore-shutdown-sound').onclick=()=>restoreSystemSoundDefault('shutdown_sound_id','shutdown_mupibox_chime');
$('restore-battery-sound').onclick=()=>restoreSystemSoundDefault('battery_warning_sound_id','battery_low_oyster');
$('system-sound-upload')?.addEventListener('click',uploadCustomSystemSound);
$('system-sound-custom-delete')?.addEventListener('click',deleteCustomSystemSound);
$('battery-sound-upload')?.addEventListener('click',uploadBatterySystemSound);
$('battery-sound-custom-delete')?.addEventListener('click',deleteBatterySystemSound);
document.querySelectorAll('[data-player-visualizer-choice]').forEach(choice=>choice.addEventListener('click',()=>{field('player_visualizer_style').value=choice.dataset.playerVisualizerChoice;syncPlayerVisualizerUI()}));
$('save-samba').onclick=()=>queueSettingsMutation(saveSamba);
$('scan-bluetooth').onclick=scanBluetooth;
// RFID and Bluetooth switches take effect immediately, but only persist their
// own setting. Unrelated unsaved fields elsewhere in the admin UI are untouched.
field('rfid_enabled').addEventListener('change',()=>persistSettingsScope('rfid-enabled',null,true));
$('bluetooth-pair-first').addEventListener('change',saveBluetoothPair);
$('bluetooth-pair-second').addEventListener('change',saveBluetoothPair);
field('bluetooth_enabled').addEventListener('change',()=>persistSettingsScope('bluetooth',null,true));
// Changes here are safe to apply immediately; authentication, provider URLs
// and hardware/system settings still use their existing explicit save flow.
[
 ['gallery_enabled',['services','gallery','enabled'],'gallery-autosave-status'],
 ['gallery_slideshow_interval_seconds',['services','gallery','slideshow_interval_seconds'],'gallery-autosave-status'],
 ['gallery_slideshow_fade_tenths',['services','gallery','slideshow_fade_tenths'],'gallery-autosave-status'],
 ['gallery_slideshow_include_subdirs',['services','gallery','slideshow_include_subdirs'],'gallery-autosave-status'],
 ['gallery_slideshow_shuffle',['services','gallery','slideshow_shuffle'],'gallery-autosave-status'],
 ['gallery_slideshow_motion',['services','gallery','slideshow_motion'],'gallery-autosave-status'],
 ['gallery_portrait_zoom',['services','gallery','portrait_zoom'],'gallery-autosave-status'],
 ['screensaver_style',['display','screensaver_style'],'screensaver-autosave-status'],
 ['screensaver_gallery_album',['display','screensaver_gallery_album'],'screensaver-autosave-status'],
 ['screensaver_color_mode',['display','screensaver_color_mode'],'screensaver-autosave-status'],
 ['screensaver_background',['display','screensaver_background'],'screensaver-autosave-status'],
 ['screensaver_color',['display','screensaver_color'],'screensaver-autosave-status'],
 ['screensaver_pixel_size',['display','screensaver_pixel_size'],'screensaver-autosave-status'],
 ['screensaver_length',['display','screensaver_length'],'screensaver-autosave-status'],
 ['screensaver_speed_ms',['display','screensaver_speed_ms'],'screensaver-autosave-status'],
 ['screensaver_turbo_enabled',['display','screensaver_turbo_enabled'],'screensaver-autosave-status'],
 ['screensaver_turbo_chance',['display','screensaver_turbo_chance'],'screensaver-autosave-status']
].forEach(item=>bindImmediateSettingsField(...item));
// Every explicit configuration button saves exactly its own block.
document.querySelectorAll('.scoped-settings-save').forEach(button=>button.addEventListener('click',()=>persistSettingsScope(button.dataset.settingsScope,button,false)));
$('gallery-immich-save-key').addEventListener('click',saveGalleryImmichKey);
$('gallery-immich-delete-key').addEventListener('click',deleteGalleryImmichKey);
$('gallery-immich-test').addEventListener('click',testGalleryImmich);
$('gallery-local-open').addEventListener('click',openGalleryLocalBrowser);
$('gallery-local-close').addEventListener('click',()=>{$('gallery-local-browser').hidden=true});
$('gallery-local-root').addEventListener('change',()=>void saveGalleryLocalPath('',$('gallery-local-root').checked));
$('gallery-nas-browser-close').addEventListener('click',()=>{$('gallery-nas-browser').hidden=true;galleryNASBrowseID=''});
$('gallery-nas-root').addEventListener('change',()=>{if(galleryNASBrowseID)void saveGalleryNASPath(galleryNASBrowseID,'',$('gallery-nas-root').checked)});
$('gallery-immich-list').addEventListener('click',loadGalleryImmichAlbums);

setVisibleInterval(()=>{if(authState.authenticated&&!$('admin-quick-panel').hidden)void refreshQuickDiagnostics()},10000);
setVisibleInterval(()=>{const hardware=document.querySelector('[data-admin-view="hardware"]');if(hardware&&!hardware.hidden)void loadFanStatus()},5000);
// The form remains only a semantic wrapper. Pressing Enter must never trigger
// a hidden/global save now that every persistent block has an explicit action.
$('settings-form').addEventListener('submit',event=>event.preventDefault());
$('add-media-global').onclick=()=>openAddMediaWizard();
$('add-category').onclick=()=>{const language=activeContentLanguage();idCounter++;const category={id:'category-'+Date.now()+'-'+idCounter,labels:{[language]:t('new_category','Neue Kategorie')},rows:[],sort_mode:'alpha_asc'};navigation.categories.push(category);expandedCategories.add(category);renderNavigation()};
$('save-navigation').onclick=()=>{void saveNavigationPending()};
initNavigationAutosave();
// Credentials are ephemeral, never placed in URLs or browser storage.
let absImportPage=0,absImportTotal=0,absImportRunning=false,absImportPoll=null;
function absImportCredentials(){return {server_url:$('abs-import-url').value.trim(),token:$('abs-import-token').value,allow_private_http:$('abs-import-http').checked}}
function absImportSelection(){return Array.from($('abs-import-book').selectedOptions,o=>o.value)}
function absImportControls(){const library=$('abs-import-library').value,books=absImportSelection(),ready=!!$('abs-import-token').value&&!!$('abs-import-url').value;$('abs-import-check').disabled=absImportRunning||!ready;$('abs-import-books').disabled=absImportRunning||!ready||!library;$('abs-import-start').disabled=absImportRunning||!ready||!library||!books.length||books.length>8;$('abs-import-prev').disabled=absImportRunning||!ready||absImportPage<=0;$('abs-import-next').disabled=absImportRunning||!ready||(absImportPage+1)*50>=absImportTotal;$('abs-import-cancel').disabled=!absImportRunning}
function absImportMessage(text){$('abs-import-info').textContent=text}
function absImportClearBooks(){absImportPage=0;absImportTotal=0;$('abs-import-book').replaceChildren();absImportControls()}
function absImportClearCredentials(){$('abs-import-token').value='';$('abs-import-library').replaceChildren();absImportClearBooks()}
function absImportOptions(select,items){select.replaceChildren();for(const item of items||[]){const o=document.createElement('option');o.value=item.id;o.textContent=item.title||item.name||item.id;select.append(o)}}
async function absImportCheck(page=null){
 try{
  const c=absImportCredentials(),query=page===null?c:{...c,library_id:$('abs-import-library').value,page};
  const data=await request('/api/admin/audiobookshelf/check',{method:'POST',body:JSON.stringify(query)});
  const select=$('abs-import-library'),old=select.value;absImportOptions(select,data.libraries);
  if([...select.options].some(o=>o.value===old))select.value=old;
  if(page===null){absImportClearBooks();absImportMessage(t('abs_import_checked','Connection verified')+' · '+data.libraries.length+' '+t('abs_import_libraries','libraries'))}
  else {absImportPage=page;absImportTotal=data.page.total;absImportOptions($('abs-import-book'),data.page.books);absImportMessage(t('abs_import_checked','Connection verified')+' · '+absImportTotal+' '+t('abs_import_count','books'))}
 }catch(e){absImportClearBooks();absImportMessage(t('abs_import_error'))}finally{absImportControls()}
}
async function absImportRefresh(){
 clearTimeout(absImportPoll);
 if(!$('abs-import-panel').open||$('library-browser-view').hidden)return;
 try{
  const st=await request('/api/admin/audiobookshelf/import');absImportRunning=st.state==='running';
  const summary=st.books ? ' · '+t('abs_import_completed','Imported')+' '+st.imported+' / '+st.books+' · '+t('abs_import_skipped','Skipped')+' '+st.skipped : '';
  if(absImportRunning){absImportMessage(t('abs_import_book','Audiobook')+' '+st.book+' / '+st.books+' · '+t('cd_import_progress','Importing track')+' '+st.track+' / '+st.total+summary);absImportPoll=setTimeout(absImportRefresh,2000)}
  else if(st.state==='done')absImportMessage(t('cd_import_done','Import saved')+summary+(st.message?' · '+t('cd_tags_refresh_needed'):''));
  else if(st.state==='failed'||st.state==='cancelled')absImportMessage(t(st.state==='cancelled'?'cd_tags_cancelled':st.error_code==='batch_limit'?'abs_import_batch_limit':st.error_code==='provider'?'abs_import_error':'cd_tags_import_failed')+summary);
 }catch(e){absImportMessage(t('abs_import_error'))}finally{absImportControls()}
}
$('abs-import-panel').addEventListener('toggle',()=>{if($('abs-import-panel').open)void absImportRefresh();else{clearTimeout(absImportPoll);absImportClearCredentials()}});
for(const id of ['abs-import-url','abs-import-token','abs-import-http'])$(id).addEventListener('input',()=>{$('abs-import-library').replaceChildren();absImportClearBooks()});
$('abs-import-library').onchange=absImportClearBooks;$('abs-import-book').onchange=absImportControls;
$('abs-import-check').onclick=()=>void absImportCheck();
$('abs-import-books').onclick=()=>void absImportCheck(0);
$('abs-import-prev').onclick=()=>void absImportCheck(absImportPage-1);
$('abs-import-next').onclick=()=>void absImportCheck(absImportPage+1);
$('abs-import-start').onclick=async()=>{const books=absImportSelection();if(!books.length||books.length>8||!window.confirm(t('abs_import_confirm','Import selected audiobooks for offline use?')+' ('+books.length+')'))return;try{$('abs-import-start').disabled=true;await request('/api/admin/audiobookshelf/import',{method:'POST',body:JSON.stringify({...absImportCredentials(),library_id:$('abs-import-library').value,book_ids:books,confirm:true})});absImportClearCredentials();await absImportRefresh()}catch(e){absImportMessage(t('abs_import_error'));absImportControls()}};
$('abs-import-cancel').onclick=async()=>{try{await request('/api/admin/audiobookshelf/import/cancel',{method:'POST'});await absImportRefresh()}catch(e){absImportMessage(t('abs_import_error'))}};
absImportControls();
// Host-native CD import is deliberately outside the child app sandbox.
let cdImportDisc=null,cdImportPoll=null,cdImportAvailable=false,cdImportRunning=false,cdImportLookupBusy=false,cdImportGeneration=0;
function cdTagsReset(){cdImportGeneration++;cdImportDisc=null;cdImportLookupBusy=false;$('cd-import-confirm').checked=false;$('cd-import-metadata').hidden=true;$('cd-tags-tracks').replaceChildren();$('cd-tags-status').textContent='';}
function cdTagsBuild(d){
 $('cd-tags-album').value='';$('cd-tags-artist').value='';$('cd-tags-year').value='';$('cd-tags-genre').value='';$('cd-tags-disc').value='1';
 const body=$('cd-tags-tracks');body.replaceChildren();
 for(const track of d.trackList||[]){
  const tr=document.createElement('tr'),n=document.createElement('td');n.textContent=String(track.number);tr.append(n);
  for(const key of ['cd_tags_track_title','cd_tags_track_artist']){const td=document.createElement('td'),inp=document.createElement('input');inp.maxLength=128;inp.setAttribute('aria-label',t(key)+' '+track.number);inp.placeholder=key==='cd_tags_track_title'?t('cd_tags_track_title')+' '+String(track.number).padStart(2,'0'):t('cd_tags_album_artist');td.append(inp);tr.append(td);}
  body.append(tr);
 }
 $('cd-import-metadata').hidden=!d.audioOnly;
}
function cdTagsUpdateLanguage(){
 const body=$('cd-tags-tracks');if(!body)return;
 [...body.rows].forEach((row,i)=>{for(const [col,key] of [[1,'cd_tags_track_title'],[2,'cd_tags_track_artist']]){const inp=row.cells[col]?.firstChild;if(!inp)continue;inp.setAttribute('aria-label',t(key)+' '+(i+1));inp.placeholder=col===1?t(key)+' '+String(i+1).padStart(2,'0'):t('cd_tags_album_artist')}})
}
function cdTagsRead(){
 const val=id=>$(id).value.trim();
 return {album:val('cd-tags-album'),albumArtist:val('cd-tags-artist'),year:val('cd-tags-year'),genre:val('cd-tags-genre'),discNumber:Number(val('cd-tags-disc')||1),tracks:[...$('cd-tags-tracks').rows].map((row,i)=>({title:row.cells[1].firstChild.value.trim()||t('cd_tags_track_title')+' '+String(i+1).padStart(2,'0'),artist:row.cells[2].firstChild.value.trim()}))};
}
function cdTagsApply(data){
 const set=(id,value)=>{if(value)$(id).value=String(value).slice(0,128)};
 set('cd-tags-album',data.title);set('cd-tags-artist',data.artist);set('cd-tags-year',data.year);set('cd-tags-disc',data.discNumber);
 [...$('cd-tags-tracks').rows].forEach((row,i)=>{if(data.trackTitles?.[i])row.cells[1].firstChild.value=data.trackTitles[i].slice(0,128);if(data.trackArtists?.[i])row.cells[2].firstChild.value=data.trackArtists[i].slice(0,128)});
}
async function cdTagsLookup(){
 if(!cdImportDisc?.audioOnly||cdImportLookupBusy||cdImportRunning)return;
 const generation=cdImportGeneration,d=cdImportDisc;cdImportLookupBusy=true;cdImportControls();$('cd-tags-status').textContent=t('cd_tags_searching');
 try{
  const result=await request('/api/admin/cd-import/metadata',{method:'POST',body:JSON.stringify({device:d.device,discId:d.discId})});
  if(generation!==cdImportGeneration)return;
  cdTagsApply(result);$('cd-tags-status').textContent=t('cd_tags_found');
 }catch(e){if(generation===cdImportGeneration)$('cd-tags-status').textContent=t('cd_tags_not_found');}
 finally{if(generation===cdImportGeneration){cdImportLookupBusy=false;cdImportControls()}}
}
$('cd-import-lookup').onclick=()=>void cdTagsLookup();
function cdImportControls(){const confirmed=$('cd-import-confirm').checked;$('cd-import-start').disabled=!cdImportAvailable||cdImportRunning||cdImportLookupBusy||!cdImportDisc?.audioOnly||!confirmed;$('cd-import-cancel').disabled=!cdImportRunning;$('cd-import-disc').disabled=cdImportRunning||!$('cd-import-drive').value;$('cd-import-drive').disabled=cdImportRunning;$('cd-import-lookup').disabled=cdImportRunning||cdImportLookupBusy||!cdImportDisc?.audioOnly;for(const input of $('cd-import-metadata').querySelectorAll('input'))input.disabled=cdImportLookupBusy||cdImportRunning;}
function cdImportMessage(text){$('cd-import-info').textContent=text;}
async function cdImportRefresh(){
 clearTimeout(cdImportPoll);
 if(!$('cd-import-panel').open||$('library-browser-view').hidden)return;
 try{
  const result=await request('/api/admin/cd-import');cdImportAvailable=result.available;
  const formats=$('cd-import-format'),chosen=formats.value;formats.replaceChildren(...(result.formats||['wav']).map(f=>new Option({wav:'WAV',mp3:'MP3',aac:'AAC (M4A)',flac:'FLAC',alac:'ALAC (M4A)'}[f],f)));formats.value=(result.formats||[]).includes(chosen)?chosen:'wav';
  const st=result.status||{};cdImportRunning=st.state==='running';
  if(!cdImportRunning){const select=$('cd-import-drive'),old=select.value;select.replaceChildren();for(const d of result.drives||[]){const o=document.createElement('option');o.value=d.id;o.textContent=d.name+' ('+d.id+')';select.append(o)}if([...select.options].some(o=>o.value===old))select.value=old;if(cdImportDisc?.device!==select.value){cdTagsReset();}}
  if(!cdImportAvailable)cdImportMessage(t('cd_import_missing','cdparanoia is not installed.'));
  else if(cdImportRunning)cdImportMessage(t('cd_import_progress','Importing track')+' '+st.track+' / '+st.total);
  else if(st.state==='done'){cdImportMessage(t('cd_import_done','Import saved')+': '+st.folder+(st.message?' · '+t('cd_tags_refresh_needed'):''));}
  else if(st.state==='failed'||st.state==='cancelled')cdImportMessage(t(st.state==='cancelled'?'cd_tags_cancelled':'cd_tags_import_failed'));
  cdImportControls();
  if(cdImportRunning)cdImportPoll=setTimeout(cdImportRefresh,2000);
 }catch(e){cdImportAvailable=false;cdImportRunning=false;cdImportControls();cdImportMessage(t('cd_import_request_error'));}
}
$('cd-import-panel').addEventListener('toggle',()=>{if($('cd-import-panel').open)void cdImportRefresh();else clearTimeout(cdImportPoll)});
$('cd-import-scan').onclick=()=>{cdTagsReset();void cdImportRefresh()};
$('cd-import-drive').onchange=()=>{cdTagsReset();cdImportControls()};
$('cd-import-confirm').onchange=cdImportControls;
$('cd-import-disc').onclick=async()=>{cdTagsReset();cdImportControls();const generation=cdImportGeneration;try{const d=await request('/api/admin/cd-import/disc?device='+encodeURIComponent($('cd-import-drive').value));if(generation!==cdImportGeneration)return;cdImportDisc=d;cdTagsBuild(d);cdImportMessage(d.audioOnly?d.tracks+' '+t('cd_import_tracks'):t('cd_import_not_audio'));if(d.audioOnly&&$('cd-import-auto-lookup').checked)void cdTagsLookup();}catch(e){if(generation===cdImportGeneration)cdImportMessage(t('cd_tags_disc_error'));}cdImportControls()};
$('cd-import-start').onclick=async()=>{if(!cdImportDisc||!$('cd-import-confirm').checked||cdImportLookupBusy)return;try{const tags=cdTagsRead();if(!Number.isInteger(tags.discNumber)||tags.discNumber<1||tags.discNumber>99||(tags.year&&!/^[1-9][0-9]{3}$/.test(tags.year))){cdImportMessage(t('cd_tags_invalid'));return;}$('cd-import-start').disabled=true;await request('/api/admin/cd-import/start',{method:'POST',body:JSON.stringify({device:cdImportDisc.device,discId:cdImportDisc.discId,confirm:'UNPROTECTED_PRIVATE_COPY',tags,format:$('cd-import-format').value})});cdTagsReset();await cdImportRefresh()}catch(e){cdImportMessage(t('cd_tags_start_error'));cdImportControls()}};
$('cd-import-cancel').onclick=async()=>{try{await request('/api/admin/cd-import/cancel',{method:'POST'});await cdImportRefresh()}catch(e){cdImportMessage(t('cd_import_request_error'))}};
$('rescan-library').onclick=async()=>{try{const result=await request('/api/admin/library/rescan',{method:'POST'});localDirectories=result.directories||[];renderNavigation();message(t('library_rescanned','Medienordner neu eingelesen.'))}catch(error){message(error.message,true)}};
$('restart-ui').onclick=async()=>{try{await request('/api/admin/ui/restart',{method:'POST'});message(t('ui_restarting','Touch-Oberfläche wird neu gestartet.'))}catch(error){message(error.message,true)}};
$('restore-backup').onclick=restoreBackup;
$('alpha-update-save').onclick=saveAlphaUpdateChannel;
$('alpha-update-check').onclick=checkAlphaUpdate;
$('alpha-update-install').onclick=installAlphaUpdate;
$('refresh-system').onclick=refreshSystem;
$('refresh-ha-discovery').onclick=loadHomeAssistantDiscoveryStatus;
$('ha-v1-pair-enable').onclick=async()=>{
 try{
  const result=await request('/api/ha/v1/pair/enable',{method:'POST'});
  const fingerprint=String(result.spki_sha256||'');
  if(!/^[a-f0-9]{64}$/i.test(fingerprint))throw new Error('Die Box hat keinen gültigen TLS-Fingerprint zurückgegeben.');
  $('ha-v1-fingerprint').textContent=fingerprint.match(/.{1,8}/g).join(' ');
  $('ha-v1-trust-panel').hidden=false;
  message('Kopplung 60 Sekunden freigegeben. Fingerprint hier prüfen; der PIN-Code erscheint später auf der Box.');
 }catch(error){message(error.message,true)}
};
$('ha-v1-copy-fingerprint').onclick=async()=>{
 const fingerprint=$('ha-v1-fingerprint').textContent.replace(/\s+/g,'');
 if(!/^[a-f0-9]{64}$/i.test(fingerprint)){message('Kein gültiger Fingerprint vorhanden.',true);return}
 // HTTP admin pages are not secure contexts, so navigator.clipboard may not exist.
 // Fall back to a temporary, selected textarea for the browser's copy command.
 let copied=false;
 if(navigator.clipboard?.writeText&&window.isSecureContext){
  try{await navigator.clipboard.writeText(fingerprint);copied=true}catch(error){}
 }
 if(!copied){
  const input=document.createElement('textarea');
  input.value=fingerprint;
  input.setAttribute('readonly','');
  input.style.cssText='position:fixed;left:0;top:0;opacity:0;pointer-events:none';
  document.body.appendChild(input);
  input.focus();input.select();input.setSelectionRange(0,input.value.length);
  try{copied=document.execCommand('copy')}catch(error){}
  input.remove();
 }
 if(copied){message('Fingerprint kopiert.');return}
 const element=$('ha-v1-fingerprint');
 const range=document.createRange();range.selectNodeContents(element);
 const selection=window.getSelection();selection.removeAllRanges();selection.addRange(range);
 message('Automatisches Kopieren vom Browser blockiert. Fingerprint ist markiert: bitte Strg+C drücken.',true);
};
$('screenshot-refresh').onclick=captureScreenshot;
$('screenshot-live').addEventListener('change',event=>setScreenshotLive(event.target.checked));
$('remote-display-enable').onclick=()=>setRemoteDisplay(true);
$('remote-display-disable').onclick=()=>setRemoteDisplay(false);
$('remote-display-fullscreen').onclick=()=>$('remote-display-shell').requestFullscreen?.();
if(typeof ResizeObserver!=='undefined')new ResizeObserver(fitRemoteDisplayFrame).observe($('remote-display-shell'));
document.addEventListener('fullscreenchange',fitRemoteDisplayFrame);
$('remote-display-image').addEventListener('pointerdown',remotePointerDown);
$('remote-display-image').addEventListener('pointermove',remotePointerMove);
$('remote-display-image').addEventListener('pointerup',event=>remotePointerEnd(event,'up'));
$('remote-display-image').addEventListener('pointercancel',event=>remotePointerEnd(event,'cancel'));
$('remote-display-image').addEventListener('contextmenu',event=>event.preventDefault());
$('screencast-start').onclick=()=>setScreenCast(true);
$('screencast-stop').onclick=()=>setScreenCast(false);
$('reboot-box').onclick=()=>powerAction('reboot');
$('shutdown-box').onclick=()=>powerAction('poweroff');
$('login-form').addEventListener('submit',login);
$('setup-form').addEventListener('submit',setupPassword);
$('save-password').onclick=savePassword;
$('app-pairing-create').onclick=createAppPairingCode;
$('disable-password').onclick=disablePassword;
$('save-system-password').onclick=saveSystemPassword;
$('logout').onclick=logout;
const ttsLanguageNames={'de-DE':'Deutsch','en-GB':'English (UK)','en-US':'English (US)','fr-FR':'Français','es-ES':'Español','es-MX':'Español (México)','it-IT':'Italiano','nl-NL':'Nederlands','sv-SE':'Svenska','da-DK':'Dansk','nb-NO':'Norsk (Bokmål)','fi-FI':'Suomi','pl-PL':'Polski','cs-CZ':'Čeština','pt-PT':'Português','ru-RU':'Русский','uk-UA':'Українська','tr-TR':'Türkçe','el-GR':'Ελληνικά','hu-HU':'Magyar','ro-RO':'Română','sk-SK':'Slovenčina','ca-ES':'Català','ar-SA':'العربية','zh-CN':'中文','hi-IN':'हिन्दी','ja-JP':'日本語'};
let ttsVoices=[],ttsOnlineVoices=[],ttsOnlineProviders=[],ttsConfig=null,ttsStatus=null,ttsPollTimer=null;
const ttsQualityRank={'chirp3-hd':0,studio:0,neural2:0,wavenet:1,neural:1,high:1,standard:2,medium:2,classic:3,low:4};
function ttsLanguageLabel(code){return (ttsLanguageNames[code]||code)+' · '+code}
function formatBytes(n){if(!n)return '0 B';const units=['B','KB','MB','GB'];let i=0,v=n;while(v>=1024&&i<units.length-1){v/=1024;i++}return v.toFixed(v<10&&i>0?1:0)+' '+units[i]}
function ttsMode(){return $('tts2-mode')?.value||'local'}
function ttsProvider(){return ttsMode()==='online'?($('tts2-online-provider')?.value||'azure'):'piper'}
function ttsVoicePool(){return ttsMode()==='online'?ttsOnlineVoices:ttsVoices}
function ttsVoiceSort(a,b){
 const recommended=Number(!!b.recommended)-Number(!!a.recommended);if(recommended)return recommended;
 const experimental=Number(!!a.experimental)-Number(!!b.experimental);if(experimental)return experimental;
 const quality=(ttsQualityRank[a.quality]??9)-(ttsQualityRank[b.quality]??9);if(quality)return quality;
 return String(a.display_name||a.voice_family||'').localeCompare(String(b.display_name||b.voice_family||''),undefined,{sensitivity:'base'})
}
async function loadTTSVoices(){try{const data=await request('/api/admin/tts/voices');ttsVoices=(data.voices||[]).sort(ttsVoiceSort)}catch(error){ttsVoices=[]}}
async function loadTTSOnlineProviders(){try{const data=await request('/api/admin/tts/online/providers');ttsOnlineProviders=data.providers||[]}catch(error){ttsOnlineProviders=[]}}
function ttsOnlineProviderInfo(id=ttsProvider()){return ttsOnlineProviders.find(p=>p.id===id)}
function renderTTSOnlineProviderSettings(){
 const provider=ttsProvider();
 $('tts-online-azure-settings').hidden=provider!=='azure';
 $('tts-online-google-translate-settings').hidden=provider!=='google-translate';
 $('tts-online-google-cloud-settings').hidden=provider!=='google-cloud';
 renderTTSOnlineStatus()
}
function renderTTSOnlineStatus(){
 const el=$('tts2-online-status'),provider=ttsOnlineProviderInfo();
 if(!provider){el.textContent=t('tts_online_status_unknown','Online-Status konnte nicht geladen werden.');return}
 if(provider.id==='azure'){
  const region=$('tts2-online-region').value.trim()||provider.region||'—';
  el.textContent=provider.configured?t('tts_online_azure_status_ready','Azure-Zugang gespeichert · Region: {region}').replace('{region}',region):t('tts_online_azure_status_missing','Noch kein Azure-Speech-Schlüssel gespeichert.');return
 }
 if(provider.id==='google-translate'){
  el.textContent=t('tts_google_translate_status_ready','Ohne Anmeldung nutzbar · experimentell / Best Effort.');return
 }
 el.textContent=provider.configured?t('tts_google_cloud_status_ready','Google Cloud verbunden · Projekt: {project}').replace('{project}',provider.project_id||'—'):t('tts_google_cloud_status_missing','Noch kein Google-Cloud-Service-Account importiert.')
}
async function loadTTSOnlineVoices(silent=false){
 const provider=ttsProvider(),info=ttsOnlineProviderInfo(provider),button=$('tts2-online-refresh');
 if(provider==='azure'&&!($('tts2-online-region').value.trim())){if(!silent)message(t('tts_online_region_required','Bitte zuerst eine Azure-Region angeben.'),true);ttsOnlineVoices=[];return false}
 if(provider!=='google-translate'&&!info?.configured){if(!silent)message(provider==='google-cloud'?t('tts_google_cloud_status_missing','Noch kein Google-Cloud-Service-Account importiert.'):t('tts_online_azure_status_missing','Noch kein Azure-Speech-Schlüssel gespeichert.'),true);ttsOnlineVoices=[];return false}
 button.disabled=true;
 try{
  let url='/api/admin/tts/online/voices?provider='+encodeURIComponent(provider);
  if(provider==='azure')url+='&region='+encodeURIComponent($('tts2-online-region').value.trim());
  const data=await request(url);ttsOnlineVoices=(data.voices||[]).sort(ttsVoiceSort);return true
 }catch(error){ttsOnlineVoices=[];if(!silent)message(error.message,true);return false}
 finally{button.disabled=false}
}
function ttsUsableVoice(v){return !!(v&&v.installed&&v.available)}
function ttsLanguagesAvailable(pool=ttsVoicePool()){return [...new Set(pool.filter(ttsUsableVoice).map(v=>v.language))].sort((a,b)=>ttsLanguageLabel(a).localeCompare(ttsLanguageLabel(b)))}
function ttsVoicesFor(language,family){return ttsVoicePool().filter(v=>v.language===language&&v.voice_family===family&&ttsUsableVoice(v)).sort(ttsVoiceSort)}
function ttsFamiliesFor(language){
 const voices=ttsVoicePool().filter(v=>v.language===language&&ttsUsableVoice(v)).sort(ttsVoiceSort),seen=new Set(),out=[];
 voices.forEach(v=>{if(!seen.has(v.voice_family)){seen.add(v.voice_family);out.push(v.voice_family)}});
 return out
}
function ttsFamilyDisplayName(language,family){
 const v=ttsVoicesFor(language,family)[0];if(!v)return family;
 const name=(v.display_name||family).replace(/\s*\([^)]*\)\s*$/,'');
 return ttsMode()==='online'&&v.gender?name+' · '+v.gender:name
}
function renderTTSLanguageSelect(selected){const select=$('tts2-language'),codes=ttsLanguagesAvailable();select.replaceChildren(...codes.map(c=>new Option(ttsLanguageLabel(c),c)));if(codes.includes(selected))select.value=selected;else if(codes.length)select.value=codes[0]}
function renderTTSVoiceSelect(language,selectedFamily){const select=$('tts2-voice'),families=ttsFamiliesFor(language);select.replaceChildren(...families.map(f=>new Option(ttsFamilyDisplayName(language,f),f)));$('tts2-no-voice').hidden=families.length>0;select.disabled=families.length===0;if(families.includes(selectedFamily))select.value=selectedFamily;else if(families.length)select.value=families[0]}
function renderTTSQualitySelect(language,family,selectedQuality){const select=$('tts2-quality'),qualities=[...new Set(ttsVoicesFor(language,family).map(v=>v.quality))].sort((a,b)=>(ttsQualityRank[a]??9)-(ttsQualityRank[b]??9));select.replaceChildren(...qualities.map(q=>new Option(q,q)));select.disabled=qualities.length===0;if(qualities.includes(selectedQuality))select.value=selectedQuality;else if(qualities.length)select.value=qualities[0];updateTTSVoiceControls()}
function ttsSelectedVoice(){const language=$('tts2-language').value,family=$('tts2-voice').value,quality=$('tts2-quality').value;return ttsVoicePool().find(v=>v.language===language&&v.voice_family===family&&v.quality===quality&&ttsUsableVoice(v))}
function ttsSelectedVoiceID(){return ttsSelectedVoice()?.id||''}
function syncTTSLocalCatalogVisibility(){
 const catalog=$('tts-local-catalog'),section=$('tts-view');if(!catalog)return;
 catalog.hidden=ttsMode()!=='local'||section?.dataset.activeSubview!=='voices'
}
function syncTTSVoiceNavigationVisibility(){
 const section=$('tts-view');if(!section)return;
 const local=ttsMode()==='local';
 const tab=section.querySelector('.admin-subnav button[data-subview="voices"]');if(tab)tab.hidden=!local;
 const card=section.querySelector('[data-overview-for="tts"] .admin-overview-card[data-subview="voices"]');if(card)card.hidden=!local;
 syncTTSLocalCatalogVisibility();
 if(!section.hidden)renderAdminGroupNav('tts',section.dataset.activeSubview||'overview');
 if(!local&&section.dataset.activeSubview==='voices'){
  history.replaceState(null,'','#tts/config');
  renderAdminSubview('tts','config');
  updateMobileNav('tts','config')
  renderAdminGroupNav('tts','config')
 }
}
function renderTTSMode(){
 const online=ttsMode()==='online',section=$('tts-view');
 if(section)section.dataset.ttsMode=online?'online':'local';
 $('tts-online-settings').hidden=!online;$('tts-local-cpu-row').hidden=online;syncTTSVoiceNavigationVisibility();
 $('tts2-mode-hint').textContent=online
  ?t('tts_mode_online_hint','Online-TTS nutzt einen externen Dienst. MuPiBox cached erzeugte Sprache lokal, damit gleiche Texte nicht erneut übertragen werden.')
  :t('tts_mode_local_hint','Piper erzeugt Sprache vollständig lokal und funktioniert auch ohne Internet.');
 renderTTSOnlineProviderSettings()
}
function rerenderTTSSelectors(selectedLanguage='',selectedVoiceID='',selectedQuality=''){
 const pool=ttsVoicePool(),selectedVoice=pool.find(v=>v.id===selectedVoiceID&&ttsUsableVoice(v));
 const language=selectedVoice?.language||selectedLanguage||ttsLanguagesAvailable()[0]||'';
 renderTTSLanguageSelect(language);
 const currentLanguage=$('tts2-language').value;
 renderTTSVoiceSelect(currentLanguage,selectedVoice?.voice_family);
 renderTTSQualitySelect(currentLanguage,$('tts2-voice').value,selectedVoice?.quality||selectedQuality)
}
function renderTTSCatalogLanguageSelect(selected){
 const select=$('tts-catalog-language');if(!select)return;
 const codes=[...new Set(ttsVoices.map(v=>v.language))].sort((a,b)=>ttsLanguageLabel(a).localeCompare(ttsLanguageLabel(b)));
 select.replaceChildren(...codes.map(c=>new Option(ttsLanguageLabel(c),c)));
 if(codes.includes(selected))select.value=selected;else if(codes.length)select.value=codes[0]
}
function ttsCatalogVoiceName(v){return (v.display_name||v.voice_family||v.id).replace(/\s*\([^)]*\)\s*$/,'')}
function renderTTSVoiceCatalog(){
 const root=$('tts2-voice-catalog');if(!root)return;
 const language=$('tts-catalog-language')?.value||'';
 const voices=ttsVoices.filter(v=>v.language===language).sort(ttsVoiceSort);
 root.replaceChildren();
 if(!voices.length){const empty=document.createElement('p');empty.className='hint';empty.textContent=t('tts_catalog_empty','Für diese Sprache sind noch keine Stimmen im Katalog.');root.append(empty);return}
 voices.forEach(v=>{
  const active=!!(ttsConfig&&ttsConfig.voice_id===v.id);
  const card=document.createElement('div');card.className='tts-voice-card'+(active?' active':'');
  const head=document.createElement('div');head.className='tts-voice-card-head';
  const title=document.createElement('strong');title.textContent=ttsCatalogVoiceName(v);
  const quality=document.createElement('span');quality.className='tts-voice-badge';quality.textContent=v.quality||'—';head.append(title,quality);
  const badges=document.createElement('div');badges.className='tts-voice-badges';
  const addBadge=(label,activeBadge=false)=>{const badge=document.createElement('span');badge.className='tts-voice-badge'+(activeBadge?' active':'');badge.textContent=label;badges.append(badge)};
  if(active)addBadge(t('tts_voice_active','Aktiv'),true);
  if(v.recommended)addBadge(t('tts_voice_recommended','Empfohlen'),true);
  if(v.experimental)addBadge(t('tts_voice_experimental','Experimentell'));
  if(v.installed)addBadge(t('tts_voice_installed','Installiert'));
  addBadge(v.tier==='mandatory'?t('tts_voice_default','Standard'):t('tts_voice_optional','Optional'));
  if(v.shared_model)addBadge(t('tts_voice_shared_model','Geteiltes Modell'));
  const meta=document.createElement('div');meta.className='tts-voice-card-meta';const bits=[];
  if(v.model_size_bytes)bits.push(formatBytes(v.model_size_bytes));if(v.license)bits.push(v.license);meta.textContent=bits.join(' · ');
  if(v.source_url){const source=document.createElement('a');source.href=v.source_url;source.target='_blank';source.rel='noopener noreferrer';source.textContent=t('tts_voice_source','Quelle');source.className='tts-voice-source';if(meta.textContent)meta.append(document.createTextNode(' · '));meta.append(source)}
  const actions=document.createElement('div');actions.className='toolbar';
  const preview=document.createElement('button');preview.type='button';preview.textContent=t('tts_voice_preview','▶ Anhören');preview.disabled=!v.preview_available;preview.onclick=()=>previewCatalogVoice(v,preview);actions.append(preview);
  if(!v.installed){const install=document.createElement('button');install.type='button';install.className='primary';install.textContent=t('tts_voice_install','Installieren');install.onclick=()=>installCatalogVoice(v,install);actions.append(install)}
  else if(v.removable){const remove=document.createElement('button');remove.type='button';remove.className='danger';remove.textContent=v.shared_model?t('tts_voice_remove_model','Modell entfernen'):t('tts_voice_remove','Entfernen');remove.onclick=()=>removeCatalogVoice(v,remove);actions.append(remove)}
  card.append(head,badges,meta);
  if(v.note){const note=document.createElement('p');note.className=v.experimental?'warning-inline':'hint';note.textContent=v.experimental?t('tts_voice_experimental_hint','Mehrsprecher-Modell: Die Verständlichkeit kann je nach Sprecher deutlich schwanken.'):v.note;card.append(note)}
  card.append(actions);root.append(card)
 })
}
async function previewCatalogVoice(v,button){
 button.disabled=true;
 try{await request('/api/admin/tts/voices/'+encodeURIComponent(v.id)+'/preview',{method:'POST'});message(t('tts_voice_preview_playing','Hörprobe wird abgespielt.'))}
 catch(error){message(error.message,true)}finally{button.disabled=!v.preview_available}
}
async function installCatalogVoice(v,button){
 button.disabled=true;button.textContent=t('tts_voice_installing','Wird installiert…');message(t('tts_voice_download_started','Stimme wird heruntergeladen. Das kann je nach Verbindung etwas dauern.'));
 try{await request('/api/admin/tts/voices/'+encodeURIComponent(v.id)+'/install',{method:'POST'});await loadTTSVoices();fillTTSConfig(ttsConfig);renderTTSVoiceCatalog();message(t('tts_voice_installed_done','Stimme wurde installiert und kann jetzt ausgewählt werden.'))}
 catch(error){message(error.message,true);button.disabled=false;button.textContent=t('tts_voice_install','Installieren')}
}
async function removeCatalogVoice(v,button){
 if(!window.confirm(v.shared_model?t('tts_voice_remove_model_confirm','Dieses gemeinsame Sprachmodell wird gelöscht. Dadurch werden alle darauf basierenden Stimmen entfernt. Fortfahren?'):t('tts_voice_remove_confirm','Diese optionale Stimme wird von der Box gelöscht. Fortfahren?')))return;
 button.disabled=true;
 try{await request('/api/admin/tts/voices/'+encodeURIComponent(v.id),{method:'DELETE'});await loadTTSVoices();fillTTSConfig(ttsConfig);renderTTSVoiceCatalog();message(t('tts_voice_removed_done','Stimme wurde entfernt.'))}
 catch(error){message(error.message,true);button.disabled=false}
}
async function saveAzureTTSProvider(){
 const button=$('tts2-azure-save'),region=$('tts2-online-region').value.trim(),key=$('tts2-online-key').value.trim();
 if(!region){message(t('tts_online_region_required','Bitte zuerst eine Azure-Region angeben.'),true);return}
 const body={region};if(key)body.api_key=key;button.disabled=true;
 try{
  const result=await request('/api/admin/tts/online/azure',{method:'PUT',body:JSON.stringify(body)});
  $('tts2-online-key').value='';await loadTTSOnlineProviders();renderTTSOnlineProviderSettings();
  if(result.configured&&ttsProvider()==='azure'){await loadTTSOnlineVoices();rerenderTTSSelectors($('tts2-language').value,ttsConfig?.provider==='azure'?ttsConfig.voice_id:'',ttsConfig?.quality||'')}
  message(t('tts_online_azure_saved','Azure-Zugang gespeichert und Stimmen geladen.'))
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
async function saveGoogleCloudTTSProvider(){
 const button=$('tts2-google-cloud-save'),file=$('tts2-google-cloud-file').files?.[0];
 if(!file){message(t('tts_google_cloud_file_required','Bitte zuerst die Service-Account-JSON-Datei auswählen.'),true);return}
 if(file.size>65536){message(t('tts_google_cloud_file_too_large','Die Service-Account-Datei ist ungewöhnlich groß und wurde nicht übernommen.'),true);return}
 button.disabled=true;
 try{
  const raw=await file.text();
  const result=await request('/api/admin/tts/online/google-cloud',{method:'PUT',body:JSON.stringify({service_account_json:raw})});
  $('tts2-google-cloud-file').value='';await loadTTSOnlineProviders();renderTTSOnlineProviderSettings();
  if(result.configured&&ttsProvider()==='google-cloud'){await loadTTSOnlineVoices();rerenderTTSSelectors($('tts2-language').value,ttsConfig?.provider==='google-cloud'?ttsConfig.voice_id:'',ttsConfig?.quality||'')}
  message(t('tts_google_cloud_saved','Google-Cloud-Zugang gespeichert und Stimmen geladen.'))
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
async function removeGoogleCloudTTSProvider(){
 if(!window.confirm(t('tts_google_cloud_remove_confirm','Gespeicherten Google-Cloud-Zugang wirklich entfernen? Bereits lokal gecachte Sprachdateien bleiben erhalten.')))return;
 const button=$('tts2-google-cloud-remove');button.disabled=true;
 try{
  await request('/api/admin/tts/online/google-cloud',{method:'DELETE'});
  ttsOnlineVoices=[];await loadTTSOnlineProviders();renderTTSOnlineProviderSettings();
  if(ttsProvider()==='google-cloud')rerenderTTSSelectors();
  message(t('tts_google_cloud_removed','Google-Cloud-Zugang wurde entfernt.'))
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
async function refreshTTSOnlineVoices(){
 if(await loadTTSOnlineVoices()){
  const provider=ttsProvider();
  rerenderTTSSelectors($('tts2-language').value,ttsConfig?.provider===provider?ttsConfig.voice_id:'',ttsConfig?.quality||'');
  message(t('tts_online_loaded','Online-Stimmen wurden aktualisiert.'))
 }
}
function updateTTSVoiceControls(){const test=$('tts2-test');if(!test)return;const hasVoice=!!ttsSelectedVoiceID(),engineReady=!ttsStatus||ttsStatus.available!==false;test.disabled=!hasVoice||!engineReady}
function fillTTSConfig(cfg){
 ttsConfig=cfg;$('tts2-enabled').checked=!!cfg.enabled;$('tts2-cpu').value=cfg.background_cpu_percent||30;$('tts2-prerender').checked=!!cfg.pre_rendering_enabled;
 const online=['azure','google-translate','google-cloud'].includes(cfg.provider);$('tts2-mode').value=online?'online':'local';
 if(online)$('tts2-online-provider').value=cfg.provider;
 const azure=ttsOnlineProviderInfo('azure'),region=cfg.provider_region||azure?.region||'';$('tts2-online-region').value=region;
 renderTTSMode();rerenderTTSSelectors(cfg.language||'',cfg.voice_id||'',cfg.quality||'');updateTTSVoiceControls()
}
function priorityRow(label,value){const div=document.createElement('div');const l=document.createElement('span');l.textContent=label;const v=document.createElement('strong');v.textContent=value;div.append(l,v);return div}
function renderTTSStatus(){
 if(!ttsStatus)return;$('tts-unavailable').hidden=ttsStatus.available!==false;
 const gen=ttsStatus.building_generation||ttsStatus.active_generation,bar=$('tts2-progress-bar');
 if(!ttsStatus.enabled){$('tts2-status-line').textContent=t('tts_status_disabled','Text-to-Speech ist deaktiviert.');bar.style.width='0%'}
 else if(ttsStatus.background_paused){$('tts2-status-line').textContent=t('tts_status_paused','Pre-Rendering gestoppt; Sprachausgabe bleibt aktiv.');bar.style.width=(gen?.progress_percent??0)+'%'}
 else if(!gen){$('tts2-status-line').textContent=t('tts_status_idle','Sprach-Cache ist vollständig.');bar.style.width='100%'}
 else if(ttsStatus.building_generation){$('tts2-status-line').textContent=t('tts_status_building','Neuer TTS-Cache wird vorbereitet')+' — '+ttsLanguageLabel(gen.language);bar.style.width=gen.progress_percent+'%'}
 else{$('tts2-status-line').textContent=t('tts_status_active','Hintergrundverarbeitung läuft');bar.style.width='100%'}
 $('tts2-counts').replaceChildren(statusItem(t('tts_created','Erstellt'),String(gen?.completed??0)),statusItem(t('tts_pending','Ausstehend'),String((gen?.pending_high||0)+(gen?.pending_normal||0)+(gen?.pending_low||0))),statusItem(t('tts_failed','Fehler'),String(gen?.failed??0)));
 $('tts2-priorities').replaceChildren(priorityRow(t('tts_priority_high','HIGH'),String(gen?.pending_high??0)),priorityRow(t('tts_priority_normal','NORMAL'),String(gen?.pending_normal??0)),priorityRow(t('tts_priority_low','LOW'),String(gen?.pending_low??0)));
 const voice=ttsStatus.voice,voiceText=voice?[voice.display_name,voice.quality,voice.license].filter(Boolean).join(' · '):'—';
 const stats=[statusItem(t('tts_active_voice','Aktive Stimme'),voiceText),statusItem(t('tts_engine_label','Engine'),ttsStatus.engine||'—'),statusItem(t('tts_cache_files','Dateien'),String(ttsStatus.cache_entries||0)),statusItem(t('tts_cache_size','Cache-Größe'),formatBytes(ttsStatus.cache_size_bytes||0))];
 if(ttsStatus.engine==='piper')stats.push(statusItem(t('tts_cpu_limit_label','CPU-Limit'),(ttsStatus.cpu_limit_percent||0)+' %'));
 stats.push(statusItem(t('tts_worker_running','Worker'),ttsStatus.worker_running?t('tts_worker_running','Hintergrund-Worker aktiv'):t('tts_worker_stopped','Hintergrund-Worker gestoppt')));$('tts2-cache-stats').replaceChildren(...stats);
 $('tts2-last-error').hidden=!ttsStatus.last_error;$('tts2-last-error').textContent=ttsStatus.last_error?(t('tts_last_error','Letzter Fehler')+': '+ttsStatus.last_error):'';
 $('tts2-stop-rendering').disabled=!ttsStatus.enabled||!ttsStatus.available||ttsStatus.background_paused;
 updateTTSVoiceControls();$('tts2-diagnostics').replaceChildren(statusItem(t('tts_generation_id','Generation'),gen?String(gen.id):'—'),statusItem(t('tts_generation_status','Status'),gen?gen.status:'—'))
}
function ttsPollingInterval(){return ttsStatus&&ttsStatus.building_generation?2000:8000}
async function loadTTSStatus(){try{ttsStatus=await request('/api/admin/tts/status');renderTTSStatus()}catch(error){}}
function scheduleTTSPoll(){clearTimeout(ttsPollTimer);ttsPollTimer=setTimeout(async()=>{await loadTTSStatus();scheduleTTSPoll()},ttsPollingInterval())}
function stopTTSPoll(){clearTimeout(ttsPollTimer);ttsPollTimer=null}
async function enterTTSView(){
 try{
  await Promise.all([loadTTSVoices(),loadTTSOnlineProviders()]);
  if(!ttsConfig)ttsConfig=await request('/api/admin/tts/config');
  const azure=ttsOnlineProviderInfo('azure'),region=ttsConfig.provider_region||azure?.region||'';$('tts2-online-region').value=region;
  fillTTSConfig(ttsConfig);
  if(ttsMode()==='online'){
   const info=ttsOnlineProviderInfo(ttsProvider());
   if(ttsProvider()==='google-translate'||info?.configured)await loadTTSOnlineVoices(true);
   rerenderTTSSelectors(ttsConfig.language||'',ttsConfig.voice_id||'',ttsConfig.quality||'')
  }
  renderTTSCatalogLanguageSelect(ttsConfig.provider==='piper'?ttsConfig.language:ttsVoices[0]?.language||'');renderTTSVoiceCatalog();await loadTTSStatus()
 }catch(error){message(error.message,true)}
 scheduleTTSPoll()
}
function leaveTTSView(){stopTTSPoll()}
async function saveTTSConfig(){
 const enabled=$('tts2-enabled').checked,provider=ttsProvider(),language=$('tts2-language').value,voiceID=ttsSelectedVoiceID(),region=provider==='azure'?$('tts2-online-region').value.trim():'';
 if(enabled&&(!language||!voiceID)){message(t('tts_no_voice_for_language','Für diese Sprache ist noch keine Stimme verfügbar.'),true);return}
 const info=ttsOnlineProviderInfo(provider);
 if(enabled&&provider==='azure'&&!info?.configured){message(t('tts_online_azure_status_missing','Noch kein Azure-Speech-Schlüssel gespeichert.'),true);return}
 if(enabled&&provider==='google-cloud'&&!info?.configured){message(t('tts_google_cloud_status_missing','Noch kein Google-Cloud-Service-Account importiert.'),true);return}
 const selectionChanged=enabled&&ttsConfig&&(ttsConfig.language!==language||ttsConfig.voice_id!==voiceID||ttsConfig.provider!==provider||(ttsConfig.provider_region||'')!==region),firstTimeEnable=enabled&&(!ttsConfig||!ttsConfig.enabled);
 if((selectionChanged||firstTimeEnable)&&!window.confirm(t('tts_change_confirm_title','TTS-Auswahl ändern?')+'\n\n'+t('tts_change_confirm_text','Die vorhandenen Sprachdateien werden im Hintergrund neu erstellt.')))return;
 const body={enabled,provider,provider_region:region,language,voice_id:voiceID,quality:$('tts2-quality').value,background_cpu_percent:Number($('tts2-cpu').value)||30,pre_rendering_enabled:$('tts2-prerender').checked};
 const button=$('tts2-save');button.disabled=true;
 try{const result=await request('/api/admin/tts/config',{method:'PUT',body:JSON.stringify(body)});ttsConfig=result.settings;ttsStatus=result.status;if(settings)settings.tts={...(settings.tts||{}),...result.settings};syncMobileDashboardSettings();fillTTSConfig(ttsConfig);renderTTSStatus();renderTTSVoiceCatalog();message(t('tts_config_saved','TTS-Konfiguration gespeichert.'))}
 catch(error){message(error.message,true)}finally{button.disabled=false}
}
async function testTTSVoice(){
 const text=$('tts2-test-text').value.trim();if(!text)return;const voiceID=ttsSelectedVoiceID();
 if(!voiceID){message(t('tts_no_voice_for_language','Für diese Sprache ist noch keine Stimme verfügbar.'),true);updateTTSVoiceControls();return}
 const button=$('tts2-test');button.disabled=true;
 try{await request('/api/admin/tts/test',{method:'POST',body:JSON.stringify({text,voice_id:voiceID,language:$('tts2-language').value})});message(t('tts_test_playing','Testwiedergabe gestartet.'))}
 catch(error){message(error.message,true)}finally{updateTTSVoiceControls()}
}
async function fillMissingTTS(){const button=$('tts2-fill-missing');button.disabled=true;try{await request('/api/admin/tts/cache/fill-missing',{method:'POST'});message(t('tts_fill_missing_done','Fehlende Sprachdateien werden im Hintergrund erzeugt.'));await loadTTSStatus()}catch(error){message(error.message,true)}finally{button.disabled=false}}
async function rebuildTTSCache(){if(!window.confirm(t('tts_rebuild_confirm','Der TTS-Cache wird für die aktuelle Sprache/Stimme neu aufgebaut. Fortfahren?')))return;const button=$('tts2-rebuild');button.disabled=true;try{await request('/api/admin/tts/cache/rebuild',{method:'POST'});message(t('tts_rebuild_done','Cache-Neuaufbau gestartet.'));await loadTTSStatus()}catch(error){message(error.message,true)}finally{button.disabled=false}}
async function stopTTSRendering(){
 if(!window.confirm(t('tts_stop_confirm','Pre-Rendering jetzt stoppen? Ausstehende Hintergrundaufträge werden verworfen, bereits erstellte Sprachdateien und die normale Sprachausgabe bleiben erhalten.')))return;
 const button=$('tts2-stop-rendering');button.disabled=true;
 try{
  const result=await request('/api/admin/tts/cache/stop',{method:'POST'});
  ttsConfig=result.settings;ttsStatus=result.status;
  $('tts2-prerender').checked=false;
  renderTTSStatus();message(t('tts_stop_done','Pre-Rendering gestoppt. Ein Neustart ist nicht erforderlich.'));
 }catch(error){message(error.message,true)}finally{button.disabled=!!ttsStatus?.background_paused}
}
async function cleanupTTSCache(){const button=$('tts2-cleanup');button.disabled=true;try{await request('/api/admin/tts/cache/cleanup',{method:'POST'});message(t('tts_cleanup_done','Bereinigung ausgeführt.'))}catch(error){message(error.message,true)}finally{button.disabled=false}}
$('tts2-mode').addEventListener('change',async()=>{
 const previousLanguage=$('tts2-language').value;
 // Recommended default when the user deliberately changes mode: local Piper
 // pre-renders for responsiveness; online providers start conservative to
 // avoid background requests/quota until the user explicitly enables them.
 $('tts2-prerender').checked=ttsMode()==='local';
 renderTTSMode();ttsOnlineVoices=[];
 if(ttsMode()==='online')await loadTTSOnlineVoices(true);
 rerenderTTSSelectors(previousLanguage,ttsMode()==='online'&&ttsConfig?.provider===ttsProvider()?ttsConfig.voice_id:'',ttsConfig?.quality||'')
});
$('tts2-online-provider').addEventListener('change',async()=>{
 const previousLanguage=$('tts2-language').value;ttsOnlineVoices=[];renderTTSOnlineProviderSettings();
 await loadTTSOnlineVoices(true);rerenderTTSSelectors(previousLanguage,ttsConfig?.provider===ttsProvider()?ttsConfig.voice_id:'',ttsConfig?.quality||'')
});
$('tts2-language').addEventListener('change',()=>{renderTTSVoiceSelect($('tts2-language').value);renderTTSQualitySelect($('tts2-language').value,$('tts2-voice').value);updateTTSVoiceControls()});
$('tts2-voice').addEventListener('change',()=>{renderTTSQualitySelect($('tts2-language').value,$('tts2-voice').value);updateTTSVoiceControls()});
$('tts-catalog-language').addEventListener('change',renderTTSVoiceCatalog);
$('tts2-online-region').addEventListener('change',()=>{if(ttsProvider()==='azure'){ttsOnlineVoices=[];rerenderTTSSelectors()}});
$('tts2-azure-save').onclick=saveAzureTTSProvider;
$('tts2-google-cloud-save').onclick=saveGoogleCloudTTSProvider;
$('tts2-google-cloud-remove').onclick=removeGoogleCloudTTSProvider;
$('tts2-online-refresh').onclick=refreshTTSOnlineVoices;
$('tts2-save').onclick=()=>queueSettingsMutation(saveTTSConfig);
$('tts2-test').onclick=testTTSVoice;
$('tts2-fill-missing').onclick=fillMissingTTS;
$('tts2-rebuild').onclick=rebuildTTSCache;
$('tts2-stop-rendering').onclick=stopTTSRendering;
$('tts2-cleanup').onclick=cleanupTTSCache;

let audioStatus=null;
function onboardAudioItems(status){
 return status.onboard_audio_off?[statusItem(t('onboard_audio_off_title','Eingebauter 3,5-mm-Ausgang'),
  t('onboard_audio_off','Abgeschaltet. DietPi schaltet ihn ab, sobald eine andere Soundkarte gewählt ist.'))]:[];
}
function renderAudioStatus(){
 if(!audioStatus)return;
 $('audio-status').replaceChildren(
  statusItem(t('audio_aplay','aplay'),audioStatus.aplay_installed?t('installed','installiert'):t('not_installed','nicht installiert')),
  statusItem(t('audio_mpv','mpv'),audioStatus.mpv_installed?t('installed','installiert'):t('not_installed','nicht installiert')),
  statusItem(t('audio_mupihat_detected','MuPiHAT-Audio erkannt'),audioStatus.mupihat_detected?t('yes','Ja'):t('no','Nein')),
  ...(audioStatus.adafruit_stereo_configured?[statusItem(t('audio_adafruit_detected','Adafruit Stereo erkannt'),
   audioStatus.adafruit_stereo_detected?t('yes','Ja'):t('no','Nein'))]:[]),
  ...onboardAudioItems(audioStatus)
 );
 $('audio-knisterschutz-mode').value=settings?.audio?.knisterschutz_mode||'off';
 $('audio-knisterschutz-battery').checked=!settings?.audio?.knisterschutz_allow_battery;
 const detector=audioStatus.headphone_detector||{};
 const detectorPin=settings?.buttons?.headphone_detect;
 if(detectorPin?.pin&&!detectorPin.disabled){
  const state=detector.known?t(detector.inserted?'headphone_detector_inserted':'headphone_detector_removed',detector.inserted?'Eingesteckt':'Entfernt'):t('headphone_detector_unknown','Unbekannt');
  $('audio-status').append(statusItem(t('headphone_detector_title','Kopfhörer-Steckererkennung'),detector.error?state+' – '+detector.error:state));
 }
 const cards=audioStatus.cards||[];
 const pipeWireDevices=audioStatus.pipewire_devices||[];
 const sinks=(audioStatus.pipewire_sinks||[]).filter(sink=>sink.name&&sink.name!=='mupibox_audio_bus');
 const localOutput=!settings?.output?.target_id||['local','local-headphones'].includes(settings.output.target_id);
 const attempts=Number(audioStatus.audio_recovery_attempts||0);
 const limit=Number(audioStatus.audio_recovery_limit||2);
 let recovery=t('audio_diag_recovery_not_needed','Nicht erforderlich');
 if(cards.length&&!sinks.length){
  if(!localOutput)recovery=t('audio_diag_recovery_nonlocal','Nicht aktiv (externe Ausgabe ausgewählt)');
  else if(attempts>=limit)recovery=t('audio_diag_recovery_failed','Erfolglos nach {attempts} von {limit} Versuchen').replace('{attempts}',attempts).replace('{limit}',limit);
  else if(attempts>0)recovery=t('audio_diag_recovery_progress','Versuch {attempts} von {limit}').replace('{attempts}',attempts).replace('{limit}',limit);
  else recovery=t('audio_diag_recovery_waiting','Noch kein Wiederherstellungsversuch')
 }
 $('audio-sink-status').replaceChildren(
  statusItem(t('audio_diag_cards','ALSA-Wiedergabekarten'),cards.map(card=>card.name||card.id).join(', ')||t('audio_diag_none','Keine erkannt')),
  statusItem(t('audio_diag_devices','PipeWire-Geräte'),pipeWireDevices.map(device=>device.description||device.name).join(', ')||t('audio_diag_none','Keine erkannt')),
  statusItem(t('audio_diag_sinks','Audio-Ausgabesenken'),sinks.map(sink=>sink.description||sink.name).join(', ')||t('audio_diag_unavailable','Nicht verfügbar')),
  statusItem(t('audio_diag_recovery','Automatische Wiederherstellung'),recovery)
 );
 $('audio-reboot-notice').hidden=!audioStatus.reboot_required;
 const systemSelect=$('audio-system-soundcard');const systemCurrent=audioStatus.system_sound_card||'none';
 systemSelect.replaceChildren();
 const groups={
  mupihat:{label:t('audio_group_mupihat','MuPiHAT'),items:[]},
  adafruit:{label:t('audio_group_adafruit','Adafruit I²S'),items:[]},
  onboard:{label:t('audio_group_onboard','Raspberry Pi Onboard'),items:[]},
  detected:{label:t('audio_group_detected','Automatisch erkannt'),items:[]},
  external:{label:t('audio_group_external','Weitere Soundkarten'),items:[]},
  off:{label:t('audio_group_off','Audio deaktivieren'),items:[]}
 };
 (audioStatus.sound_cards||[]).forEach(card=>{
  if(card.id==='mupihat-max98357a')groups.mupihat.items.push(card);
  else if(card.id==='adafruit-stereo-max98357a')groups.adafruit.items.push(card);
  else if(card.id==='none')groups.off.items.push(card);
  else if(card.auto_detected)groups.detected.items.push(card);
  else if(card.id.startsWith('rpi-bcm2835-'))groups.onboard.items.push(card);
  else groups.external.items.push(card)
 });
 ['mupihat','adafruit','onboard','detected','external','off'].forEach(key=>{
  const group=groups[key];if(!group.items.length)return;
  const optgroup=document.createElement('optgroup');optgroup.label=group.label;
  group.items.forEach(card=>{const label=card.id==='none'?t('audio_disabled','Audio deaktiviert'):card.name;optgroup.append(new Option(label,card.id))});
  systemSelect.append(optgroup)
 });
 if([...systemSelect.options].some(option=>option.value===systemCurrent))systemSelect.value=systemCurrent;
 else{systemSelect.append(new Option(systemCurrent,systemCurrent));systemSelect.value=systemCurrent}
 const select=$('audio-device');const current=audioStatus.configured_device||'';
 select.replaceChildren(new Option(t('audio_device_auto','Automatisch (mpv-Standard)'),''));
 (audioStatus.mpv_devices||[]).forEach(device=>select.append(new Option(device.name+' — '+device.id,device.id)));
 if([...select.options].some(option=>option.value===current))select.value=current;
 else if(current){select.append(new Option(current,current));select.value=current}
 const headphoneConfig=$('audio-headphones-config');
 const output=settings?.output||{};
 const candidates=audioStatus.headphone_candidates||[];
 const saved=String(output.headphones_sink||'');
 const enabled=!!output.headphones_enabled;
 headphoneConfig.hidden=candidates.length===0&&!enabled;
 $('headphones-enabled').checked=enabled;
 $('headphones-max-volume').value=Number(output.headphones_max_volume||30);
 const sinkSelect=$('headphones-sink');
 sinkSelect.replaceChildren();
 candidates.forEach(item=>sinkSelect.append(new Option(item.description||item.alsa_card_id||item.name,item.name)));
 const savedAvailable=candidates.some(item=>item.name===saved);
 if(saved&&!savedAvailable)sinkSelect.append(new Option(t('headphones_missing_device','Nicht verfügbar: ')+saved,saved));
 if(saved)sinkSelect.value=saved;
 const missing=enabled&&!savedAvailable;
 $('headphones-warning').hidden=!missing;
 sinkSelect.disabled=!$('headphones-enabled').checked||candidates.length===0;
 $('headphones-max-volume').disabled=!$('headphones-enabled').checked;
 $('headphones-enabled').disabled=!enabled&&candidates.length===0;
 updateHeadphoneVolumeWarning();
 updateHeadphoneButtonVisibility();
 const recommendation=$('audio-device-recommendation');
 if(audioStatus.recommended_device&&audioStatus.recommended_device!==current){
  recommendation.hidden=false;recommendation.dataset.device=audioStatus.recommended_device;
  recommendation.querySelector('span').textContent=t('audio_device_recommended','Empfohlen für gleichzeitige Ansagen/Musik:')+' '+audioStatus.recommended_device
 }else recommendation.hidden=true
}
let mupihatTimer=null;
function stopMuPiHATPolling(){if(mupihatTimer){clearInterval(mupihatTimer);mupihatTimer=null}}
function chargerStateLabel(state){const key='charger_state_'+String(state||'unknown');const fallback=String(state||'—');return t(key,fallback)}
function chargerRecoveryLabel(reason){const key='mupihat_recovery_'+String(reason||'unknown');return t(key,String(reason||t('yes','Ja')))}
function renderMuPiHATStatus(status){
 if(!status)return;
 renderInputLimitStatus(status);
 if(status.enabled===false){
  $('mupihat-status').replaceChildren(statusItem(t('mupihat_enabled','MuPiHAT aktiviert'),t('no','Nein')));
  $('mupihat-diagnostics-grid').replaceChildren();
  return
 }
 if(!status.hardware_available){
  $('mupihat-status').replaceChildren(statusItem(t('mupihat_reachable','MuPiHAT erreichbar'),t('no','Nein')),statusItem(t('mupihat_error','Fehler'),status.error||t('unknown','Unbekannt')));
  $('mupihat-diagnostics-grid').replaceChildren();
  return
 }
 const percent=status.battery_percent!==null&&status.battery_percent!==undefined?status.battery_percent+' %':t('unknown','Unbekannt');
 $('mupihat-status').replaceChildren(
  statusItem(t('mupihat_reachable','MuPiHAT erreichbar'),t('yes','Ja')),
  statusItem(t('battery_percent','Akkustand'),status.battery_present?percent:t('mupihat_no_battery','Kein Akku erkannt')),
  statusItem(t('mupihat_charging','Lädt'),status.charging?t('yes','Ja'):t('no','Nein')),
  statusItem(t('mupihat_external_power','Externe Versorgung'),status.external_power?t('yes','Ja'):t('no','Nein')),
  statusItem(t('mupihat_battery_voltage','Akkuspannung'),status.battery_voltage_mv?(status.battery_voltage_mv/1000).toFixed(2)+' V':'—'),
  statusItem(t('mupihat_battery_current','Lade-/Entladestrom'),status.battery_current_ma!==undefined?status.battery_current_ma+' mA':'—'),
  statusItem(t('mupihat_charger_state','Ladezustand'),chargerStateLabel(status.charger_state))
 );
 $('mupihat-diagnostics-grid').replaceChildren(
  statusItem(t('mupihat_ocv','Ruhespannung (geschätzt)'),status.battery_ocv_mv?(status.battery_ocv_mv/1000).toFixed(2)+' V'+(status.battery_percent_raw!==undefined?' · '+t('mupihat_raw_percent','ohne Ausgleich')+' '+status.battery_percent_raw+' %':''):'—'),
  statusItem(t('mupihat_discharge_sensing','Entladestrom-Messung (EN_IBAT)'),status.battery_discharge_sensing?t('yes','Ja'):t('mupihat_discharge_sensing_off','Aus – Akkustand ohne Lastausgleich')),
  statusItem(t('mupihat_resistance','Innenwiderstand Akku'),status.battery_resistance_mohm?status.battery_resistance_mohm+' mΩ '+(status.battery_resistance_learned?t('mupihat_resistance_learned','(gemessen)'):t('mupihat_resistance_default','(Standardwert, wird beim Ein-/Ausstecken gemessen)')):'—'),
  statusItem(t('mupihat_input_voltage','Eingangsspannung'),status.input_voltage_mv?(status.input_voltage_mv/1000).toFixed(2)+' V':'—'),
  statusItem(t('mupihat_input_current','Eingangsstrom'),status.input_current_ma!==undefined?status.input_current_ma+' mA':'—'),
  statusItem(t('mupihat_temperature','Temperatur'),status.temperature_c!==null&&status.temperature_c!==undefined?status.temperature_c.toFixed(1)+' °C':'—'),
  statusItem(t('mupihat_cell_count','Zellenzahl'),status.cell_count?status.cell_count+'S':'—'),
  statusItem(t('mupihat_adc_enabled','ADC aktiv'),status.adc_enabled?t('yes','Ja'):t('no','Nein')),
  statusItem(t('mupihat_vreg','Ladeschlussspannung (VREG)'),status.charge_voltage_limit_mv?(status.charge_voltage_limit_mv/1000).toFixed(2)+' V':'—'),
  statusItem(t('mupihat_vsysmin','Mindest-Systemspannung (VSYSMIN)'),status.minimal_system_voltage_mv?(status.minimal_system_voltage_mv/1000).toFixed(2)+' V':'—'),
  statusItem(t('mupihat_ichg','Ladestromlimit (ICHG)'),status.charge_current_limit_ma!==undefined?status.charge_current_limit_ma+' mA':'—'),
  statusItem(t('mupihat_iindpm','Eingangsstromlimit (IINDPM)'),status.input_current_limit_ma!==undefined?status.input_current_limit_ma+' mA':'—'),
  statusItem(t('mupihat_recovery','Charger-Recovery'),status.recovery_performed?chargerRecoveryLabel(status.recovery_reason):t('no','Nein')),
  statusItem(t('mupihat_watchdog_stage','Watchdog-Zeitfenster'),status.watchdog_timeout_stage||'—'),
  statusItem(t('mupihat_watchdog_expired','Watchdog abgelaufen'),status.watchdog_expired?t('yes','Ja'):t('no','Nein')),
  statusItem(t('mupihat_last_update','Letzte Aktualisierung'),status.last_update?new Date(status.last_update).toLocaleTimeString():'—')
 )
}
async function loadMuPiHATStatus(){
 try{
  const status=await request('/api/mupihat/status');
  renderMuPiHATStatus(status)
 }catch(error){renderMuPiHATStatus({hardware_available:false,error:error.message})}
}
function startMuPiHATPolling(){
 stopMuPiHATPolling();
 loadMuPiHATStatus();
 mupihatTimer=setVisibleInterval(loadMuPiHATStatus,5000)
}
async function softResetMuPiHAT(){
 const warning=t('mupihat_soft_reset_confirm','BQ25792-Ladecontroller wirklich zurücksetzen? Der Ladevorgang kann kurz unterbrochen werden. MuPiBox selbst und die Musikwiedergabe werden nicht neu gestartet. Nach dem Reset werden die Charger-Werte erneut geprüft.');
 if(!window.confirm(warning))return;
 const button=$('mupihat-soft-reset');
 button.disabled=true;
 try{
  await request('/api/admin/mupihat/soft-reset',{method:'POST'});
  message(t('mupihat_soft_reset_success','BQ25792 wurde zurückgesetzt und die Charger-Konfiguration erfolgreich geprüft.'));
  await loadMuPiHATStatus()
 }catch(error){
  message(error.message,true)
 }finally{
  button.disabled=false
 }
}
let rfidLearnTimer=null;
let rfidCandidates=[];
function stopRFIDLearnPolling(){if(rfidLearnTimer){clearInterval(rfidLearnTimer);rfidLearnTimer=null}}
function selectedRFIDReaderType(){return $('rfid-reader-type')?.value||'hid-keyboard-wedge'}
function selectedRFIDSlot(){return Number($('rfid-slot')?.value||1)}
function updateRFIDReaderTypeUI(){
 const type=selectedRFIDReaderType(),hint=$('rfid-reader-type-hint');
 const removal=field('rfid_remove_action');if(removal)removal.disabled=type==='hid-keyboard-wedge';
 const pins=$('rfid-pn5180-pins');if(pins)pins.hidden=type!=='pn5180-spi'||selectedRFIDSlot()!==1;
 // The first reader's pins are box settings; further readers keep their own.
 const extra=$('rfid-extra-pins');if(extra)extra.hidden=type!=='pn5180-spi'||selectedRFIDSlot()===1;
 const off=$('rfid-disconnect');if(off)off.disabled=selectedRFIDSlot()!==1;
 if(hint)hint.textContent=type==='pn5180-spi'
  ?t('rfid_reader_type_pn5180_hint','PN5180: 5 V und 3,3 V, dtparam=spi=on; SCK/MOSI/MISO auf GPIO11/10/9, NSS auf CE0 oder CE1, dazu BUSY und RST. Geänderte Pins erst speichern, dann verbinden.')
  :type==='pn532-i2c'
  ?t('rfid_reader_type_pn532_i2c_hint','PN532 I²C: 3,3 V, DIP-Schalter I2C, dtparam=i2c_arm=on; GPIO2 (SDA) und GPIO3 (SCL). Nach dem Einschalten von I²C die Box neu starten.')
  :type==='pn532-spi'
  ?t('rfid_reader_type_pn532_spi_hint','PN532 SPI: 3,3 V, DIP-Schalter SPI, dtparam=spi=on; GPIO8–11 (CE0) oder GPIO7/9–11 (CE1).')
  :type==='pn532-gpio-uart'
  ?t('rfid_reader_type_pn532_gpio_uart_hint','PN532 UART: 3,3 V, DIP-Schalter UART, 115200 Baud; GPIO14/15. Serielle Konsole deaktivieren. Auf Pi 5 /dev/ttyAMA0 verwenden, nicht /dev/serial0.')
  :type==='rc522-spi'
  ?t('rfid_reader_type_rc522_hint','RC522 SPI0: 3,3 V, SPI in config.txt aktivieren; GPIO8/7 (CE0/CE1) und GPIO9–11 erforderlich. Nur verfügbare Geräte anzeigen.')
  :type==='pn532-uart'
  ?t('rfid_reader_type_pn532_hint','PN532 USB/UART: 13,56 MHz, 115200 Baud, kein GPIO nötig. Passend z. B. für MIFARE Classic 1K/S50.')
  :t('rfid_reader_type_hid_hint','USB-HID-Reader übertragen die Karten-ID wie eine Tastatur.');
 renderRFIDCandidates()
}
function renderRFIDCandidates(){
 const select=$('rfid-candidates');if(!select)return;
 const type=selectedRFIDReaderType();select.replaceChildren();
 const candidates=rfidCandidates.filter(c=>(c.reader_type||'hid-keyboard-wedge')===type);
 if(!candidates.length){
  const o=new Option(t('rfid_no_reader_found','Kein passender Reader gefunden'),'');o.disabled=true;select.append(o);return
 }
 candidates.forEach(c=>{
  const label=(c.recommended?'★ ':'')+(c.name||c.device_path)+' — '+c.device_path;
  const o=new Option(label,c.device_path);o.dataset.readerType=c.reader_type||type;o.dataset.readerName=c.name||c.device_path;select.append(o)
 })
}
async function loadRFIDCandidates(){
 try{
  const result=await request('/api/admin/rfid/candidates');
  rfidCandidates=result.candidates||[];
  renderRFIDCandidates()
 }catch(error){message(error.message,true)}
}
async function connectRFIDReader(){
 const select=$('rfid-candidates');const devicePath=select.value;
 if(!devicePath){message(t('rfid_select_reader','Bitte zuerst einen Reader auswählen.'),true);return}
 const option=select.options[select.selectedIndex],readerType=option?.dataset.readerType||selectedRFIDReaderType(),name=option?.dataset.readerName||option?.textContent||'';
 try{
  const slot=selectedRFIDSlot(),body={device_path:devicePath,name,reader_type:readerType};
  if(slot>1){body.slot=slot;if(readerType==='pn5180-spi'){body.busy_pin=Number($('rfid-extra-busy').value||0);body.reset_pin=Number($('rfid-extra-reset').value||0)}}
  await request('/api/admin/rfid/reader',{method:'POST',body:JSON.stringify(body)});
  if(slot===1&&settings?.rfid){settings.rfid.selected_reader_type=readerType;settings.rfid.selected_reader_device_path=devicePath;settings.rfid.selected_reader_name=name}
  message(t('rfid_connected','Reader verbunden.'));
  loadRFIDStatus()
 }catch(error){message(rfidReaderProblem(error.message),true)}
}
function rfidReaderProblem(text){
 if(text==='this reader needs the same connection as another reader')return t('rfid_error_shared','Dieser Leser braucht denselben Anschluss wie ein anderer Leser.');
 if(text==='this device is the selected remote control')return t('rfid_error_remote','Dieses Gerät ist als Fernbedienung ausgewählt.');
 return text;
}
async function removeRFIDReader(slot){
 if(!window.confirm(t('rfid_remove_reader_confirm','Leser {n} entfernen?').replace('{n}',slot)))return;
 try{await request('/api/admin/rfid/readers/'+slot,{method:'DELETE'});loadRFIDStatus()}catch(error){message(error.message,true)}
}
// The second and third reader, each with its own state and a way to remove it.
function renderMoreRFIDReaders(readers){
 const rows=(readers||[]).filter(r=>r.slot>1).map(r=>{
  const shown=r.reader||r.attempted_reader,name=shown?.name||r.saved?.name||r.saved?.device_path||shown?.device_path||'—';
  const type=rfidReaderTypeLabel(shown?.type||r.saved?.reader_type||r.saved?.type||'');
  const state=r.reader?.status==='connected'?t('connected','Verbunden'):t('disconnected','Getrennt');
  const text=document.createElement('span');
  text.textContent=t('rfid_reader_n','Leser {n}').replace('{n}',r.slot)+': '+[name,type,state,r.reader?.last_tag_uid,r.last_error&&rfidReaderProblem(r.last_error)].filter(Boolean).join(' · ');
  const remove=document.createElement('button');remove.type='button';remove.textContent=t('rfid_remove_reader','Entfernen');remove.onclick=()=>removeRFIDReader(r.slot);
  const row=document.createElement('div');row.className='toolbar';row.append(text,remove);return row;
 });
 $('rfid-more')?.replaceChildren(...rows);
}
async function disconnectRFIDReader(){
 try{await request('/api/admin/rfid/reader/disconnect',{method:'POST'});loadRFIDStatus()}catch(error){message(error.message,true)}
}
function rfidReaderTypeLabel(type){
 switch(type){
  case 'hid-keyboard-wedge': return t('rfid_reader_type_hid_short','USB HID');
  case 'pn532-uart': return t('rfid_reader_type_pn532_short','PN532 USB/UART');
  case 'pn532-gpio-uart': return t('rfid_reader_type_pn532_gpio_uart_short','PN532 GPIO UART');
  case 'pn5180-spi': return t('rfid_reader_type_pn5180_short','PN5180 SPI');
  case 'pn532-i2c': return t('rfid_reader_type_pn532_i2c_short','PN532 I²C');
  case 'pn532-spi': return t('rfid_reader_type_pn532_spi_short','PN532 SPI');
  case 'rc522-spi': return t('rfid_reader_type_rc522_short','RC522 SPI');
  default: return '';
 }
}
async function loadRFIDStatus(){
 try{
  const status=await request('/api/admin/rfid/status');
  const reader=status.reader;
  // A failed PN532 connection must not look like an old saved HID selection.
  // Preserve the active reader if one exists, but display the failed attempt
  // when there is no active reader.
  const isConnected=reader?.status==='connected';
  const shownReader=isConnected?reader:(status.last_error&&status.attempted_reader||reader);
  const configuredType=shownReader?.type||settings?.rfid?.selected_reader_type||'';
  const typeLabel=rfidReaderTypeLabel(configuredType||(settings?.rfid?.selected_reader_device_path?'hid-keyboard-wedge':''))||configuredType||'—';
  const items=[
   statusItem(t('rfid_reader_status','Reader-Status'),isConnected?t('connected','Verbunden'):t('disconnected','Getrennt')),
   statusItem(t('rfid_reader_type','Reader-Typ'),typeLabel),
   statusItem(t('rfid_reader_name','Reader'),shownReader?.name||shownReader?.device_path||settings?.rfid?.selected_reader_name||settings?.rfid?.selected_reader_device_path||'—'),
   statusItem(t('rfid_last_tag','Letzte Karte'),reader?.last_tag_uid||'—')
  ];
  if(status.last_error)items.push(statusItem(t('rfid_last_error','Letzter Fehler'),status.last_error));
  $('rfid-status').replaceChildren(...items)
  renderMoreRFIDReaders(status.readers)
 }catch(error){/* rfid may be unconfigured; keep the grid empty rather than showing an error */}
}
let rfidCardEditing=null;
let rfidCardBindings=[];
function rfidCardKind(binding){
 if(binding.target_type==='reward-daily-time')return 'reward';
 if(binding.target_type==='player-action')return 'control';
 if(binding.target_type==='community-app')return 'app';
 return 'media';
}
let rfidAppPickerGeneration=0;
async function refreshRFIDAppPicker(){
 const select=$('rfid-card-app'), generation=++rfidAppPickerGeneration;
 const current=rfidCardEditing?.target_type==='community-app'?rfidCardEditing.target_id:'';
 select.replaceChildren(new Option(t('rfid_app_select','App auswählen'),''));
 try{
  const result=await request('/api/admin/plugin-apps');
  if(generation!==rfidAppPickerGeneration)return;
  for(const app of (result.apps||[]).filter(a=>a.enabled))select.add(new Option(app.name||app.id,app.id));
  if(current&&!Array.from(select.options).some(o=>o.value===current)){
   const unavailable=new Option(current+' · '+t('rfid_app_unavailable','Nicht verfügbar'),current);
   unavailable.disabled=true;select.add(unavailable);
  }
  if(current)select.value=current;
 }catch(error){if(generation===rfidAppPickerGeneration)message(error.message,true)}
}
function updateRFIDCardEditorFields(){
 const kind=$('rfid-card-kind').value;
 $('rfid-card-media-fields').hidden=kind!=='media';
 $('rfid-card-app-fields').hidden=kind!=='app';
 if(kind==='app')void refreshRFIDAppPicker();
 $('rfid-card-control-fields').hidden=kind!=='control';
 $('rfid-card-reward-fields').hidden=kind!=='reward';
 $('rfid-card-enabled-row').hidden=kind!=='reward'||!rfidCardEditing;
}
function hideRFIDCardEditor(){
 stopRFIDLearnPolling();
 $('rfid-card-editor').hidden=true;
 $('rfid-learn-assign').hidden=true;
 $('rfid-learn-hint').hidden=true;
 rfidCardEditing=null;
}
async function startRFIDLearn(){
 rfidCardEditing=null;
 $('rfid-card-editor').hidden=false;
 $('rfid-card-editor-title').textContent=t('rfid_card_new','Neue RFID-Karte');
 $('rfid-card-kind').value='media';
 $('rfid-card-name').value=t('rfid_reward_default','30 Minuten Bonuszeit');
 $('rfid-card-minutes').value='30';
 $('rfid-card-enabled').checked=true;
 updateRFIDCardEditorFields();
 $('rfid-learn-assign').hidden=true;
 $('rfid-learn-hint').hidden=false;
 $('rfid-learned-uid').textContent='';
 try{
  await request('/api/admin/rfid/learn/start',{method:'POST'});
  stopRFIDLearnPolling();
  rfidLearnTimer=setVisibleInterval(pollRFIDLearnStatus,500)
 }catch(error){hideRFIDCardEditor();message(error.message,true)}
}
async function cancelRFIDLearn(){
 hideRFIDCardEditor();
 try{await request('/api/admin/rfid/learn/cancel',{method:'POST'})}catch(_){}
}
async function pollRFIDLearnStatus(){
 try{
  const status=await request('/api/admin/rfid/learn/status');
  if(!status.waiting&&status.tag_uid){
   stopRFIDLearnPolling();
   $('rfid-learn-hint').hidden=true;
   $('rfid-learned-uid').textContent=status.tag_uid;
   $('rfid-learn-assign').hidden=false;
  }else if(status.expired){
   stopRFIDLearnPolling();
   $('rfid-learn-hint').hidden=true;
   rfidLearnExpiredMessage()
  }
 }catch(error){stopRFIDLearnPolling()}
}
function editRFIDCard(binding){
 rfidCardEditing=binding;
 $('rfid-card-editor').hidden=false;
 $('rfid-card-editor-title').textContent=t('rfid_card_edit','Bearbeiten');
 $('rfid-learn-hint').hidden=true;
 $('rfid-learn-assign').hidden=false;
 $('rfid-learned-uid').textContent=binding.tag_uid;
 $('rfid-card-kind').value=rfidCardKind(binding);
 $('rfid-card-kind').disabled=false; // the backend converts cards transactionally
 $('rfid-target-type').value=rfidCardKind(binding)==='media'?binding.target_type:'local-folder';
 $('rfid-target-id').value=rfidCardKind(binding)==='media'?binding.target_id:'';
 $('rfid-card-action').value=rfidCardKind(binding)==='control'?binding.target_id:'play_pause';
 $('rfid-card-name').value=binding.reward?.name||'30 Minuten Bonuszeit';
 $('rfid-card-minutes').value=binding.reward?.minutes||30;
 $('rfid-card-enabled').checked=binding.reward?.enabled!==false;
 updateRFIDCardEditorFields();
 $('rfid-card-editor').scrollIntoView({behavior:'smooth',block:'start'});
}
async function saveRFIDBinding(){
 const button=$('rfid-save-binding');
 const kind=$('rfid-card-kind').value;
 const payload=kind==='reward'
  ?{target_type:'reward-daily-time',target_id:'daily-time',name:$('rfid-card-name').value.trim(),minutes:Number($('rfid-card-minutes').value)}
  :kind==='app'
  ?{target_type:'community-app',target_id:$('rfid-card-app').value}
  :kind==='control'
  ?{target_type:'player-action',target_id:$('rfid-card-action').value}
  :{target_type:$('rfid-target-type').value,target_id:$('rfid-target-id').value.trim()};
 if(kind==='reward'&&(payload.minutes<1||payload.minutes>240||!Number.isInteger(payload.minutes)||!payload.name)){
  message(t('rfid_reward_validation','Bitte Name und 1–240 Minuten eingeben.'),true);return;
 }
 if((kind==='media'||kind==='app')&&!payload.target_id){message(t('rfid_target_required','Bitte eine Ziel-ID eingeben.'),true);return}
 if(!rfidCardEditing)payload.tag_uid=$('rfid-learned-uid').textContent;
 else if(kind==='reward')payload.enabled=$('rfid-card-enabled').checked;
 button.disabled=true;
 try{
  await request(rfidCardEditing?'/api/admin/rfid/cards/'+encodeURIComponent(rfidCardEditing.id):'/api/admin/rfid/cards',{
   method:rfidCardEditing?'PUT':'POST',body:JSON.stringify(payload)});
  hideRFIDCardEditor();
  message(t('rfid_card_saved','Karte gespeichert.'));
  await loadRFIDBindings()
 }catch(error){message(rfidErrorMessage(error),true)}finally{button.disabled=false}
}
function renderRFIDCardBindings(){
 const list=$('rfid-bindings');if(!list)return;
 const filter=$('rfid-card-filter').value;
 const search=$('rfid-card-search').value.toLocaleLowerCase().trim();
 const bindings=rfidCardBindings.filter(card=>(filter==='all'||rfidCardKind(card)===filter)
  && (!search||[card.tag_uid,card.target_label,card.target_type,card.target_id,card.reward?.name].some(v=>String(v||'').toLocaleLowerCase().includes(search))));
 list.replaceChildren();
 $('rfid-card-count').textContent=bindings.length+' '+t('rfid_cards_count','Karten');
 if(!bindings.length){const empty=document.createElement('p');empty.className='hint';empty.textContent=t('rfid_cards_empty','Keine passenden Karten vorhanden.');list.append(empty);return}
 for(const card of bindings){
  const kind=rfidCardKind(card);
  const row=document.createElement('div');row.className='rfid-card-row';
  const info=document.createElement('div');info.className='rfid-card-info';
  const title=document.createElement('strong');title.textContent=card.target_label||(card.target_type+':'+card.target_id);
  const meta=document.createElement('small');meta.className='rfid-card-meta';
  meta.textContent=card.tag_uid+' · '+t('rfid_kind_'+kind,kind);
  if(kind==='reward')meta.textContent+=' · +'+card.reward?.minutes+' min';
  info.append(title,meta);
  if(kind==='reward'&&card.reward?.redeemed_at){
   const extra=document.createElement('small');
   extra.textContent=t('rfid_card_consumed','Verbraucht')+' · '+new Date(card.reward.redeemed_at).toLocaleString(locale);
   info.append(extra)
  }
  const buttons=document.createElement('div');buttons.className='rfid-card-actions';
  const status=document.createElement('span');status.className='rfid-card-status';
  const consumed=kind==='reward'&&!!card.reward?.redeemed_at;
  const disabled=(kind==='reward'&&card.reward?.enabled===false)||(kind==='app'&&!card.resolvable);
  status.textContent=consumed?t('rfid_card_consumed','Verbraucht'):disabled?t('rfid_card_disabled','Deaktiviert'):t('rfid_card_active','Aktiv');
  status.dataset.state=consumed?'consumed':disabled?'disabled':'active';
  const edit=document.createElement('button');edit.type='button';edit.textContent=t('rfid_card_edit','Bearbeiten');edit.onclick=()=>editRFIDCard(card);
  buttons.append(status,edit);
  globalThis.mupiboxCardExtras?.(card,buttons,info);
  if(kind==='reward'){
   const rearm=document.createElement('button');rearm.type='button';
   rearm.textContent=t('rfid_card_rearm','Erneut freigeben');
   rearm.disabled=!consumed&&!disabled;
   rearm.onclick=async()=>{
    if(!confirm(t('rfid_card_rearm_confirm','Diese Karte wieder freigeben?')))return;
    rearm.disabled=true;
    try{await request('/api/admin/rfid/cards/'+encodeURIComponent(card.id)+'/rearm',{method:'POST'});message(t('rfid_card_rearmed','Karte freigegeben.'));await loadRFIDBindings()}
    catch(e){message(e.message,true);rearm.disabled=false}
   };
   buttons.append(rearm)
  }
  const remove=document.createElement('button');remove.type='button';remove.textContent=t('remove','Entfernen');
  remove.onclick=async()=>{
   if(!confirm(t('rfid_card_delete_confirm','Karte wirklich entfernen?')))return;
   remove.disabled=true;
   try{await request('/api/admin/rfid/bindings/'+encodeURIComponent(card.id),{method:'DELETE'});await loadRFIDBindings();message(t('removed','Entfernt.'))}
   catch(e){message(e.message,true);remove.disabled=false}
  };
  buttons.append(remove);
  row.append(info,buttons);list.append(row)
 }
}
async function loadRFIDBindings(){
 try{
  const result=await request('/api/admin/rfid/bindings');
  rfidCardBindings=result.bindings||[];
  renderRFIDCardBindings()
 }catch(error){const host=$('rfid-bindings');if(host)host.textContent=error.message}
}
$('rfid-reader-type').onchange=updateRFIDReaderTypeUI;
$('rfid-slot').onchange=updateRFIDReaderTypeUI;
$('rfid-detect').onclick=loadRFIDCandidates;
$('rfid-connect').onclick=connectRFIDReader;
$('rfid-disconnect').onclick=disconnectRFIDReader;
$('rfid-open-cards').onclick=()=>navigateAdmin('rfid-cards','');
$('rfid-learn-start').onclick=()=>{ $('rfid-card-kind').disabled=false;void startRFIDLearn() };
$('rfid-learn-cancel').onclick=cancelRFIDLearn;
$('rfid-card-kind').onchange=updateRFIDCardEditorFields;
$('rfid-save-binding').onclick=saveRFIDBinding;
$('rfid-card-search').oninput=renderRFIDCardBindings;
$('rfid-card-filter').onchange=renderRFIDCardBindings;
async function loadHostname(){
 void loadAdditionalHostnames();
 try{
  const result=await request('/api/admin/system/hostname');
  $('hostname-current').textContent=result.hostname||'—';
  $('hostname-input').value=result.hostname||'';
  if($('mobile-box-name'))$('mobile-box-name').textContent=result.hostname||''
 }catch(error){message(error.message,true)}
}
async function saveHostname(){
 const input=$('hostname-input');const value=input.value.trim();
 if(!value){message(t('hostname_required','Bitte einen Boxnamen eingeben.'),true);return}
 const button=$('hostname-save');button.disabled=true;
 try{
  const result=await request('/api/admin/system/hostname',{method:'PUT',body:JSON.stringify({hostname:value})});
  $('hostname-current').textContent=result.hostname||value;
  if($('mobile-box-name'))$('mobile-box-name').textContent=result.hostname||value;
  $('hostname-reboot-notice').hidden=!result.reboot_required;
  message(result.changed?t('hostname_saved','Boxname übernommen.'):t('hostname_unchanged','Boxname unverändert.'))
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
$('hostname-save').onclick=saveHostname;
$('box-identity-renew').onclick=async()=>{
 if(!window.confirm(t('box_identity_confirm','Ist diese Box die Kopie? Ihre Kopplungen mit Home Assistant, App und Browsern werden gelöscht, und sie startet neu.')))return;
 const button=$('box-identity-renew');button.disabled=true;
 try{
  await request('/api/admin/system/identity',{method:'POST'});
  try{
   await request('/api/admin/system/power',{method:'POST',body:JSON.stringify({action:'reboot'})});
   message(t('box_identity_restarting','Die Box startet neu und hat danach eine neue Kennung.'))
  }catch(error){message(t('box_identity_next_start','Der Neustart ging nicht. Die neue Kennung gilt ab dem nächsten Start der Box.'),true)}
 }catch(error){message(error.message,true)}finally{button.disabled=false}
};
async function loadAdditionalHostnames(){
 try{
  const result=await request('/api/admin/system/additional-hostnames');
  $('additional-hostnames-input').value=result.additional_hostnames||'';
 }catch(error){message(error.message,true)}
}
$('additional-hostnames-save').onclick=async()=>{
 const button=$('additional-hostnames-save'),input=$('additional-hostnames-input');
 const value=input.value;
 button.disabled=true;
 try{
  await queueSettingsMutation(async()=>{
   const result=await request('/api/admin/system/additional-hostnames',{method:'PUT',body:JSON.stringify({additional_hostnames:value})});
   input.value=result.additional_hostnames||'';
   const notice=t('additional_hostnames_saved','Gespeichert. Bitte Backend oder Box neu starten.');
   $('additional-hostnames-status').textContent=notice;
   message(notice);
  });
 }catch(error){message(error.message,true)}finally{button.disabled=false}
};

function formatTimezoneLocalTime(value){
 if(!value)return '—';
 const match=String(value).match(/^([^T]+)T(\d{2}:\d{2}:\d{2})/);
 return match?match[1]+' '+match[2]:value
}
async function loadTimezone(){
 try{
  const result=await request('/api/admin/system/timezone');
  const select=$('timezone-select');select.replaceChildren();
  (result.timezones||[]).forEach(zone=>{const option=document.createElement('option');option.value=zone;option.textContent=zone;select.append(option)});
  if(result.timezone&&!Array.from(select.options).some(option=>option.value===result.timezone)){
   const option=document.createElement('option');option.value=result.timezone;option.textContent=result.timezone;select.append(option)
  }
  select.value=result.timezone||'Etc/UTC';
  $('timezone-current-time').textContent=formatTimezoneLocalTime(result.local_time);
  document.dispatchEvent(new CustomEvent('mupibox-box-time',{detail:{timezone:result.timezone,localTime:result.local_time}}))
 }catch(error){message(error.message,true)}
}
async function saveTimezone(){
 const timezone=$('timezone-select').value;
 if(!timezone){message(t('timezone_required','Bitte eine Zeitzone auswählen.'),true);return}
 const button=$('timezone-save');button.disabled=true;
 try{
  const result=await request('/api/admin/system/timezone',{method:'PUT',body:JSON.stringify({timezone})});
  $('timezone-current-time').textContent=formatTimezoneLocalTime(result.local_time);
  document.dispatchEvent(new CustomEvent('mupibox-box-time',{detail:{timezone:result.timezone,localTime:result.local_time}}));
  message(result.changed?t('timezone_saved','Zeitzone übernommen.'):t('timezone_unchanged','Zeitzone unverändert.'))
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
$('timezone-save').onclick=saveTimezone;
// The battery threshold needs MuPiHAT. The two-second software long press
// also applies to MuPiHAT: gpio-poweroff cuts power only after Linux halts.
let standbyHardwarePowerOff=false;
function updateStandbyRows(){
 const mupihat=!!field('mupihat_enabled')?.checked;
 const enabled=field('standby_enabled').checked;
 $('standby-battery-row').hidden=!mupihat;
 $('standby-long-press-row').hidden=false;
 $('standby-mupihat-note').hidden=!(mupihat||standbyHardwarePowerOff);
 ['standby_led_percent','standby_battery_shutdown_percent','standby_shutdown_minutes','standby_long_press','standby_usb_wifi_off','standby_bluetooth_off','standby_touch_wake'].forEach(name=>{field(name).disabled=!enabled});
}
async function refreshStandbyButton(){
 try{
  const status=await fetch('/api/standby').then(r=>r.json());
  $('standby-no-button').hidden=!!status.power_button;
  standbyHardwarePowerOff=!!status.hardware_power_off;
  updateStandbyRows();
 }catch(_){ $('standby-no-button').hidden=true; }
}
function standbyDiagRow(list,label,value){
 const dt=document.createElement('dt');dt.textContent=label;
 const dd=document.createElement('dd');dd.textContent=value;
 list.append(dt,dd);
}
function renderStandbyDiagnostics(d){
 const warnings=$('standby-diag-warnings');warnings.replaceChildren();
 (d.warnings||[]).forEach(code=>{
  const p=document.createElement('p');p.className='warning-inline';
  p.textContent=t('standby_diag_w_'+code,code);
  if(code==='power_cut_detected'&&d.last_event)p.textContent+=' '+t('standby_diag_last_event','Letztes Ereignis davor: {event}').replace('{event}',d.last_event);
  warnings.append(p);
 });
 const facts=$('standby-diag-facts');facts.replaceChildren();
 const missing=t('standby_diag_missing','nicht geladen');
 standbyDiagRow(facts,t('standby_diag_button','Taste (gpio-shutdown)'),d.button?`${d.button.name} · GPIO${d.button.gpio} · ${d.button.event}`:missing);
 standbyDiagRow(facts,t('standby_diag_power_cut','Stromabschaltung (gpio-poweroff)'),d.power_cut?`GPIO${d.power_cut_gpio}`:missing);
 const lines=(d.config_lines||[]).map(line=>{
  let text=line.line+' · '+(line.managed?t('standby_diag_managed','MuPiBox-Block'):t('standby_diag_external','außerhalb des MuPiBox-Blocks'));
  if(line.section)text+=' · '+t('standby_diag_section','nur in Abschnitt {section}').replace('{section}',line.section);
  return text;
 });
 standbyDiagRow(facts,d.config_path||'config.txt',lines.length?lines.join('\n'):t('standby_diag_no_lines','keine gpio-shutdown/gpio-poweroff-Zeilen'));
 let logind=d.host_error?d.host_error:missing;
 if(d.host)logind=d.host.logind_active?(d.host.logind_power_key||'?'):t('standby_diag_inactive','nicht aktiv');
 standbyDiagRow(facts,t('standby_diag_logind','logind bei Tastendruck'),logind);
 standbyDiagRow(facts,t('standby_diag_readers','Weitere Programme an Taste/GPIO'),(d.other_readers||[]).length?d.other_readers.join('\n'):t('standby_diag_none','keine'));
 const end={clean:t('standby_diag_end_clean','sauber heruntergefahren'),power_cut:t('standby_diag_end_cut','Strom ohne Herunterfahren getrennt')}[d.previous_end]||t('standby_diag_end_unknown','unbekannt');
 standbyDiagRow(facts,t('standby_diag_previous_end','Letztes Ausschalten'),end);
 const events=$('standby-diag-events');
 events.textContent=(d.events||[]).slice(-15).join('\n');
 events.hidden=!(d.events||[]).length;
}
async function runStandbyDiagnostics(){
 const button=$('standby-diag-run');button.disabled=true;
 try{renderStandbyDiagnostics(await request('/api/admin/standby/diagnostics'))}
 catch(error){message(error.message||String(error),true)}
 finally{button.disabled=false}
}
$('standby-diag-run').onclick=runStandbyDiagnostics;

// Log viewer: persistent update logs and redacted journal excerpts. Levels
// come from the journal priority and from keywords, because Go services log
// their errors at the default priority.
let logLines=[];let logFollowTimer=0;
const LOG_ERR=/\b(error|errors|failed|failure|fatal|panic|rolled_back|rollback|recovery_failed|exception|traceback)\b|\(failed\)/i;
const LOG_WARN=/\b(warn|warning|retry|retry_scheduled|timeout|timed out|unhealthy)\b/i;
const LOG_OK=/result=confirmed|\bhealthy after\b|\(exit 0\)|runtime sync done/i;
const LOG_HIT=/\b(error|errors|failed|failure|fatal|panic|rolled_back|rollback|warning|warn|exception|timeout)\b|\(failed\)|result=\w+/gi;
function logLevel(text,priority){
 if(priority!=null&&priority<=3)return 'err';
 if(LOG_ERR.test(text))return 'err';
 if(priority===4||LOG_WARN.test(text))return 'warn';
 if(LOG_OK.test(text))return 'ok';
 if(priority===7)return 'debug';
 return '';
}
function logTime(ms){
 const d=new Date(ms),now=new Date();
 const time=d.toLocaleTimeString([], {hour:'2-digit',minute:'2-digit',second:'2-digit'});
 return d.toDateString()===now.toDateString()?time:d.toLocaleDateString([], {day:'2-digit',month:'2-digit'})+' '+time;
}
let logFilterInvalid='';
function logFilterMatcher(){
 const input=$('logs-filter');const raw=input.value.trim();
 logFilterInvalid='';input.classList.remove('invalid');
 if(!raw)return null;
 const regex=raw.length>2&&raw.startsWith('/')&&raw.endsWith('/');
 if(regex){
  try{const re=new RegExp(raw.slice(1,-1),'i');return text=>re.test(text)}
  catch(error){logFilterInvalid=error.message;input.classList.add('invalid')}
 }
 const needle=raw.toLowerCase();
 return text=>text.toLowerCase().includes(needle);
}
// Examples fill the filter on click; the syntax list is the part of the
// JavaScript RegExp syntax that is useful for log lines (case-insensitive).
const LOG_REGEX_EXAMPLES=[
 ['wlan','logs_regex_ex_text','Enthält „wlan“, Groß-/Kleinschreibung egal (ohne Schrägstriche: normaler Text)'],
 ['/error|fehler|failed/','logs_regex_ex_or','Eines der Wörter'],
 ['/spotify.*(timeout|429)/','logs_regex_ex_seq','„spotify“, irgendwo danach „timeout“ oder „429“'],
 ['/result=(rolled_back|retry_scheduled|recovery_failed)/','logs_regex_ex_update','Update-Rückfall oder -Wiederholung'],
 ['/\\b5\\d\\d\\b/','logs_regex_ex_http','Dreistellige Zahl 500–599 (z. B. HTTP-Fehler)'],
 ['/mupihat.*(reset|fail|error)/','logs_regex_ex_hat','MuPiHAT-Zeilen mit Reset oder Fehler'],
 ['/^((?!debug).)*$/','logs_regex_ex_not','Alle Zeilen ohne „debug“'],
];
const LOG_REGEX_SYNTAX=[
 ['.','logs_regex_dot','ein beliebiges Zeichen'],['.*','logs_regex_any','beliebig viele beliebige Zeichen'],
 ['a|b','logs_regex_or','a oder b'],['( )','logs_regex_group','Gruppe, z. B. (wlan|wifi)'],
 ['[0-9]  \\d','logs_regex_digit','eine Ziffer'],['\\b','logs_regex_word','Wortgrenze'],
 ['^  $','logs_regex_anchor','Zeilenanfang/-ende (eine Zeile beginnt mit Uhrzeit und Quelle)'],
 ['\\.  \\(','logs_regex_escape','Sonderzeichen wörtlich (Punkt, Klammer)'],['x{2,4}','logs_regex_repeat','2 bis 4 Wiederholungen'],
];
function renderLogRegexHelp(){
 const body=$('logs-regex-help-body');if(!body)return;
 const intro=document.createElement('p');intro.className='hint';
 intro.textContent=t('logs_regex_intro','Normaler Text sucht ohne Beachtung der Groß-/Kleinschreibung. Zwischen zwei Schrägstrichen steht ein regulärer Ausdruck (JavaScript-Syntax, Groß-/Kleinschreibung egal). Ein Beispiel anklicken übernimmt es in den Filter.');
 const examples=document.createElement('div');examples.className='logs-regex-examples';
 for(const [pattern,key,fallback] of LOG_REGEX_EXAMPLES){
  const button=document.createElement('button');button.type='button';
  const code=document.createElement('code');code.textContent=pattern;
  const text=document.createElement('span');text.textContent=t(key,fallback);
  button.append(code,text);
  button.onclick=()=>{$('logs-filter').value=pattern;renderLogLines();$('logs-filter').focus()};
  examples.append(button);
 }
 const syntax=document.createElement('dl');syntax.className='logs-regex-syntax';
 for(const [token,key,fallback] of LOG_REGEX_SYNTAX){
  const dt=document.createElement('dt');const code=document.createElement('code');code.textContent=token;dt.append(code);
  const dd=document.createElement('dd');dd.textContent=t(key,fallback);syntax.append(dt,dd);
 }
 body.replaceChildren(intro,examples,syntax);
}
$('logs-regex-help')?.addEventListener('toggle',event=>{if(event.target.open)renderLogRegexHelp()});
function appendHighlighted(parent,text){
 let last=0;
 for(const match of text.matchAll(LOG_HIT)){
  if(match.index>last)parent.append(text.slice(last,match.index));
  const mark=document.createElement('mark');mark.className='log-hit';mark.textContent=match[0];parent.append(mark);
  last=match.index+match[0].length;
 }
 if(last<text.length)parent.append(text.slice(last));
}
function renderLogLines(){
 const output=$('logs-output');
 const stick=output.scrollTop+output.clientHeight>=output.scrollHeight-8;
 const level=$('logs-level').value;const match=logFilterMatcher();
 const fragment=document.createDocumentFragment();let shown=0;
 for(const line of logLines){
  if(level==='err'&&line.level!=='err')continue;
  if(level==='warn'&&line.level!=='err'&&line.level!=='warn')continue;
  if(match&&!match(line.plain))continue;
  const row=document.createElement('div');row.className='log-line'+(line.level?' log-'+line.level:'');
  if(line.time){const time=document.createElement('span');time.className='log-time';time.textContent=line.time+' ';row.append(time)}
  if(line.source){const source=document.createElement('span');source.className='log-source';source.textContent=line.source+' ';row.append(source)}
  const message=document.createElement('span');appendHighlighted(message,line.message);row.append(message);
  fragment.append(row);shown++;
 }
 output.replaceChildren(fragment);
 if(stick||!output.dataset.rendered)output.scrollTop=output.scrollHeight;
 output.dataset.rendered='1';
 const counts=logLines.reduce((acc,line)=>{if(line.level==='err')acc.err++;else if(line.level==='warn')acc.warn++;return acc},{err:0,warn:0});
 $('logs-state').textContent=t('logs_state','{shown} von {total} Zeilen · {errors} Fehler · {warnings} Warnungen').replace('{shown}',shown).replace('{total}',logLines.length).replace('{errors}',counts.err).replace('{warnings}',counts.warn)+(logLines.extra?' · '+logLines.extra:'')
  +(logFilterInvalid?' · '+t('logs_regex_invalid','Ungültiger Ausdruck ({error}), gesucht wird nach dem Text').replace('{error}',logFilterInvalid):'');
}
function updateLogResultLabel(result){
 return {confirmed:t('logs_result_confirmed','erfolgreich'),rolled_back:t('logs_result_rolled_back','zurückgerollt'),retry:t('logs_result_retry','Neustart-Wiederholung'),failed:t('logs_result_failed','fehlgeschlagen'),running:t('logs_result_running','nicht abgeschlossen')}[result]||t('logs_result_unknown','unbekannt');
}
async function loadUpdateLogList(){
 const select=$('logs-update-file');const previous=select.value;
 const data=await request('/api/admin/logs/updates');
 select.replaceChildren(...(data.logs||[]).map(log=>{
  const option=document.createElement('option');option.value=log.name;
  const started=log.started?new Date(log.started).toLocaleString([], {day:'2-digit',month:'2-digit',hour:'2-digit',minute:'2-digit'}):log.name;
  option.textContent=`${started} · ${log.version} · ${updateLogResultLabel(log.result)}`;
  return option;
 }));
 if(previous&&[...select.options].some(o=>o.value===previous))select.value=previous;
 return (data.logs||[]).length;
}
function updateLogControls(){
 const updates=$('logs-source').value==='updates';
 $('logs-update-row').hidden=!updates;$('logs-boot-row').hidden=updates;$('logs-lines-row').hidden=updates;$('logs-follow-row').hidden=updates;
 if(updates){$('logs-follow').checked=false;setLogFollow(false)}
}
async function loadLogs(){
 const source=$('logs-source').value;const button=$('logs-load');button.disabled=true;
 try{
  if(source==='updates'){
   const count=await loadUpdateLogList();
   if(!count){logLines=[];logLines.extra=t('logs_no_update_logs','Noch kein Update-Protokoll. Es entsteht ab dem nächsten Update.');renderLogLines();return}
   const data=await request('/api/admin/logs/updates/'+encodeURIComponent($('logs-update-file').value));
   logLines=(data.lines||[]).map(text=>({message:text,plain:text,level:logLevel(text,null)}));
   logLines.extra=updateLogResultLabel(data.result);
  }else{
   const params=new URLSearchParams({source,lines:$('logs-lines').value,boot:$('logs-boot').value});
   const data=await request('/api/admin/logs/journal?'+params);
   logLines=(data.entries||[]).map(entry=>{const time=logTime(entry.t);return {time,source:entry.s,message:entry.m,plain:`${time} ${entry.s} ${entry.m}`,level:logLevel(entry.m,entry.p)}});
   logLines.extra=data.error?data.error:(data.persistent?'':t('logs_volatile','Systemprotokoll nur im Arbeitsspeicher: Einträge vor dem letzten Start sind verloren.'));
  }
  renderLogLines();
 }catch(error){message(error.message||String(error),true)}
 finally{button.disabled=false}
}
function setLogFollow(on){
 clearInterval(logFollowTimer);logFollowTimer=0;
 if(on)logFollowTimer=setInterval(()=>{if(!$('maintenance-view').hidden&&!document.hidden)loadLogs()},5000);
}
function downloadLogs(){
 const text=[...$('logs-output').querySelectorAll('.log-line')].map(row=>row.textContent).join('\n')+'\n';
 const source=$('logs-source').value==='updates'?($('logs-update-file').value||'updates.log'):`mupibox-${$('logs-source').value}-${new Date().toISOString().slice(0,19).replace(/[:T]/g,'-')}.log`;
 const link=document.createElement('a');link.href=URL.createObjectURL(new Blob([text],{type:'text/plain'}));link.download=source.endsWith('.log')?source:source+'.log';
 document.body.append(link);link.click();setTimeout(()=>{URL.revokeObjectURL(link.href);link.remove()},1000);
}
let logFilterTimer=0;
$('logs-filter').addEventListener('input',()=>{clearTimeout(logFilterTimer);logFilterTimer=setTimeout(renderLogLines,150)});
$('logs-level').addEventListener('change',renderLogLines);
$('logs-source').addEventListener('change',()=>{updateLogControls();loadLogs()});
$('logs-update-file').addEventListener('change',loadLogs);
$('logs-boot').addEventListener('change',loadLogs);
$('logs-lines').addEventListener('change',loadLogs);
$('logs-follow').addEventListener('change',event=>setLogFollow(event.target.checked));
$('logs-load').onclick=loadLogs;
function formatLogBytes(bytes){return bytes>=1048576?(bytes/1048576).toFixed(1)+' MB':Math.round(bytes/1024)+' kB'}
function renderLogSettings(data){
 const journal=data.journal;const persistent=$('logs-persistent');
 persistent.disabled=!journal;persistent.checked=!!(journal&&journal.enabled);
 let state=t('logs_persistent_hint','Behält das Protokoll über Neustarts (höchstens 40 MB, schreibt auf die SD-Karte). Ausschalten löscht das gespeicherte Protokoll.');
 if(data.journal_error)state=data.journal_error;
 else if(journal&&journal.enabled)state=(journal.persistent&&journal.linked?t('logs_persistent_active','Aktiv'):t('logs_persistent_pending','Eingeschaltet, aktiv nach dem nächsten Neustart'))+' · '+formatLogBytes(journal.usage_bytes||0)+' / '+formatLogBytes(journal.limit_bytes||0);
 $('logs-persistent-state').textContent=state;
 const debug=data.debug||{};const select=$('logs-debug');
 if(!debug.enabled)select.value='0';else if(!select.dataset.chosen)select.value='1';
 $('logs-debug-state').textContent=debug.enabled&&debug.until?t('logs_debug_until','Aktiv bis {time}').replace('{time}',new Date(debug.until).toLocaleString([], {day:'2-digit',month:'2-digit',hour:'2-digit',minute:'2-digit'})):t('logs_debug_hint','Protokolliert jeden Player-Befehl und die Meldungen von mpv. Schaltet sich nach Ablauf selbst ab.');
}
async function loadLogSettings(){
 try{renderLogSettings(await request('/api/admin/logs/settings'))}catch(error){$('logs-persistent-state').textContent=error.message||String(error)}
}
$('logs-persistent').addEventListener('change',async event=>{
 const box=event.target;const enabled=box.checked;
 if(!enabled&&!confirm(t('logs_persistent_confirm_off','Dauerhaftes Protokoll ausschalten und das gespeicherte Protokoll löschen?'))){box.checked=true;return}
 box.disabled=true;$('logs-persistent-state').textContent=t('logs_persistent_switching','Wird umgeschaltet …');
 try{await request('/api/admin/logs/journal-storage',{method:'PUT',body:JSON.stringify({enabled})})}catch(error){message(error.message||String(error),true)}
 await loadLogSettings();
});
$('logs-debug').addEventListener('change',async event=>{
 const select=event.target;select.dataset.chosen='1';
 try{await request('/api/admin/logs/debug',{method:'PUT',body:JSON.stringify({hours:Number(select.value)})})}catch(error){message(error.message||String(error),true)}
 await loadLogSettings();
});
$('logs-download').onclick=downloadLogs;
field('standby_enabled').addEventListener('change',()=>{updateStandbyRows();persistSettingsScope('standby',null,true)});
field('mupihat_enabled')?.addEventListener('change',updateStandbyRows);
function bootDeviceLabel(device){
 return {sd:t('bootloader_device_sd','SD-Karte'),usb:t('bootloader_device_usb','USB-Laufwerk'),nvme:t('bootloader_device_nvme','NVMe-SSD')}[device]||t('bootloader_device_unknown','unbekannt')
}
function bootOrderLabel(order){
 return order==='usb-first'?t('bootloader_usb_first','USB zuerst'):t('bootloader_sd_first','SD-Karte zuerst (Standard)')
}
function renderBootloader(status){
 const box=$('bootloader-settings');
 const available=!!(status&&status.available);
 box.dataset.unavailable=available?'':'1';
 box.hidden=!available||!adminExpertMode()||
  box.dataset.adminSubview!==box.closest('[data-admin-view]')?.dataset.activeSubview;
 if(!available)return;
 const select=$('bootloader-order');
 if(status.order==='usb-first'||status.order==='sd-first')select.value=status.pending&&status.pending_for?status.pending_for:status.order;
 const recommended=status.boot_device==='sd'?'sd-first':(status.boot_device==='usb'?'usb-first':'');
 let device=t('bootloader_device','Diese Box startet von: {device}.').replace('{device}',bootDeviceLabel(status.boot_device));
 if(recommended)device+=' '+t('bootloader_recommended','Passend dazu: {order}.').replace('{order}',bootOrderLabel(recommended));
 $('bootloader-device').textContent=device;
 const lines=[];
 if(status.order==='custom')lines.push(t('bootloader_custom','Im EEPROM steht eine eigene Reihenfolge ({value}).').replace('{value}',status.boot_order||''));
 if(status.pending)lines.push(t('bootloader_pending','Eine Bootloader-Änderung ist vorbereitet und wird beim nächsten Neustart geschrieben.'));
 $('bootloader-state').textContent=lines.join(' ');
 $('bootloader-state').hidden=lines.length===0
}
async function loadBootloader(){
 try{renderBootloader(await request('/api/admin/system/bootloader'))}catch(error){renderBootloader(null)}
}
async function saveBootloader(){
 const order=$('bootloader-order').value;
 if(!window.confirm(t('bootloader_confirm','Boot-Reihenfolge im EEPROM auf „{order}“ ändern? Die Änderung wird beim nächsten Neustart geschrieben; die Box dabei nicht vom Strom trennen.').replace('{order}',bootOrderLabel(order))))return;
 const button=$('bootloader-apply');button.disabled=true;
 try{
  const result=await request('/api/admin/system/bootloader',{method:'PUT',body:JSON.stringify({order})});
  renderBootloader(result.status);
  message(result.changed?t('bootloader_saved','Boot-Reihenfolge vorbereitet. Wirksam nach dem nächsten Neustart.'):t('bootloader_unchanged','Boot-Reihenfolge unverändert.'))
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
$('bootloader-apply').onclick=saveBootloader;
function displayProfileLabel(profile){
 let label=profile.name||profile.id;
 if(profile.recommended)label+=' ★';
 if(profile.tested)label+=' · '+t('display_tested','getestet');
 return label
}
function renderDisplayProfileDetail(){
 const select=$('display-profile');
 const profile=(displayStatus?.profiles||[]).find(item=>item.id===select.value);
 const root=$('display-profile-detail');root.replaceChildren();
 if(!profile){root.textContent='—';$('display-dsi-port-row').hidden=true;return}
 const title=document.createElement('strong');title.textContent=profile.name||profile.id;
 const description=document.createElement('p');description.className='hint';description.textContent=profile.description||'';
 const meta=document.createElement('div');meta.className='adapter-badges';
 if(profile.manufacturer){const badge=document.createElement('span');badge.className='adapter-badge';badge.textContent=profile.manufacturer;meta.append(badge)}
 if(profile.connection){const badge=document.createElement('span');badge.className='adapter-badge';badge.textContent=profile.connection;meta.append(badge)}
 if(profile.resolution){const badge=document.createElement('span');badge.className='adapter-badge';badge.textContent=profile.resolution;meta.append(badge)}
 if(profile.tested){const badge=document.createElement('span');badge.className='adapter-badge active';badge.textContent=t('display_tested','MuPiBox getestet');meta.append(badge)}
 if(profile.recommended){const badge=document.createElement('span');badge.className='adapter-badge preferred';badge.textContent=t('display_recommended','Empfohlen');meta.append(badge)}
 root.append(title,description,meta);
 $('display-dsi-port-row').hidden=!profile.supports_dsi0
}
function selectedDisplayConnector(){
 const id=$('display-connector').value;
 return (displayStatus?.connectors||[]).find(item=>item.id===id)
}
function renderDisplayConnectorControls(){
 const connectorSelect=$('display-connector');
 const previous=connectorSelect.value;
 const connectors=displayStatus?.connectors||[];
 connectorSelect.replaceChildren(...connectors.map(item=>new Option(item.id+(item.connected?' · '+t('connected','verbunden'):''),item.id)));
 if(previous&&connectors.some(item=>item.id===previous))connectorSelect.value=previous;
 else{
  const connected=connectors.find(item=>item.connected);
  connectorSelect.value=connected?.id||connectors[0]?.id||''
 }
 const current=selectedDisplayConnector();
 const modes=$('display-mode');
 modes.replaceChildren(...(current?.modes||[]).map(mode=>new Option(mode,mode)));
 if(current?.current_mode&&!(current.modes||[]).includes(current.current_mode))modes.prepend(new Option(current.current_mode,current.current_mode));
 if(current?.current_mode)modes.value=current.current_mode;
 // Waveshare 5-inch uses the configured output angle, not a second
 // Qt scene rotation. Keep 180° visible even when Qt correctly uses 0°.
 const outputIsWaveshare5=displayStatus?.active_profile==='waveshare-5-dsi-800x480';
 $('display-rotation').value=String(current?.id.startsWith('DSI-')&&!outputIsWaveshare5?current.ui_rotation:(current?.rotation||0));
 // The DSI panel is the MuPiBox's screen. Disabling it from this menu
 // would strand users with a black screen on reboot; Display Power owns off.
 const isDSI=!!current&&current.id.startsWith('DSI-');
 $('display-enabled').checked=isDSI||current?.enabled!==false;
 connectorSelect.disabled=!current;
 modes.disabled=!current||(current.modes||[]).length===0;
 $('display-rotation').disabled=!current;
 const isDSIForQt=!!current?.id?.startsWith('DSI-');
 $('display-ui-rotation-row').hidden=!isDSIForQt;
 $('display-ui-rotation').value=String(current?.ui_rotation??0);
 $('display-ui-rotation').disabled=!isDSIForQt;
 $('display-ui-rotation-apply').disabled=!isDSIForQt;
 $('display-enabled').disabled=!current||isDSI;
 $('display-mode-apply').disabled=!current||!displayStatus?.dietpi_display_available||(current.modes||[]).length===0;
 const grid=$('display-connector-status');grid.replaceChildren();
 connectors.forEach(item=>{
  const state=item.connected?t('display_connected','Verbunden'):t('display_disconnected','Nicht verbunden');
  const mode=item.current_mode||((item.modes||[])[0])||'—';
  grid.append(statusItem(item.id,state+' · '+mode+(item.rotation?' · '+item.rotation+'°':'')))
 });
 if(!connectors.length)grid.append(statusItem(t('display_connector','Displayausgang'),t('display_none_detected','Kein DRM-Display erkannt')));
}
function renderDisplayStatus(){
 if(!displayStatus)return;
 const profileSelect=$('display-profile');
 profileSelect.replaceChildren(...(displayStatus.profiles||[]).map(profile=>new Option(displayProfileLabel(profile),profile.id)));
 const active=(displayStatus.profiles||[]).some(profile=>profile.id===displayStatus.active_profile)?displayStatus.active_profile:'auto';
 profileSelect.value=active;
 $('display-dsi-port').value=displayStatus.profile_dsi0?'dsi0':'dsi1';
 $('display-profile-legacy').hidden=!displayStatus.legacy_profile;
 $('display-profile-external').hidden=!displayStatus.external_dsi_config;
 $('display-profile-reboot').hidden=true;
 $('display-touch-rotation-row').hidden=!displayStatus.touch_rotation_available;
 $('display-touch-rotation').value=String(displayStatus.touch_rotation||0);
 $('display-touch-driver-row').hidden=!(displayStatus.touch_driver_available||displayStatus.touch_driver_enabled);
 $('display-touch-driver').checked=!!displayStatus.touch_driver_enabled;
 $('display-dietpi-unavailable').hidden=!!displayStatus.dietpi_display_available;
 renderDisplayProfileDetail();
 renderDisplayConnectorControls()
}
async function loadDisplayStatus(){
 try{displayStatus=await request('/api/admin/display');renderDisplayStatus()}
 catch(error){message(error.message,true)}
}
async function saveDisplayProfile(){
 const button=$('display-profile-apply');button.disabled=true;
 try{
  const profile=(displayStatus?.profiles||[]).find(item=>item.id===$('display-profile').value);
  const dsi0=!!profile?.supports_dsi0&&$('display-dsi-port').value==='dsi0';
  const result=await request('/api/admin/display/profile',{method:'PUT',body:JSON.stringify({profile_id:$('display-profile').value,dsi0})});
  $('display-profile-reboot').hidden=!result.reboot_required;
  await loadDisplayStatus();
  if(result.reboot_required)await offerRebootAfterChange('display_profile_saved_reboot','Displayprofil gespeichert. Neustart erforderlich.');
  else message(t('display_profile_saved','Displayprofil übernommen.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
async function saveDisplayMode(){
 const connector=selectedDisplayConnector();
 if(!connector)return;
 const button=$('display-mode-apply');button.disabled=true;
 try{
  const result=await request('/api/admin/display/mode',{method:'PUT',body:JSON.stringify({
   connector:connector.id,mode:$('display-mode').value,rotation:Number($('display-rotation').value),enabled:$('display-enabled').checked
  })});
  if(result.reboot_required)await offerRebootAfterChange('display_mode_saved_reboot','Displayeinstellungen gespeichert. Neustart erforderlich.');
  else message(t('display_mode_saved','Displayeinstellungen übernommen.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
async function saveQtUIRotation(){
 const button=$('display-ui-rotation-apply');button.disabled=true;
 try{
  const result=await request('/api/admin/display/ui-rotation',{method:'PUT',body:JSON.stringify({rotation:Number($('display-ui-rotation').value)})});
  await loadDisplayStatus();
  if(result.reboot_required)await offerRebootAfterChange('display_qt_rotation_reboot',t('display_qt_rotation_reboot','Qt-Drehung gespeichert. Neustart erforderlich.'));
  else message(t('display_qt_rotation_saved','Qt-Drehung gespeichert.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
$('display-ui-rotation-apply').onclick=saveQtUIRotation;
async function saveTouchRotation(){
 const button=$('display-touch-rotation-apply');button.disabled=true;
 try{
  const result=await request('/api/admin/display/touch-rotation',{method:'PUT',body:JSON.stringify({rotation:Number($('display-touch-rotation').value)})});
  await loadDisplayStatus();
  if(result.reboot_required)await offerRebootAfterChange('display_touch_rotation_reboot','Touch-Rotation gespeichert. Neustart erforderlich.');
  else message(t('display_touch_rotation_saved','Touch-Rotation ist bereits eingestellt.'));
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
$('display-touch-rotation-apply').onclick=saveTouchRotation;
async function saveTouchDriver(){
 const box=$('display-touch-driver');const enabled=box.checked;box.disabled=true;
 try{
  const result=await request('/api/admin/display/touch-driver',{method:'PUT',body:JSON.stringify({enabled})});
  $('display-touch-driver-status').textContent=result.status||'';
  message(enabled?t('display_touch_driver_on','Touch-Treiber für Waveshare 4,3″ ist eingeschaltet.'):t('display_touch_driver_off','Touch-Treiber ausgeschaltet, der Kernel-Treiber ist wieder aktiv.'));
 }catch(error){box.checked=!enabled;message(error.message,true)}finally{box.disabled=false}
}
$('display-touch-driver').onchange=saveTouchDriver;
$('display-profile').addEventListener('change',renderDisplayProfileDetail);
$('display-connector').addEventListener('change',renderDisplayConnectorControls);
$('display-profile-apply').onclick=saveDisplayProfile;
$('display-mode-apply').onclick=saveDisplayMode;
$('display-refresh').onclick=loadDisplayStatus;

async function loadAudioStatus(){
 try{
  audioStatus=await request('/api/admin/audio/status');
  renderAudioStatus();
  await eqLoad()
 }catch(error){message(error.message,true)}
}
function headphoneSwitchAvailable(){
 const selected=settings?.output||{};
 const candidates=audioStatus?.headphone_candidates||[];
 return !!selected.headphones_enabled && candidates.some(item=>item.name===selected.headphones_sink)
}
function updateHeadphoneButtonVisibility(){
 const available=headphoneSwitchAvailable();
 const gpioRow=document.querySelector('#buttons-grid [data-action="output_switch"]');
 if(gpioRow)gpioRow.hidden=!available;
 const detectorRow=document.querySelector('#buttons-grid [data-action="headphone_detect"]');
 if(detectorRow)detectorRow.hidden=!available && !Number(settings?.buttons?.headphone_detect?.pin||0);
 const option=document.querySelector('[name="rotary_press_action"] option[value="output_switch"]');
 if(option){option.hidden=!available;option.disabled=!available}
}
function updateHeadphoneVolumeWarning(){
 $('headphones-volume-warning').hidden=!$('headphones-enabled').checked||Number($('headphones-max-volume').value)<=50;
}
$('headphones-max-volume').addEventListener('input',updateHeadphoneVolumeWarning);
$('headphones-enabled').addEventListener('change',()=>{
 const enabled=$('headphones-enabled').checked;
 $('headphones-sink').disabled=!enabled;
 $('headphones-max-volume').disabled=!enabled;
 updateHeadphoneVolumeWarning();
});
async function saveHeadphones(){
 const button=$('headphones-save');button.disabled=true;
 try{
  const enabled=$('headphones-enabled').checked;
  const volumeInput=$('headphones-max-volume');
  if(enabled&&!volumeInput.reportValidity())return;
  const payload={enabled,sink:enabled?$('headphones-sink').value:'',max_volume:Number(volumeInput.value||30)};
  const result=await request('/api/admin/audio/headphones',{method:'PUT',body:JSON.stringify(payload)});
  if(settings){
   settings.output={...(settings.output||{}),headphones_enabled:enabled,headphones_sink:payload.sink,headphones_max_volume:enabled?payload.max_volume:(settings.output?.headphones_max_volume||30)};
   if(!enabled&&settings.output.target_id==='local-headphones')settings.output.target_id='local';
  }
  await loadAudioStatus();
  message(result.retarget_deferred?t('headphones_deferred','Gespeichert; Audioausgabe wird im Hintergrund aktualisiert.'):t('headphones_saved','Kopfhörerausgang gespeichert.'));
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
$('headphones-save').onclick=()=>queueSettingsMutation(saveHeadphones);
async function saveSystemSoundCard(){
 const button=$('audio-save-soundcard');button.disabled=true;
 try{
  const id=$('audio-system-soundcard').value;
  const result=await request('/api/admin/audio/soundcard',{method:'PUT',body:JSON.stringify({id})});
  if(settings){
   settings.audio={...(settings.audio||{}),...(result.audio||{})};
   settings.mupihat={...(settings.mupihat||{}),audio_enabled:id==='mupihat-max98357a'}
  }
  $('audio-reboot-notice').hidden=!result.reboot_required;
  if(result.reboot_required)await offerRebootAfterChange('audio_soundcard_saved_reboot','Soundkarte gespeichert. Neustart erforderlich.');
  else message(t('audio_soundcard_saved','Soundkarte übernommen.'));
  await loadAudioStatus()
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
async function testAudioOutput(useAdvancedDevice=false){
 const button=$(useAdvancedDevice?'audio-test-device':'audio-test-soundcard');button.disabled=true;
 try{
  const payload=useAdvancedDevice
   ?{device:$('audio-device').value}
   :{sound_card_id:$('audio-system-soundcard').value};
  const result=await request('/api/admin/audio/test',{method:'POST',body:JSON.stringify(payload)});
  message(t('audio_test_playing','Testton wird auf der ausgewählten Ausgabe abgespielt.')+(result.device?' '+result.device:''))
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
async function saveKnisterschutz(){
 const button=$('audio-knisterschutz-save');button.disabled=true;
 try{
  const mode=$('audio-knisterschutz-mode').value;
  const disable_on_battery=$('audio-knisterschutz-battery').checked;
  const result=await request('/api/admin/audio/knisterschutz',{method:'PUT',
   body:JSON.stringify({mode,disable_on_battery})});
  if(settings)settings.audio={...(settings.audio||{}),
   knisterschutz_mode:result.mode,knisterschutz_allow_battery:!result.disable_on_battery};
  message(t('knisterschutz_saved','Knisterschutz gespeichert. Wird ohne Neustart übernommen.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
$('audio-knisterschutz-save').onclick=()=>queueSettingsMutation(saveKnisterschutz);
async function saveAudioDevice(){
 const button=$('audio-save-device');button.disabled=true;
 try{
  const result=await request('/api/admin/audio/device',{method:'PUT',body:JSON.stringify({device:$('audio-device').value})});
  if(settings)settings.audio={...(settings.audio||{}),device:$('audio-device').value};
  if(result.restart_required)await offerRebootAfterChange('audio_device_saved_reboot','Wiedergabegerät gespeichert. Neustart erforderlich.');
  else message(t('audio_device_saved','Wiedergabegerät übernommen.'))
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
$('audio-refresh').onclick=loadAudioStatus;
$('audio-test-soundcard').onclick=()=>testAudioOutput(false);
$('audio-test-device').onclick=()=>testAudioOutput(true);
$('audio-save-soundcard').onclick=()=>queueSettingsMutation(saveSystemSoundCard);
$('audio-save-device').onclick=()=>queueSettingsMutation(saveAudioDevice);
$('audio-device-recommendation').querySelector('button').onclick=()=>{$('audio-device').value=$('audio-device-recommendation').dataset.device;$('audio-device-recommendation').hidden=true};

// mupihatCoreLineLabels maps bootconfig.LineStatus.Key (see
// internal/bootconfig) to {i18nKey, fallback} for the admin status grid --
// kept in sync by hand with internal/mupihat.CoreConfigLines (six fixed
// manufacturer lines, not expected to change often).
const mupihatCoreLineLabels={
 'dtparam:i2c_arm':{key:'mupihat_core_line_i2c_arm',fallback:'I²C ARM'},
 'dtparam:i2c1':{key:'mupihat_core_line_i2c1',fallback:'I²C1'},
 'dtparam:i2c_arm_baudrate':{key:'mupihat_core_line_i2c_baudrate',fallback:'I²C-Bustakt (50 kHz)'},
 'dtparam:gpio':{key:'mupihat_core_line_gpio',fallback:'GPIO'},
 'dtoverlay:gpio-poweroff':{key:'mupihat_core_line_gpio_poweroff',fallback:'Poweroff (GPIO4)'},
 'dtoverlay:gpio-shutdown':{key:'mupihat_core_line_gpio_shutdown',fallback:'Shutdown-Taster (GPIO17)'}
};
function mupihatCoreStatusLabel(status){
 switch(status){
  case'managed':return t('mupihat_core_status_managed','Aktiv (von MuPiBox-NG verwaltet)');
  case'satisfied_external':return t('mupihat_core_status_satisfied_external','Extern bereits korrekt konfiguriert');
  case'conflict':return t('mupihat_core_status_conflict','Konflikt');
  default:return t('mupihat_core_status_missing','Fehlt')
 }
}
let mupihatCoreStatus=null;
function renderMuPiHATCoreStatus(){
 if(!mupihatCoreStatus)return;
 const items=(mupihatCoreStatus.lines||[]).map(line=>{
  const meta=mupihatCoreLineLabels[line.key]||{key:'',fallback:line.key||line.expected};
  const label=meta.key?t(meta.key,meta.fallback):meta.fallback;
  let value=mupihatCoreStatusLabel(line.status);
  if(line.status==='conflict')value+=' ('+t('mupihat_core_conflict_detail','vorhanden: {actual}, erwartet: {expected}').replace('{actual}',line.actual||'?').replace('{expected}',line.expected)+')';
  return statusItem(label,value)
 });
 items.push(statusItem(t('mupihat_core_configured','Vollständig konfiguriert'),mupihatCoreStatus.configured?t('yes','Ja'):t('no','Nein')));
 $('mupihat-core-status').replaceChildren(...items);
 $('mupihat-core-conflict-notice').hidden=!(mupihatCoreStatus.conflicts&&mupihatCoreStatus.conflicts.length);
 $('mupihat-core-reboot-notice').hidden=!mupihatCoreStatus.reboot_required;
}
async function loadMuPiHATCoreStatus(){
 try{
  mupihatCoreStatus=await request('/api/admin/mupihat/core');
  renderMuPiHATCoreStatus()
 }catch(error){message(error.message,true)}
}
$('mupihat-core-refresh').onclick=loadMuPiHATCoreStatus;

// OnOff SHIM: its own switch and status; button behaviour comes from the
// box's general power button settings (standby, sounds).
function toggleOnOffShimUI(){
 const mupihat=field('mupihat_enabled').checked,shim=field('onoff_shim_enabled').checked;
 field('onoff_shim_enabled').disabled=mupihat&&!shim;
 $('onoff-shim-mupihat-note').hidden=!mupihat;
 $('onoff-shim-settings').hidden=!shim;
 if(shim)renderOnOffShimBehaviour()
}
function renderOnOffShimBehaviour(){
 const power=settings?.power||{},audio=settings?.audio||{};
 const onOff=on=>on?t('active','Aktiv'):t('inactive','Inaktiv');
 $('onoff-shim-behaviour').replaceChildren(
  statusItem(t('onoff_shim_press','Kurzer Druck'),power.standby_enabled?t('onoff_shim_press_standby','Standby, nächster Druck weckt'):t('onoff_shim_press_shutdown','Herunterfahren, danach Strom aus')),
  statusItem(t('onoff_shim_button_sound','Ton beim Drücken'),onOff(!!audio.button_sound_enabled)),
  statusItem(t('onoff_shim_shutdown_sound','Ton beim Ausschalten'),onOff(!!audio.shutdown_sound_enabled))
 )
}
let onOffShimStatus=null;
function renderOnOffShimStatus(){
 if(!onOffShimStatus)return;
 const s=onOffShimStatus;
 $('onoff-shim-state').textContent=s.active?t('onoff_shim_state_active','Aktiv: Taster an GPIO17, Abschaltung an GPIO4.')
  :s.configured?t('onoff_shim_state_reboot','Eingerichtet, wirksam nach einem Neustart.')
  :t('onoff_shim_state_missing','Noch nicht eingerichtet. Speichern richtet die config.txt ein.');
 $('onoff-shim-status').replaceChildren(...(s.lines||[]).map(line=>{
  const meta=mupihatCoreLineLabels[line.key]||{key:'',fallback:line.key||line.expected};
  let value=mupihatCoreStatusLabel(line.status);
  if(line.status==='conflict')value+=' ('+t('mupihat_core_conflict_detail','vorhanden: {actual}, erwartet: {expected}').replace('{actual}',line.actual||'?').replace('{expected}',line.expected)+')';
  return statusItem(meta.key?t(meta.key,meta.fallback):meta.fallback,value)
 }));
 $('onoff-shim-conflict-notice').hidden=!(s.conflicts&&s.conflicts.length);
 $('onoff-shim-reboot-notice').hidden=!s.reboot_required
}
async function loadOnOffShimStatus(){
 try{onOffShimStatus=await request('/api/admin/onoff-shim');renderOnOffShimStatus()}
 catch(error){message(error.message,true)}
}
$('onoff-shim-refresh').onclick=loadOnOffShimStatus;
$('onoff-shim-open-standby').onclick=()=>navigateAdmin('box','display-power');
$('onoff-shim-open-sounds').onclick=()=>navigateAdmin('box','audio');
$('onoff-shim-open-diagnostics').onclick=()=>navigateAdmin('box','display-power');
field('onoff_shim_enabled').addEventListener('change',toggleOnOffShimUI);
$('mupihat-soft-reset').onclick=softResetMuPiHAT;

async function loadSendspinStatus(){
 const state=$('sendspin-status');if(!state)return null;
 try{
  const status=await request('/api/admin/sendspin/status');
  const cppOption=field('sendspin_engine').querySelector('option[value="cpp"]');if(cppOption)cppOption.disabled=!status.cpp_available;
  const pairButton=$('sendspin-pairing-code');if(pairButton)pairButton.hidden=!(status.engine==='cpp'&&status.active&&status.cpp_connected&&!status.cpp_paired);
  const rows=[
   statusItem(t('provider_status_enabled','Aktiv'),status.enabled?t('yes','Ja'):t('no','Nein')),
   statusItem(t('sendspin_status_installed','Client installiert'),status.installed?t('yes','Ja'):t('no','Nein')),
   statusItem(t('sendspin_status_service','Dienst'),status.active?t('active','Aktiv'):t('inactive','Inaktiv')),
   statusItem(t('sendspin_player_name','Player-Name'),status.player_name||'—')
  ];
  if(status.version)rows.push(statusItem(t('version','Version'),status.version));
  if(status.engine==='cpp')rows.push(statusItem(t('sendspin_pairing_status','Kopplung'),status.cpp_paired?t('sendspin_paired','Gekoppelt'):t('sendspin_pairing_required','In Music Assistant koppeln')));
  if(status.engine==='cpp'&&status.cpp_output)rows.push(statusItem(t('sendspin_lab_output','Testausgang'),status.cpp_output));
  if(status.engine==='cpp'&&Number.isInteger(status.cpp_volume_cap))rows.push(statusItem(t('sendspin_volume_cap','Wirksame Lautstärkegrenze'),status.cpp_volume_cap+' %'));
  if(status.enabled&&settings?.providers?.music_assistant?.enabled){
   let registration=status.registered?t('sendspin_registered','In Music Assistant registriert'):t('sendspin_not_registered','Noch nicht in Music Assistant sichtbar');
   if(status.registered&&status.music_assistant_available===false)registration+=' · '+t('unavailable','Nicht verfügbar');
   if(status.music_assistant_error)registration=status.music_assistant_error;
   rows.push(statusItem(t('sendspin_ma_registration','Music Assistant'),registration))
  }
  state.replaceChildren(...rows);return status
 }catch(error){state.replaceChildren(statusItem(t('provider_status_connection','Verbindung'),error.message||t('unavailable','Nicht verfügbar')));return null}
}
$('sendspin-pairing-code').onclick=async()=>{
 const b=$('sendspin-pairing-code');b.disabled=true;
 try{
  const result=await request('/api/admin/sendspin/pairing-code');
  if(!/^[0-9]{6}$/.test(result.code||''))throw new Error(t('sendspin_pairing_required','In Music Assistant koppeln'));
  // Show only after an explicit click. Never put the PIN in persistent UI state.
  window.alert(t('sendspin_pairing_code_label','Kopplungscode')+': '+result.code.slice(0,3)+' – '+result.code.slice(3));
 }catch(e){message(e.message,true)}
 finally{b.disabled=false}
};
async function restartSendspin(){
 const button=$('sendspin-restart');if(button)button.disabled=true;
 try{
  await request('/api/admin/sendspin/restart',{method:'POST',body:'{}'});
  message(t('sendspin_restarted','Sendspin wurde neu verbunden.'));
  await new Promise(resolve=>setTimeout(resolve,900));
  await loadSendspinStatus();await loadMusicAssistantPlayers()
 }catch(error){message(error.message,true)}
 finally{if(button)button.disabled=false}
}

let localAlbumRuleFolders=null,localAlbumRuleLoad=null,localAlbumPage=0;
const localAlbumPageSize=50,localAlbumCollapsed=new Set();
function localAlbumRuleView(folders,rules,query,onlyOverrides,page){
 const local=t('local_album_local','Lokale Medien'),missing=t('local_album_missing','Nicht im Medienindex');
 const normalize=v=>String(v||'').normalize('NFKC').toLocaleLowerCase();
 const terms=normalize(query).trim().split(/\s+/).filter(Boolean);
 const all=new Map(folders.map(f=>[f.id,f]));
 for(const id of rules.keys())if(!all.has(id))all.set(id,{id,name:id,missing:true});
 const rows=Array.from(all.values()).map(f=>{
  const group=f.missing?missing:f.source?('NAS · '+(f.source_name||f.source)+(f.source_path?' / '+f.source_path:'')):local;
  const name=f.name&&f.name!=='.'?f.name:(f.source_path?.split('/').pop()||f.source_name||(f.source?'NAS':local));
  return {...f,name,group,groupKey:f.missing?'missing':f.source?'nas:'+f.source:'local',relative:f.relative==='.'?'':f.relative};
 }).filter(f=>(!onlyOverrides||rules.has(f.id))&&terms.every(term=>normalize([f.name,f.group,f.relative,f.source_path,...(f.albums||[])].join(' ')).includes(term)));
 const collator=new Intl.Collator(undefined,{numeric:true,sensitivity:'base'});
 rows.sort((a,b)=>collator.compare(a.group,b.group)||collator.compare(a.groupKey,b.groupKey)||collator.compare(a.name,b.name)||collator.compare(a.relative||'',b.relative||'')||a.id.localeCompare(b.id));
 const pages=Math.max(1,Math.ceil(rows.length/localAlbumPageSize));
 page=Math.min(Math.max(0,page),pages-1);
 return {rows:rows.slice(page*localAlbumPageSize,(page+1)*localAlbumPageSize),total:rows.length,pages,page};
}
async function renderLocalAlbumRules(){
 const host=$('local-album-rule-list'),input=field('player_local_album_tap_overrides'),search=$('local-album-search');
 if(!host||!input||!search)return;
 try{
  if(!localAlbumRuleFolders){
   if(!localAlbumRuleLoad)localAlbumRuleLoad=request('/api/admin/library/album-rules').then(data=>{localAlbumRuleFolders=Array.isArray(data)?data:[]}).finally(()=>{localAlbumRuleLoad=null});
   await localAlbumRuleLoad;
  }
  const rules=new Map(Object.entries(JSON.parse(input.value||'{}')));
  const view=localAlbumRuleView(localAlbumRuleFolders,rules,search.value,$('local-album-only-overrides').checked,localAlbumPage);
  localAlbumPage=view.page;
  host.replaceChildren();
  $('local-album-rule-status').textContent=t('local_album_count','{shown} / {total} Ordner · {rules} Ausnahmen').replace('{shown}',view.total).replace('{total}',new Set([...localAlbumRuleFolders.map(f=>f.id),...rules.keys()]).size).replace('{rules}',rules.size);
  $('local-album-page').textContent=(view.page+1)+' / '+view.pages;
  $('local-album-prev').disabled=view.page===0;
  $('local-album-next').disabled=view.page+1>=view.pages;
  if(!view.total){host.textContent=t('local_album_empty','Keine passenden Ordner');return}
  let group,groupKey;
  for(const f of view.rows){
   if(groupKey!==f.groupKey){
    groupKey=f.groupKey;
    group=document.createElement('details');group.className='local-album-group';group.open=!!search.value.trim()||$('local-album-only-overrides').checked||!localAlbumCollapsed.has(groupKey);
    const key=groupKey,element=group,summary=document.createElement('summary');summary.textContent=f.group;group.append(summary);
    group.addEventListener('toggle',()=>{if(!search.value.trim()&&!$('local-album-only-overrides').checked&&element.isConnected){if(element.open)localAlbumCollapsed.delete(key);else localAlbumCollapsed.add(key)}});
    host.append(group);
   }
   const line=document.createElement('label');line.className='local-album-row';
   if(rules.has(f.id))line.classList.add('local-album-override');
   const label=document.createElement('strong');label.textContent=f.name;
   const info=document.createElement('small');info.textContent=[f.relative||'',f.count!=null?t('local_album_tracks','{count} Titel').replace('{count}',f.count):'',f.missing?t('local_album_missing','Nicht im Medienindex'):''].filter(Boolean).join(' · ');
   const select=document.createElement('select');select.setAttribute('aria-label',f.group+' / '+f.name+(f.relative?' / '+f.relative:''));
   select.append(new Option(t('ma_album_tap_inherit','Globale Einstellung übernehmen'),''),new Option(t('ma_album_tap_list','Titelliste anzeigen'),'list'),new Option(t('ma_album_tap_direct','Album direkt abspielen'),'direct'));
   select.value=rules.get(f.id)||'';
   select.onchange=()=>{
    const current=new Map(Object.entries(JSON.parse(input.value||'{}')));
    if(select.value)current.set(f.id,select.value);else current.delete(f.id);
    input.value=JSON.stringify(Object.fromEntries(current));
    input.dispatchEvent(new Event('change',{bubbles:true}));
    renderLocalAlbumRules();
   };
   line.append(label,info,select);group.append(line);
  }
 }catch(e){host.textContent=e.message}
}
document.addEventListener('toggle',event=>{if(event.target.id==='local-album-rules'&&event.target.open){localAlbumRuleFolders=null;localAlbumPage=0;renderLocalAlbumRules()}},true);
document.addEventListener('input',event=>{if(event.target.id==='local-album-search'){localAlbumPage=0;renderLocalAlbumRules()}});
document.addEventListener('change',event=>{if(event.target.id==='local-album-only-overrides'){localAlbumPage=0;renderLocalAlbumRules()}});
document.addEventListener('click',event=>{if(event.target.id==='local-album-prev'||event.target.id==='local-album-next'){localAlbumPage+=event.target.id==='local-album-prev'?-1:1;renderLocalAlbumRules()}});

function renderMAAlbumRules(albums){
 const host=$('ma-album-rules');if(!host)return;
 const input=field('music_assistant_album_tap_overrides');
 const rules=new Map(Object.entries(JSON.parse(input.value||'{}')));
 const found=new Map(albums.filter(item=>item.media_type==='album'&&item.provider_uri).map(item=>[item.provider_uri,item]));
 for(const uri of rules.keys())if(!found.has(uri))found.set(uri,{provider_uri:uri,name:uri});
 host.replaceChildren();
 for(const [uri,album] of found){
  const line=document.createElement('div');line.className='spotify-item-row';
  const label=document.createElement('span');label.style.flex='1';label.textContent=album.name||uri;
  const select=document.createElement('select');select.setAttribute('aria-label',label.textContent);
  select.append(new Option(t('ma_album_tap_inherit','Globale Einstellung übernehmen'),''),new Option(t('ma_album_tap_list','Titelliste anzeigen'),'list'),new Option(t('ma_album_tap_direct','Album direkt abspielen'),'direct'));
  select.value=rules.get(uri)||'';
  select.onchange=()=>{if(select.value)rules.set(uri,select.value);else rules.delete(uri);input.value=JSON.stringify(Object.fromEntries(rules));input.dispatchEvent(new Event('change',{bubbles:true}))};
  line.append(label,select);
  if(album.provider_id){
   const tracks=document.createElement('button');tracks.type='button';tracks.textContent=t('ma_album_tap_list','Titelliste anzeigen');
   tracks.onclick=async()=>{try{
    const params=new URLSearchParams({provider:'music-assistant',type:'album',id:album.provider_id,uri,source:album.source||''});
    const data=await request('/api/content/browse?'+params);
    const list=$('ma-album-tracks');list.replaceChildren();
    const title=document.createElement('strong');title.textContent=album.name||uri;list.append(title);
    for(const item of data.items||[]){
     const row=document.createElement('div');row.className='spotify-item-row';
     const name=document.createElement('span');name.style.flex='1';name.textContent=item.name||item.title||item.provider_uri;row.append(name);
     if(item.playback_target){const play=document.createElement('button');play.type='button';play.textContent=t('play','Abspielen');play.onclick=async()=>{try{await request('/api/content/play',{method:'POST',body:JSON.stringify(item.playback_target)})}catch(e){message(e.message,true)}};row.append(play)}
     list.append(row)
    }
   }catch(e){message(e.message,true)}};
   line.append(tracks)
  }
  host.append(line)
 }
}
async function searchMAAlbumRules(){
 const q=$('ma-album-search').value.trim();if(q.length<2)return;
 const button=$('ma-album-search-button');button.disabled=true;
 try{const data=await request('/api/admin/external/music-assistant/search?q='+encodeURIComponent(q));renderMAAlbumRules(data.items||[])}catch(e){message(e.message,true)}finally{button.disabled=false}
}
async function loadExternalProviderStatus(provider){
 const id=provider==='music-assistant'?'music-assistant':'jellyfin';
 const state=$(id+'-status');if(!state)return null;
 try{
  const status=await request('/api/admin/external/'+provider+'/status');
  const rows=[
   statusItem(t('provider_status_enabled','Aktiv'),status.enabled?t('yes','Ja'):t('no','Nein')),
   statusItem(t('provider_status_token','Token'),status.token_configured?t('configured','Konfiguriert'):t('not_configured','Nicht konfiguriert')),
   statusItem(t('provider_status_connection','Verbindung'),status.connected?t('connected','Verbunden'):(status.error||t('not_connected','Nicht verbunden')))
  ];
  if(provider==='music-assistant'&&status.player_id)rows.push(statusItem(t('music_assistant_player','Wiedergabe-Ziel in Music Assistant'),status.player_id));
  if(provider==='jellyfin'&&status.user)rows.push(statusItem(t('jellyfin_user','Jellyfin-Benutzer'),status.user));
  state.replaceChildren(...rows);
  return status
 }catch(error){
  state.replaceChildren(statusItem(t('provider_status_connection','Verbindung'),error.message||t('unavailable','Nicht verfügbar')));
  return null
 }
}
async function saveExternalProviderToken(provider){
 if(!authState.protected){message(t('admin_password_required_for_credentials','Zum Ändern von Zugangsdaten muss zuerst ein Admin-Passwort eingerichtet werden.'),true);return}
 const input=$(provider+'-token');if(!input)return;
 const token=input.value.trim();if(!token){message(t('provider_token_required','Bitte zuerst einen Token eintragen.'),true);return}
 const button=$(provider+'-save-token');if(button)button.disabled=true;
 try{
  await request('/api/admin/external/'+provider+'/token',{method:'PUT',body:JSON.stringify({token})});
  input.value='';adminOwnSaved(provider+'-save-token');message(t('provider_token_saved','Token gespeichert.'));await loadExternalProviderStatus(provider);
  return true;
 }catch(error){message(error.message,true);return false}
 finally{if(button)button.disabled=false}
}
async function removeExternalProviderToken(provider){
 if(!authState.protected){message(t('admin_password_required_for_credentials','Zum Ändern von Zugangsdaten muss zuerst ein Admin-Passwort eingerichtet werden.'),true);return}
 if(!window.confirm(t('provider_remove_token_confirm','Gespeicherten Token wirklich löschen?')))return;
 const button=$(provider+'-remove-token');if(button)button.disabled=true;
 try{
  await request('/api/admin/external/'+provider+'/token',{method:'DELETE'});
  message(t('provider_token_removed','Token gelöscht.'));await loadExternalProviderStatus(provider)
 }catch(error){message(error.message,true)}
 finally{if(button)button.disabled=false}
}
async function loadMusicAssistantPlayers(silent=false){
 const select=field('music_assistant_player_id');if(!select)return;
 const cfg=settings?.providers?.music_assistant||{};
 const sendspin=settings?.services?.sendspin||{};
 const configured=cfg.player_id||select.value||'';
 const populateBase=()=>{
  select.replaceChildren(new Option(t('music_assistant_no_target','Kein Ziel ausgewählt'),''));
  if(sendspin.enabled||configured==='@mupibox'){
   const local=new Option(t('music_assistant_this_box','Diese MuPiBox (Sendspin)'),'@mupibox');
   if(!sendspin.enabled)local.textContent+=' · '+t('disabled','Deaktiviert');
   select.append(local)
  }
 };
 if(!cfg.enabled||!(cfg.server_url||'').trim()){
  populateBase();
  if(configured&&!Array.from(select.options).some(o=>o.value===configured)){const option=new Option(configured,configured);select.append(option)}
  select.value=configured;return
 }
 try{
  const data=await request('/api/admin/external/music-assistant/players');
  populateBase();
  (data.items||[]).forEach(item=>{
   if(item.local&&sendspin.enabled)return;
   const option=document.createElement('option');option.value=item.id;option.textContent=(item.name||item.id)+(item.available===false?' · '+t('unavailable','Nicht verfügbar'):'');select.append(option)
  });
  if(configured&&!Array.from(select.options).some(o=>o.value===configured)){const option=document.createElement('option');option.value=configured;option.textContent=configured;select.append(option)}
  select.value=configured
 }catch(error){if(!silent)message(error.message,true)}
}
async function loadJellyfinUsers(){
 const select=field('jellyfin_user_id');if(!select)return;
 const cfg=settings?.providers?.jellyfin||{};
 const configured=cfg.user_id||select.value||'';
 if(!cfg.enabled||!(cfg.server_url||'').trim())return;
 try{
  const data=await request('/api/admin/external/jellyfin/users');
  select.replaceChildren();
  const auto=document.createElement('option');auto.value='';auto.textContent=t('jellyfin_user_auto','Automatisch');select.append(auto);
  (data.items||[]).forEach(item=>{const option=document.createElement('option');option.value=item.id;option.textContent=item.name||item.id;select.append(option)});
  let selected=configured;
  if(!selected&&data.auth_mode==='api-key'&&(data.items||[]).length===1)selected=data.items[0].id;
  if(selected&&!Array.from(select.options).some(o=>o.value===selected)){const option=document.createElement('option');option.value=selected;option.textContent=selected;select.append(option)}
  select.value=selected
 }catch(error){/* provider/token may not be configured yet */}
}

async function loadJellyfinLibraries(){
 const select=field('jellyfin_library_id');if(!select)return;
 const configured=settings?.providers?.jellyfin?.library_id||select.value||'';
 try{
  const data=await request('/api/admin/external/jellyfin/libraries');
  select.replaceChildren();
  const all=document.createElement('option');all.value='';all.textContent=t('jellyfin_all_libraries','Alle sichtbaren Musikbibliotheken');select.append(all);
  (data.items||[]).forEach(item=>{const option=document.createElement('option');option.value=item.id;option.textContent=item.name||item.id;select.append(option)});
  if(configured&&!Array.from(select.options).some(o=>o.value===configured)){const option=document.createElement('option');option.value=configured;option.textContent=configured;select.append(option)}
  select.value=configured
 }catch(error){/* provider may not be configured yet */}
}
async function testExternalProvider(provider){
 const button=$(provider+'-test');if(button)button.disabled=true;
 try{
  await persistSettingsScope(provider,null,true);
  const tokenInput=$(provider+'-token');
  if(tokenInput?.value.trim()){
   await request('/api/admin/external/'+provider+'/token',{method:'PUT',body:JSON.stringify({token:tokenInput.value.trim()})});
   tokenInput.value=''
  }
  if(provider==='jellyfin')await loadJellyfinUsers();
  const status=await request('/api/admin/external/'+provider+'/test',{method:'POST',body:'{}'});
  await loadExternalProviderStatus(provider);
  if(status.connected){
   message(t('provider_connection_ok','Verbindung erfolgreich.'));
   if(provider==='music-assistant')await loadMusicAssistantPlayers();
   if(provider==='jellyfin')await loadJellyfinLibraries()
  }else message(status.error||t('provider_connection_failed','Verbindung fehlgeschlagen.'),true)
 }catch(error){message(error.message,true)}
 finally{if(button)button.disabled=false}
}

const oauthRelayOrigin='https://app.mupibox.de';
let oauthPopup=null,spotifyOAuthState='',spotifyOAuthURL='';

function openOAuthPopup(url,name){
 if(!url)return null;
 try{
  if(oauthPopup&&!oauthPopup.closed)oauthPopup.close();
  const originToken=btoa(location.origin).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'');
  const popupName=String(name||'mupibox-oauth')+'|mupibox-oauth:'+originToken;
  oauthPopup=window.open(url,popupName,'popup=yes,width=560,height=760,resizable=yes,scrollbars=yes');
  if(oauthPopup)oauthPopup.focus();
  return oauthPopup
 }catch{return null}
}
function oauthRelayError(data){
 return data?.error_description||data?.error||t('oauth_relay_error','Anmeldung wurde nicht abgeschlossen.')
}

window.addEventListener('message',async event=>{
 if(event.origin!==oauthRelayOrigin)return;
 const data=event.data||{};
 if(data.type!=='mupibox-oauth-callback')return;
 if(data.provider==='spotify'){
  if(!spotifyOAuthState||data.state!==spotifyOAuthState)return;
  if(data.error){message(oauthRelayError(data),true);return}
  try{await finishSpotifyAuth(data.url)}
  catch(error){message(error.message,true)}
 }
});

let audibleStatus=null;
async function loadAudibleLibrary(){
 try{
  const data=await request('/api/admin/audible/library');
  audibleBooks=data.items||[];
  if(navigation&&navigation.categories)renderNavigation()
 }catch(error){
  audibleBooks=[]
 }
}
async function loadAudibleStatus(){
 try{
  const status=await request('/api/admin/audible/status');
  audibleStatus=status;
  const state=$('audible-status');if(!state)return;
  state.replaceChildren(
   statusItem(t('audible_status_helper','PoC-Helfer'),status.available?t('ready','Bereit'):t('unavailable','Nicht verfügbar')),
   statusItem(t('audible_status_account','Konto'),status.connected?t('audible_connected','Verbunden'):t('audible_not_connected','Nicht verbunden')),
   statusItem(t('audible_status_marketplace','Marketplace'),status.marketplace||'—'),
   statusItem(t('audible_status_playback','Wiedergabe'),status.playback_ready?t('ready','Bereit'):t('audible_metadata_only','Wiedergabe nicht verfügbar'))
  );
  $('audible-connect').disabled=!status.available;
  $('audible-connect').hidden=!!status.connected;
  $('audible-disconnect').hidden=!status.connected;
  $('audible-probe').disabled=!status.available||!status.connected;
  if(status.connected)$('audible-auth-flow').hidden=true;
  if(!status.available){
   $('audible-probe-result').hidden=true;
  }
 }catch(error){
  audibleStatus=null;
  const state=$('audible-status');if(state)state.replaceChildren(statusItem(t('audible_status_helper','PoC-Helfer'),t('unavailable','Nicht verfügbar')));
  $('audible-connect').disabled=true;$('audible-probe').disabled=true
 }
}
async function startAudibleAuth(){
 const button=$('audible-connect');button.disabled=true;
 try{
  await persistSettingsScope('audible',null,true);
  const result=await request('/api/admin/audible/auth/start',{method:'POST',body:'{}'});
  const loginURL=result.login_url||'';
  $('audible-authorize-link').href=loginURL;
  $('audible-authorize-link').textContent=t('audible_auth_open_link','Audible-Anmeldung erneut öffnen');
  $('audible-auth-paste').value='';
  $('audible-auth-flow').hidden=false;
  const popup=openOAuthPopup(loginURL,'mupibox-audible-auth');
  message(popup?t('audible_auth_started','Audible-Anmeldung geöffnet. Nach dem Login die finale Amazon-Adresse hier einfügen.'):t('oauth_popup_blocked','Popup blockiert. Öffne den angezeigten Anmeldelink manuell.'),!popup)
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
async function completeAudibleAuth(){
 const button=$('audible-auth-complete');button.disabled=true;
 try{
  const callbackURL=$('audible-auth-paste').value.trim();
  if(!callbackURL){message(t('audible_auth_callback_required','Bitte die abschließende Browser-Adresse einfügen.'),true);return}
  await request('/api/admin/audible/auth/complete',{method:'POST',body:JSON.stringify({callback_url:callbackURL})});
  $('audible-auth-flow').hidden=true;$('audible-auth-paste').value='';
  message(t('audible_connected_message','Audible-Konto verbunden.'));
  await loadAudibleStatus();await loadAudibleLibrary()
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
async function cancelAudibleAuth(){
 try{await request('/api/admin/audible/auth/cancel',{method:'POST',body:'{}'})}
 catch(error){/* session may already have ended */}
 if(oauthPopup&&!oauthPopup.closed)oauthPopup.close();
 $('audible-auth-flow').hidden=true;$('audible-auth-paste').value='';
 await loadAudibleStatus()
}
async function disconnectAudible(){
 if(!window.confirm(t('audible_disconnect_confirm','Audible-Verbindung trennen und das virtuelle MuPiBox-Gerät bei Audible abmelden?')))return;
 const button=$('audible-disconnect');button.disabled=true;
 try{
  await request('/api/admin/audible/auth/disconnect',{method:'POST',body:'{}'});
  $('audible-probe-result').hidden=true;audibleBooks=[];
  message(t('audible_disconnected_message','Audible-Konto getrennt.'));
  await loadAudibleStatus();renderNavigation()
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
function renderAudibleProbe(result){
 const box=$('audible-probe-result'),status=$('audible-probe-status'),sample=$('audible-probe-sample');
 if(!box||!status||!sample)return;
 const chapter=result.chapter_probe||{};
 status.replaceChildren(
  statusItem(t('audible_probe_library','Bibliothek'),String(result.library_count??0)+' '+t('audible_probe_books','Hörbücher')),
  statusItem(t('audible_probe_resume','Hörpositionen'),String(result.resume_count??0)),
  statusItem(t('audible_probe_chapters','Kapiteltest'),chapter.available?t('audible_probe_chapters_ok','Verfügbar ({n})').replace('{n}',chapter.count??0):t('audible_probe_chapters_unknown','Nicht bestätigt'))
 );
 sample.replaceChildren();
 (result.items||result.sample||[]).forEach(book=>{
  const row=document.createElement('div');row.className='audible-probe-book';
  const main=document.createElement('div');main.className='audible-probe-main';
  const title=document.createElement('strong');title.textContent=book.title||book.asin||'Audible';
  const meta=document.createElement('small');
  const author=(book.authors||[]).join(', ');
  const narrator=(book.narrators||[]).join(', ');
  meta.textContent=[author,narrator? t('audible_narrator','Sprecher')+': '+narrator:''].filter(Boolean).join(' · ');
  main.append(title,meta);
  if(book.cover){
   const image=document.createElement('img');image.src=book.cover;image.alt='';image.loading='lazy';image.className='provider-probe-cover';row.append(image)
  }
  row.append(main);sample.append(row)
 });
 box.hidden=false
}
async function probeAudible(){
 const button=$('audible-probe');button.disabled=true;
 try{
  const result=await request('/api/admin/audible/probe',{method:'POST',body:'{}'});
  audibleBooks=result.items||result.sample||audibleBooks;renderAudibleProbe(result);renderNavigation();
  message(t('audible_probe_complete','Audible-Bibliothek erfolgreich geprüft.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}

function soloistUpdateStateLabel(state){
 const labels={
  waiting:t('spotify_soloist_update_waiting','Automatik wartet'),
  deferred_playing:t('spotify_soloist_update_deferred_playing','Wiedergabe aktiv · später erneut'),
  update_window:t('spotify_soloist_update_window','Update-Fenster erreicht'),
  checking:t('spotify_soloist_update_checking','Prüfe Spotify …'),
  updating:t('spotify_soloist_update_updating','Installiere Update …'),
  updated:t('spotify_soloist_update_updated','Automatisch aktualisiert'),
  up_to_date:t('spotify_soloist_update_current','Aktuell'),
  failed:t('spotify_soloist_update_failed','Fehler'),
  not_installed:t('spotify_soloist_update_not_installed','Nicht installiert')
 };
 return labels[state]||state||'—'
}
function renderSoloistUpdateStatus(update){
 const box=$('spotify-soloist-update-status'),button=$('spotify-soloist-update-now');
 if(!box||!button)return;
 update=update||{};
 const remaining=Number.isFinite(Number(update.days_remaining))?String(update.days_remaining):'—';
 const expiry=update.expires_at?fmtUntil(update.expires_at):'—';
 const version=(update.version||'').replace(/^soloist\s+/i,'')||'—';
 box.replaceChildren(
  statusItem(t('spotify_soloist_update_version','Installierte Version'),version),
  statusItem(t('spotify_soloist_update_remaining','Restlaufzeit'),update.installed?t('spotify_soloist_update_days','{n} Tage').replace('{n}',remaining):'—'),
  statusItem(t('spotify_soloist_update_expires','Läuft ab'),expiry),
  statusItem(t('spotify_soloist_update_auto','Auto-Update'),update.auto_update?t('spotify_soloist_update_auto_active','Aktiv · automatisch ab {n} Tagen Restlaufzeit').replace('{n}',update.auto_window_days||14):t('no','Nein')),
  statusItem(t('spotify_soloist_update_state','Update-Status'),soloistUpdateStateLabel(update.state)),
  statusItem(t('spotify_soloist_update_last_check','Letzte Prüfung'),update.last_check?fmtUntil(update.last_check):'—')
 );
 if(update.message){
  const note=document.createElement('p');note.className=update.state==='failed'?'warning-inline':'hint';note.textContent=update.message;box.append(note)
 }
 button.disabled=!update.installed||update.state==='checking'||update.state==='updating'
}
let spotifySyncBusy=false,spotifySyncRevision='',spotifySyncPrune=false;
async function loadSpotifySyncConflicts(disabled){
 const root=$('spotify-sync-conflicts');
 root.replaceChildren();
 const data=await request('/api/admin/spotify/smart-sync/conflicts');
 showSpotifyOrphans(data.orphans||[],disabled);
 for(const conflict of data.conflicts||[]){
  const row=document.createElement('div'),desc=document.createElement('p'),controls=document.createElement('div');
  desc.textContent=(conflict.exists?conflict.current_title+' ('+conflict.current_row+')':t('spotify_sync_deleted','Deleted media'))+' → '+conflict.desired_title+' ('+conflict.desired_row+')'+(conflict.ignored?' · '+t('spotify_sync_ignored','Ignored'):'');
  controls.className='toolbar';
  const actions=conflict.exists?['adopt','ignore']:['restore','ignore'];
  for(const action of actions){
   if(action==='ignore'&&conflict.ignored)continue;
   const btn=document.createElement('button');btn.type='button';
   btn.textContent=t('spotify_sync_'+action,action);btn.disabled=disabled;
   btn.onclick=async()=>{
    if(spotifySyncBusy||!window.confirm(t('spotify_sync_'+action,action)+'? '+conflict.desired_title))return;
    spotifySyncBusy=true;
    for(const b of root.querySelectorAll('button'))b.disabled=true;
    try{
     await request('/api/admin/spotify/smart-sync/conflicts',{method:'POST',body:JSON.stringify({id:conflict.id,revision:conflict.revision,action})});
     await loadSpotifySmartSync(false);
    }catch(e){$('spotify-sync-status').textContent=e.message;for(const b of root.querySelectorAll('button'))b.disabled=disabled}
    finally{spotifySyncBusy=false}
   };
   controls.append(btn)
  }
  row.append(desc,controls);root.append(row)
 }
}
async function loadSpotifySmartSync(fill=true){
 if(!authState.protected||!authState.authenticated)return;
 const out=$('spotify-sync-status');
 try{
  const data=await request('/api/admin/spotify/smart-sync');
  if(fill){
   const cfg=data.config||{},nav=await request('/api/admin/navigation'),select=$('spotify-sync-row');
   select.replaceChildren();
   const audio=$('spotify-sync-audiobook-row'),inherit=document.createElement('option');
   inherit.value='';inherit.textContent=t('spotify_sync_same_row','Same destination');audio.replaceChildren(inherit);
   for(const category of nav.categories||[])for(const row of category.rows||[]){
    if(row.provider!=='spotify')continue;
    const o=document.createElement('option');o.value=row.id;o.textContent=(category.labels?.[locale]||category.id)+' / '+(row.labels?.[locale]||row.id);select.append(o);audio.append(o.cloneNode(true))
   }
   audio.value=cfg.audiobook_row_id||'';
   $('spotify-sync-explicit-ids').value=cfg.explicit_ids||'';
   $('spotify-sync-pinned-albums').value=cfg.pinned_albums||'';
   $('spotify-sync-artist-subscriptions').value=cfg.artist_subscriptions||'';
   spotifySyncPrune=!!cfg.prune_managed;spotifySyncRevision=data.revision||'';
   $('spotify-sync-enabled').checked=!!cfg.enabled;$('spotify-sync-prefix').value=cfg.prefix||'MuPiBox';
   $('spotify-sync-interval').value=cfg.interval_minutes||60;$('spotify-sync-albums').checked=!!cfg.import_albums;
   if(cfg.row_id)select.value=cfg.row_id;
   // The fields now show what the box has stored.
   adminOwnSaved('spotify-sync-save');
  }
  const st=data.state||{},lines=[data.running?'Smart Sync: …':'Smart Sync: '+(st.status||'—')];
  if(st.last_run)lines.push(new Date(st.last_run).toLocaleString());
  if(st.retry_at)lines.push('↻ '+new Date(st.retry_at).toLocaleString());
  if(st.status==='completed'){lines.push(t('spotify_sync_added','New / existing')+': '+st.added+' / '+st.existing);lines.push(t('spotify_sync_changes','Updated / removed / conflicts')+': '+(st.updated||0)+' / '+(st.removed||0)+' / '+(st.conflicts||0))}
  if(st.subscriptions)lines.push(t('spotify_sync_subscription_count','Subscriptions')+': '+st.subscriptions);
  for(const p of st.playlists||[])lines.push(p.name+' · '+p.items);
  if(st.missing?.length)lines.push(t('spotify_sync_missing','Nicht mehr erreichbar: {list}').replace('{list}',st.missing.join(', ')));
  out.textContent=lines.join('\n');
  $('spotify-sync-save').disabled=false;
  $('spotify-sync-run').disabled=!!data.running||!data.config?.enabled;
  await loadSpotifySubscriptions();
  await loadSpotifySyncConflicts(!!data.running||!data.config?.enabled||st.status!=='completed');
 }catch(e){out.textContent=e.message}
}
$('spotify-sync-refresh').onclick=()=>loadSpotifySmartSync(false);
async function saveSpotifySmartSync(){
 if(spotifySyncBusy)return false;spotifySyncBusy=true;
 try{
  const cfg={pinned_albums:$('spotify-sync-pinned-albums').value.trim().split(/\s+/).filter(Boolean).join(' '),artist_subscriptions:$('spotify-sync-artist-subscriptions').value.trim(),prune_managed:spotifySyncPrune,audiobook_row_id:$('spotify-sync-audiobook-row').value,explicit_ids:$('spotify-sync-explicit-ids').value.trim().split(/\s+/).filter(Boolean).join(' '),enabled:$('spotify-sync-enabled').checked,prefix:$('spotify-sync-prefix').value.trim(),row_id:$('spotify-sync-row').value,interval_minutes:Number($('spotify-sync-interval').value),import_albums:$('spotify-sync-albums').checked};
  await request('/api/admin/spotify/smart-sync',{method:'PUT',headers:spotifySyncRevision?{'If-Match':spotifySyncRevision}:{},body:JSON.stringify(cfg)});
  adminOwnSaved('spotify-sync-save');
  await loadSpotifySmartSync();
  return true;
 }catch(e){
  // A card changed the settings meanwhile: show them, then say why.
  if(e.status===409)await loadSpotifySmartSync();
  $('spotify-sync-status').textContent=e.message;
  return false;
 }finally{spotifySyncBusy=false}
}
$('spotify-sync-save').onclick=saveSpotifySmartSync;
$('spotify-sync-run').onclick=async()=>{
 if(spotifySyncBusy)return;spotifySyncBusy=true;
 try{await request('/api/admin/spotify/smart-sync/run',{method:'POST',body:'{}'});await loadSpotifySmartSync(false)}
 catch(e){$('spotify-sync-status').textContent=e.message}finally{spotifySyncBusy=false}
};
function syncSpotifyTermsFields(){
 const allowed=field('spotify_terms_accepted').checked;
 const saved=settings?.providers?.spotify;
 field('spotify_enabled').disabled=!allowed;
 $('spotify-terms-required').hidden=allowed&&saved?.terms_accepted===true&&saved?.enabled===true;
 $('spotify-connect').disabled=!allowed||saved?.terms_accepted!==true||saved?.enabled!==true;
}
field('spotify_terms_accepted').addEventListener('change',syncSpotifyTermsFields);
async function loadSpotifyAuthStatus(){
 if($('spotify-password-warning'))$('spotify-password-warning').hidden=!!authState.protected;
 try{
  const status=await request('/api/admin/spotify/status');
  const reauth=!!status.reauthorization_required;
  $('spotify-redirect-uri').textContent=status.redirect_uri||'';
  // A stored secret is never sent back: the empty field says it exists.
  $('spotify-client-secret').placeholder=status.client_secret_configured?t('spotify_client_secret_placeholder_set','•••••••• hinterlegt – zum Ändern neu eingeben'):'';
  const authBox=$('spotify-auth-status');
  authBox.replaceChildren(
   statusItem(t('spotify_configured','Web-API konfiguriert'),status.configured?t('yes','Ja'):t('no','Nein')),
   statusItem(t('spotify_connected','Konto verbunden'),status.connected?t('yes','Ja'):t('no','Nein')),
   statusItem(
    t('spotify_playback_permission','Playback-Berechtigung'),
    !status.connected?'—':status.playback_scopes_granted?t('spotify_playback_permission_ok','Aktuell'):t('spotify_playback_permission_reconnect','Erneut verbinden')
   ),
   statusItem(t('spotify_client_secret_status','Client Secret'),status.client_secret_configured?t('spotify_client_secret_set','Hinterlegt – keine 6-Monats-Grenze'):t('spotify_client_secret_missing','Nicht hinterlegt')),
   ...(status.authorization_expires_at&&!status.client_secret_configured?[statusItem(t('spotify_authorization_until','Konto-Anmeldung gültig bis'),formatReleaseDate(status.authorization_expires_at))]:[]),
   statusItem(t('spotify_soloist_key_configured','Soloist API Key'),status.soloist_key_configured?t('yes','Ja'):t('no','Nein')),
   statusItem(t('spotify_session','Wiedergabe auf der Box'),!status.enabled?t('disabled','Deaktiviert'):status.session_ready?t('spotify_session_ready','Bereit'):t('spotify_session_waiting','Wartet auf Spotify-App'))
  );
  if(status.enabled&&status.connected&&!status.session_ready){
   const hint=document.createElement('p');
   hint.className='hint';
   hint.textContent=t('spotify_session_hint','Bis die Box eine Spotify-Sitzung hat, bleiben Spotify-Cover auf dem Display grau. Öffne die Spotify-App im selben WLAN und wähle die Box einmal als Wiedergabegerät aus. Ein neu gespeicherter Soloist-Schlüssel wirkt erst nach einem Neustart.');
   authBox.append(hint);
  }
  // Spotify ends the account authorization after six months; without a
  // client secret the catalog stops then. Warn two weeks ahead.
  if(status.authorization_expires_at&&!status.client_secret_configured&&new Date(status.authorization_expires_at)-Date.now()<14*864e5){
   const warning=document.createElement('p');
   warning.className='warning-inline';
   warning.textContent=t('spotify_authorization_expiring','Spotify beendet die Konto-Anmeldung bald. Trage das Client Secret ein (dann entfällt die Grenze) oder verbinde Spotify danach neu.');
   authBox.append(warning);
  }
  if(reauth){
   const warning=document.createElement('p');
   warning.className='warning-inline';
   warning.textContent=t('spotify_reconnect_notice','Spotify erneut verbinden – zusätzliche Berechtigung erforderlich. Danach kann die MuPiBox den ersten Spotify-Titel nach einem Neustart selbstständig aktivieren.');
   authBox.append(warning);
  }
  renderSoloistUpdateStatus(status.soloist_update);
  const connect=$('spotify-connect');
  syncSpotifyTermsFields();
  connect.hidden=!!status.connected&&!reauth;
  connect.textContent=reauth?t('spotify_reconnect','Spotify erneut verbinden'):t('spotify_connect','Spotify verbinden');
  $('spotify-disconnect').hidden=!status.connected;
  if(status.connected)$('spotify-auth-flow').hidden=true;
 }catch(error){message(error.message,true)}
}
let spotifyLimitTimer=null;
function fmtUntil(iso){try{return new Date(iso).toLocaleString()}catch(e){return iso}}
async function loadSpotifyLimits(fillInputs=true){
 try{
  const v=await request('/api/admin/spotify/limits');
  const l=v.limits,u=v.usage;
  const items=[
   statusItem(t('spotify_limit_st_state','Status'),v.spotify_blocked_until?t('spotify_limit_blocked_spotify','Von Spotify gesperrt bis {t}').replace('{t}',fmtUntil(v.spotify_blocked_until)):v.local_blocked_until?t('spotify_limit_blocked_local','Limit erreicht, weiter ab {t}').replace('{t}',fmtUntil(v.local_blocked_until)):t('spotify_limit_ok','Anfragen möglich')),
   statusItem(t('spotify_limit_st_hour','Letzte Stunde'),u.hour+' / '+l.per_hour),
   statusItem(t('spotify_limit_st_day','Letzte 24 Stunden'),u.day+' / '+l.per_day),
   // what spent the budget, and whether the embed pages answer (they carry
   // the album and playlist track lists)
   statusItem(t('spotify_limit_st_causes','Davon'),t('spotify_limit_cause_text','Antippen {tap} · Hintergrund {bg} · Vorladen {pre}').replace('{tap}',u.day_by_cause?.tap||0).replace('{bg}',u.day_by_cause?.background||0).replace('{pre}',u.day_by_cause?.preload||0)),
   statusItem(t('spotify_limit_st_embed','Embed-Seiten'),v.metadata?.source==='api'?t('spotify_limit_embed_off','Aus (nur Web API)'):v.metadata?.blocked_until?t('spotify_limit_embed_paused','Pausiert bis {t}').replace('{t}',fmtUntil(v.metadata.blocked_until))+(v.metadata.last_error?' · '+v.metadata.last_error:''):t('spotify_limit_embed_active','Aktiv · {n} Seiten in der letzten Stunde').replace('{n}',v.metadata?.requests_hour||0)),
   statusItem(t('spotify_limit_st_last','Letzte Spotify-Sperre'),v.last_limit?t('spotify_limit_last_text','nach {h} Anfragen in der Stunde ({w} in 30 s), {d} in 24 h').replace('{h}',v.last_limit.hour).replace('{w}',v.last_limit.window).replace('{d}',v.last_limit.day):t('spotify_limit_none','keine'))
  ];
  $('spotify-limit-status').replaceChildren(...items);
 }catch(error){/* web api not configured yet */}
}
async function loadSpotifyPreload(){
 try{
  const p=await request('/api/admin/spotify/preload');
  const bar=$('spotify-preload-bar'),status=$('spotify-preload-status');
  $('spotify-preload-tracks').disabled=p.running;
  $('spotify-preload-cancel').hidden=!p.running;
  if(!p.phase){bar.hidden=true;status.textContent='';return}
  const doneUnits=p.artists_done+p.tracks_done,totalUnits=p.artists_total+p.tracks_total;
  bar.hidden=false;bar.value=totalUnits?Math.round(100*doneUnits/totalUnits):0;
  let text;
  if(p.running){
   const left=Math.max(0,p.estimated_requests-p.requests);
   const eta=Math.round(left*(p.pace_ms||1500)/60000);
   text=(p.phase==='tracks'?t('spotify_preload_phase_tracks','Titellisten {a}/{b}'):t('spotify_preload_phase_albums','Album-Listen: Künstler {a}/{b}')).replace('{a}',p.phase==='tracks'?p.tracks_done:p.artists_done).replace('{b}',p.phase==='tracks'?p.tracks_total:p.artists_total)+(p.current?' · '+p.current:'')+' · '+(p.internal?t('spotify_preload_internal','{n} Listen über go-librespot')+' · ':'').replace('{n}',p.internal)+(p.embed?t('spotify_preload_embed','{n} Listen über Embed-Seiten')+' · ':'').replace('{n}',p.embed)+t('spotify_preload_requests','{n} Abrufe (geschätzt noch ca. {m}, etwa {e} Min.)').replace('{n}',p.requests).replace('{m}',left).replace('{e}',eta);
  }else{
   text=(p.phase==='done'?t('spotify_preload_done','Fertig: {n} Abrufe, {a} Alben geladen.'):t('spotify_preload_stopped','Angehalten nach {n} Abrufen ({a} Alben geladen).')).replace('{n}',p.requests).replace('{a}',p.albums_loaded)+(p.internal?' '+t('spotify_preload_internal','{n} Listen über go-librespot').replace('{n}',p.internal)+'.':'')+(p.embed?' '+t('spotify_preload_embed','{n} Listen über Embed-Seiten').replace('{n}',p.embed)+'.':'')+(p.message?' '+p.message:'')+(p.errors?' '+t('spotify_preload_errors','{n} Fehler.').replace('{n}',p.errors):'');
  }
  status.textContent=text;
 }catch(e){/* not available */}
}
async function startSpotifyPreload(level){
 try{await request('/api/admin/spotify/preload',{method:'POST',body:JSON.stringify({level})});loadSpotifyPreload()}
 catch(e){message(e.message,true)}
}
function startSpotifyLimitPolling(){
 loadSpotifyLimits(true);loadSpotifyPreload();
 if(spotifyLimitTimer)return;
 spotifyLimitTimer=setInterval(()=>{const view=document.querySelector('[data-admin-view="providers"]');if(!view||view.hidden){clearInterval(spotifyLimitTimer);spotifyLimitTimer=null;return}loadSpotifyLimits(false);loadSpotifyPreload()},3000);
}
async function saveSpotifyClientID(){
 if(!authState.protected){message(t('admin_password_required_for_credentials','Zum Ändern von Zugangsdaten muss zuerst ein Admin-Passwort eingerichtet werden.'),true);return}
 const button=$('spotify-save-client-id');button.disabled=true;
 try{
  const clientID=$('spotify-client-id').value.trim();
  await request('/api/admin/spotify/client-id',{method:'PUT',body:JSON.stringify({client_id:clientID})});
  if(settings)settings.providers={...(settings.providers||{}),spotify:{...(settings.providers?.spotify||{}),client_id:clientID}};
  adminOwnSaved('spotify-save-client-id');
  message(t('saved','Gespeichert.'));
  await loadSpotifyAuthStatus();
  return true;
 }catch(error){message(error.message,true);return false}finally{button.disabled=false}
}
async function saveSpotifyClientSecret(){
 if(!authState.protected){message(t('admin_password_required_for_credentials','Zum Ändern von Zugangsdaten muss zuerst ein Admin-Passwort eingerichtet werden.'),true);return}
 const button=$('spotify-save-client-secret');button.disabled=true;
 try{
  const secret=$('spotify-client-secret').value.trim();
  const result=await request('/api/admin/spotify/client-secret',{method:'PUT',body:JSON.stringify({client_secret:secret})});
  $('spotify-client-secret').value='';
  adminOwnSaved('spotify-save-client-secret');
  message(result.configured?t('spotify_client_secret_saved','Client Secret gespeichert.'):t('spotify_client_secret_removed','Client Secret entfernt.'));
  await loadSpotifyAuthStatus();
  return true;
 }catch(error){message(error.message,true);return false}finally{button.disabled=false}
}
async function saveSpotifySoloistKey(){
 if(!authState.protected){message(t('admin_password_required_for_credentials','Zum Ändern von Zugangsdaten muss zuerst ein Admin-Passwort eingerichtet werden.'),true);return}
 const button=$('spotify-save-soloist-key');button.disabled=true;
 try{
  const apiKey=$('spotify-soloist-api-key').value.trim();
  await request('/api/admin/spotify/soloist-key',{method:'PUT',body:JSON.stringify({api_key:apiKey})});
  $('spotify-soloist-api-key').value='';
  adminOwnSaved('spotify-save-soloist-key');
  message(t('spotify_soloist_key_saved','Soloist API Key gespeichert. Neustart erforderlich.'));
  await loadSpotifyAuthStatus();
  return true;
 }catch(error){message(error.message,true);return false}finally{button.disabled=false}
}
let soloistUpdatePollTimer=null;
function pollSoloistUpdate(attempt=0){
 clearTimeout(soloistUpdatePollTimer);
 loadSpotifyAuthStatus();
 if(attempt<45)soloistUpdatePollTimer=setTimeout(()=>pollSoloistUpdate(attempt+1),2000)
}
async function updateSoloistNow(){
 const button=$('spotify-soloist-update-now');button.disabled=true;
 try{
  await request('/api/admin/spotify/soloist-update',{method:'POST',body:'{}'});
  message(t('spotify_soloist_update_started','Soloist-Prüfung wurde gestartet.'));
  pollSoloistUpdate()
 }catch(error){message(error.message,true);button.disabled=false}
}
async function startSpotifyAuth(){
 const button=$('spotify-connect');button.disabled=true;
 try{
  const result=await request('/api/admin/spotify/auth/start',{method:'POST'});
  spotifyOAuthState=result.state||'';
  spotifyOAuthURL=result.authorize_url||'';
  $('spotify-authorize-link').href=spotifyOAuthURL;
  $('spotify-authorize-link').textContent=t('spotify_auth_open_link','Spotify-Anmeldung erneut öffnen');
  $('spotify-auth-paste').value='';
  $('spotify-auth-flow').hidden=false;
  const popup=openOAuthPopup(spotifyOAuthURL,'mupibox-spotify-auth');
  message(popup?t('spotify_auth_started','Spotify-Anmeldung geöffnet. Nach der Freigabe kommt die Bestätigung automatisch zurück.'):t('oauth_popup_blocked','Popup blockiert. Öffne den angezeigten Anmeldelink manuell.'),!popup)
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
async function finishSpotifyAuth(pasted){
 pasted=(pasted||'').trim();
 if(!pasted)throw new Error(t('spotify_auth_callback_required','Bitte die Callback-Adresse einfügen.'));
 await request('/api/admin/spotify/auth/complete',{method:'POST',body:JSON.stringify({pasted})});
 spotifyOAuthState='';spotifyOAuthURL='';
 message(t('spotify_connected_message','Spotify-Konto verbunden.'));
 $('spotify-auth-flow').hidden=true;
 await loadSpotifyAuthStatus()
}
async function completeSpotifyAuth(){
 const button=$('spotify-auth-complete');button.disabled=true;
 try{await finishSpotifyAuth($('spotify-auth-paste').value)}
 catch(error){message(error.message,true)}finally{button.disabled=false}
}
async function disconnectSpotify(){
 const button=$('spotify-disconnect');button.disabled=true;
 try{
  await request('/api/admin/spotify/auth/disconnect',{method:'POST'});
  message(t('spotify_disconnected_message','Spotify-Konto getrennt.'));
  await loadSpotifyAuthStatus();
 }catch(error){message(error.message,true)}finally{button.disabled=false}
}
$('spotify-save-client-id').onclick=()=>queueSettingsMutation(saveSpotifyClientID);
$('spotify-authorize-link').onclick=event=>{event.preventDefault();openOAuthPopup(spotifyOAuthURL||event.currentTarget.href,'mupibox-spotify-auth')};
$('audible-authorize-link').onclick=event=>{event.preventDefault();openOAuthPopup(audibleOAuthURL||event.currentTarget.href,'mupibox-audible-auth')};
$('spotify-preload-tracks').onclick=()=>startSpotifyPreload('tracks');
$('spotify-preload-cancel').onclick=async()=>{try{await request('/api/admin/spotify/preload/cancel',{method:'POST',body:'{}'});loadSpotifyPreload()}catch(e){message(e.message,true)}};
$('spotify-save-soloist-key').onclick=saveSpotifySoloistKey;
$('spotify-save-client-secret').onclick=saveSpotifyClientSecret;
$('spotify-soloist-update-now').onclick=updateSoloistNow;
$('spotify-connect').onclick=startSpotifyAuth;
$('spotify-auth-complete').onclick=completeSpotifyAuth;
$('spotify-disconnect').onclick=disconnectSpotify;
$('ma-album-search-button').onclick=searchMAAlbumRules;
 $('ma-album-search').onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();searchMAAlbumRules()}};
 $('music-assistant-save-token').onclick=()=>saveExternalProviderToken('music-assistant');
$('music-assistant-remove-token').onclick=()=>removeExternalProviderToken('music-assistant');
$('music-assistant-test').onclick=()=>testExternalProvider('music-assistant');
$('sendspin-restart').onclick=restartSendspin;
$('jellyfin-save-token').onclick=()=>saveExternalProviderToken('jellyfin');
$('jellyfin-remove-token').onclick=()=>removeExternalProviderToken('jellyfin');
$('jellyfin-test').onclick=()=>testExternalProvider('jellyfin');
$('audible-connect').onclick=startAudibleAuth;
$('audible-auth-complete').onclick=completeAudibleAuth;
$('audible-auth-cancel').onclick=cancelAudibleAuth;
$('audible-disconnect').onclick=disconnectAudible;
$('audible-probe').onclick=probeAudible;

function syncMobileDashboardSettings(){
 const card=$('mobile-tts-card');
 if(card)card.hidden=!settings?.tts?.enabled;
 const name=$('mobile-box-name'),source=$('hostname-current');
 if(name&&source&&source.textContent&&source.textContent!=='—')name.textContent=source.textContent
}
function updateMobileNav(view,subview=''){
 let matched=false;
 document.querySelectorAll('#mobile-bottom-nav [data-mobile-route]').forEach(button=>{
  const [targetView,targetSubview='']=button.dataset.mobileRoute.split('/');
  const active=targetView===view&&(!targetSubview||targetSubview===subview);
  matched=matched||active;
  button.classList.toggle('active',active);
  button.setAttribute('aria-current',active?'page':'false')
 });
 document.querySelectorAll('#mobile-bottom-nav [data-mobile-more-open]').forEach(button=>button.classList.toggle('active',!matched))
}
function normalizedBoxVolumePercent(volume,max){
 const limit=Math.max(1,Number(max)||100);
 const raw=Math.max(0,Math.min(limit,Number(volume)||0));
 return Math.round(raw/limit*100)
}
function rawBoxVolumeFromPercent(percent,max){
 const limit=Math.max(1,Number(max)||100);
 const pct=Math.max(0,Math.min(100,Number(percent)||0));
 return Math.round(limit*pct/100)
}
// One controller instance serves desktop and mobile; the main admin views
// retain their existing settings and save behaviour.
// quickNow is the last /api/now-playing answer: one view of the local player
// and Spotify (cover from the box, title, artist/album, position).
let quickNow={source:'',state:'stopped'},quickNowAt=0,quickProgressTimer=null;
function formatPlaybackTime(ms){
 const total=Math.max(0,Math.floor((Number(ms)||0)/1000)),h=Math.floor(total/3600),m=Math.floor(total%3600/60),s=String(total%60).padStart(2,'0');
 return h?`${h}:${String(m).padStart(2,'0')}:${s}`:`${m}:${s}`
}
function renderQuickProgress(){
 const now=quickNow,box=$('quick-progress');if(!box)return;
 const duration=Number(now.duration_ms)||0,live=!!now.live;
 box.hidden=!now.source||(!live&&duration<=0);
 if(box.hidden)return;
 // A live broadcast has no finite track position. Backend snapshots may
 // advance 0–2 seconds between polls and then reset, so a ticking elapsed
 // clock/seek bar misleadingly suggests interrupted playback.
 box.classList.toggle('quick-progress-live',live);
 if(live){
  $('quick-progress-position').textContent='';
  $('quick-progress-duration').textContent=t('quick_live','Live');
  $('quick-progress-fill').style.width='0%';
  return;
 }
 let position=Number(now.position_ms)||0;
 if(now.state==='playing')position+=Date.now()-quickNowAt;
 if(duration>0)position=Math.min(position,duration);
 $('quick-progress-position').textContent=formatPlaybackTime(position);
 $('quick-progress-duration').textContent=live?t('quick_live','Live'):formatPlaybackTime(duration);
 $('quick-progress-fill').style.width=live?'100%':`${Math.round(position/duration*1000)/10}%`
}
function updateQuickPlaybackStatus(now){
 quickNow=now||{source:'',state:'stopped'};quickNowAt=Date.now();
 const available=!!quickNow.source,playing=quickNow.state==='playing';
 const playback=$('quick-playback-state');if(playback){playback.textContent=available?(quickNow.title||'—'):t('admin_playback_idle','Bereit');playback.title=playback.textContent}
 const block=$('quick-now');if(block)block.hidden=!available;
 const cover=$('quick-cover');
 if(cover){
  cover.hidden=!quickNow.cover;
  if(quickNow.cover&&cover.getAttribute('src')!==quickNow.cover)cover.src=quickNow.cover
 }
 const meta=$('quick-now-meta');if(meta){meta.textContent=[quickNow.artist,quickNow.album].filter(Boolean).join(' · ');meta.title=meta.textContent}
 const source=$('quick-now-source');if(source)source.textContent=quickNow.source==='spotify'?'Spotify':(quickNow.live?t('quick_live','Live'):'');
 renderQuickProgress();
 clearInterval(quickProgressTimer);quickProgressTimer=playing?setInterval(renderQuickProgress,1000):null;
 for(const id of ['quick-previous','quick-next','quick-toggle']){
  const button=$(id);if(button)button.disabled=!available||(quickNow.live&&id!=='quick-toggle')
 }
 const play=$('quick-toggle'),glyph=$('quick-toggle-glyph');
 if(play){play.setAttribute('aria-label',playing?t('admin_pause_title','Pause'):t('admin_play_title','Wiedergabe starten'));play.title=play.getAttribute('aria-label')}
 if(glyph)glyph.setAttribute('d',playing?'M7 5h4v14H7zm6 0h4v14h-4z':'m8 5 12 7-12 7z');
}
let quickTransportBusy=false;
async function sendQuickTransport(action){
 if(quickTransportBusy)return;
 const button=$('quick-'+(action==='toggle'?'toggle':action==='previous'?'previous':'next'));
 if(!button||button.disabled)return;
 quickTransportBusy=true;
 for(const id of ['quick-previous','quick-next','quick-toggle'])$(id).disabled=true;
 try{
  // Spotify runs in its own player; local media, radio, podcasts and
  // Audible go through the box player.
  if(quickNow.source==='spotify'){
   const spotifyAction=action==='toggle'?(quickNow.state==='playing'?'pause':'resume'):action;
   await request('/api/spotify/command',{method:'POST',body:JSON.stringify({action:spotifyAction})})
  }else{
   await request('/api/command',{method:'POST',body:JSON.stringify({action})})
  }
 }catch(error){message(error.message,true)}
 finally{quickTransportBusy=false;void refreshMobileDashboard(true)}
}
function stepQuickVolume(delta){
 const slider=$('mobile-volume');if(!slider)return;
 const value=Math.max(0,Math.min(100,Number(slider.value||0)+delta));
 slider.value=String(value);$('mobile-volume-value').textContent=String(value);
 void setMobileVolume(value)
}
// Diagnostics are intentionally read-only. Reuse the Admin's authoritative
// hardware probes; never infer a connected battery from a configuration toggle,
// nor a running fan from a configured GPIO pin. A failed probe does not render
// stale values as if they were live.
let quickDiagnosticsLoading=false,quickDiagnosticsGeneration=0;
function quickMetric(value,digits=1,unit=''){
 if(value===null||value===undefined||value==='')return '—';
 const n=Number(value);
 return Number.isFinite(n)?n.toFixed(digits)+(unit?' '+unit:''):'—'
}
function renderQuickSystemMetrics(data){
 const item=(id,text)=>{const el=$(id);if(el)el.textContent=text};
 if(!data){
  for(const id of ['quick-cpu-temp','quick-cpu-load','quick-ram','quick-disk','quick-uptime'])item(id,'—');
  return
 }
 const cpu=Number(data.temperature_c);
 item('quick-cpu-temp',Number.isFinite(cpu)&&cpu>0?quickMetric(cpu,1,'°C'):'—');
 item('quick-cpu-load',quickMetric(data.cpu_percent,1,'%'));
 item('quick-ram',quickMetric(data.ram_percent,1,'%'));
 item('quick-disk',quickMetric(data.disk_percent,1,'%'));
 const uptime=Number(data.uptime_seconds);
 item('quick-uptime',Number.isFinite(uptime)&&uptime>=0?formatUptime(uptime):'—')
}
function renderQuickBatteryStatus(status){
 const visible=status?.enabled===true&&status.hardware_available===true&&status.battery_present===true;
 $('quick-battery-card').hidden=!visible;
 if(!visible)return;
 const pct=status.battery_percent;
 const number=typeof pct==='number'&&Number.isFinite(pct)?Math.max(0,Math.min(100,pct)):null;
 $('quick-battery-percent').textContent=number===null?'—':Math.round(number)+' %';
 const bar=$('quick-battery-bar');
 bar.hidden=number===null;
 if(number!==null)bar.value=number;
 const label=status.charging?t('quick_battery_charging','Lädt'):status.external_power?t('quick_battery_mains','Netzbetrieb'):t('quick_battery_discharge','Akkubetrieb');
 $('quick-battery-state').textContent=label;
 $('quick-battery-power').textContent=status.external_power?t('yes','Ja'):t('no','Nein');
 $('quick-battery-voltage').textContent=status.battery_voltage_mv?quickMetric(status.battery_voltage_mv/1000,2,'V'):'—';
 $('quick-battery-current').textContent=quickMetric(status.battery_current_ma,0,'mA');
 const hasTemp=status.temperature_c!==null&&status.temperature_c!==undefined&&Number.isFinite(Number(status.temperature_c));
 $('quick-hat-temp-row').hidden=!hasTemp;
 if(hasTemp)$('quick-hat-temp').textContent=quickMetric(status.temperature_c,1,'°C');
 $('quick-battery-card').dataset.low=number!==null&&number<=15?'true':'false'
}
function renderQuickFanStatus(status){
 // "running" confirms the manager is active. If a fan was explicitly
 // configured but its manager is down, show that failure instead of hiding it.
 // There is no hardware auto-discovery for bare GPIO-attached fans.
 const visible=status?.running===true||settings?.fan?.enabled===true;
 $('quick-fan-card').hidden=!visible;
 if(!visible)return;
 const active=status?.running===true;
 const duty=active?Number(status.duty_percent):NaN;
 $('quick-fan-duty').textContent=Number.isFinite(duty)?Math.round(duty)+' %':'—';
 $('quick-fan-state').textContent=!active?t('quick_fan_inactive','Nicht aktiv'):Number.isFinite(duty)&&duty>0?t('quick_fan_running','Läuft'):t('quick_fan_idle','Bereit / aus');
 $('quick-fan-temperature').textContent=active?quickMetric(status.temperature_c,1,'°C'):'—';
 const error=String(status?.last_error||'').trim();
 $('quick-fan-error-row').hidden=!error;
 $('quick-fan-error').textContent=error
}
async function refreshQuickDiagnostics(){
 if(quickDiagnosticsLoading||!authState.authenticated||document.hidden||$('admin-quick-panel').hidden)return;
 quickDiagnosticsLoading=true;
 const generation=quickDiagnosticsGeneration;
 try{
  const settled=await Promise.allSettled([
   request('/api/admin/system/metrics'),
   request('/api/mupihat/status'),
   request('/api/admin/fan/status')
  ]);
  if(generation!==quickDiagnosticsGeneration||!authState.authenticated||$('admin-quick-panel').hidden)return;
  const [metrics,battery,fan]=settled;
  renderQuickSystemMetrics(metrics.status==='fulfilled'?metrics.value:null);
  renderQuickBatteryStatus(battery.status==='fulfilled'?battery.value:null);
  renderQuickFanStatus(fan.status==='fulfilled'?fan.value:null);
  const available=settled.some(item=>item.status==='fulfilled');
  $('quick-health-updated').textContent=available?t('quick_health_live','Live-Status'):t('quick_health_unavailable','Messwerte nicht erreichbar');
 }finally{quickDiagnosticsLoading=false}
}
let quickPowerPending=false;
async function quickPowerAction(action){
 if(quickPowerPending)return;
 const reboot=action==='reboot';
 const question=reboot?t('reboot_confirm','MuPiBox jetzt neu starten?'):t('shutdown_confirm','MuPiBox jetzt sicher herunterfahren?');
 if(!window.confirm(question))return;
 quickPowerPending=true;
 for(const id of ['quick-reboot','quick-poweroff'])$(id).disabled=true;
 try{
  await request('/api/admin/system/power',{method:'POST',body:JSON.stringify({action})});
  message(reboot?t('reboot_scheduled','Neustart wurde ausgelöst.'):t('shutdown_scheduled','Herunterfahren wurde ausgelöst.'));
  $('quick-health-updated').textContent=t('quick_power_scheduled','Systemaktion gestartet');
 }catch(error){
  quickPowerPending=false;
  for(const id of ['quick-reboot','quick-poweroff'])$(id).disabled=false;
  message(error.message,true)
 }
}
function renderQuickAudioOutput(output){
 const name=$('quick-audio-output-name'),icon=$('quick-audio-output-icon');
 if(!name||!icon)return;
 const available=output?.available===true;
 name.textContent=available?output.name:t('audio_output_unavailable','Nicht erkannt');
 name.title=available?output.name:'';
 icon.textContent=available?({bluetooth:'BT',hdmi:'▣',usb:'USB',speaker:'◖'}[output.kind]||'◖'):'—';
}
let mobileRuntimeMaxVolume=100;
async function refreshMobileDashboard(silent=false){
 clearTimeout(mobileDashboardTimer);
 if(!authState.authenticated||$('admin-quick-panel').hidden||document.hidden)return;
 try{
  const [status,now,output]=await Promise.all([request('/api/status'),request('/api/now-playing'),request('/api/audio/output').catch(()=>null)]);
  renderQuickAudioOutput(output);
  const slider=$('mobile-volume'),value=$('mobile-volume-value'),max=$('mobile-volume-max');
  mobileRuntimeMaxVolume=Math.max(1,Number(status.max_volume??100));
  const volumePercent=normalizedBoxVolumePercent(status.volume??0,mobileRuntimeMaxVolume);
  if(slider&&document.activeElement!==slider){
   slider.max='100';
   slider.value=String(volumePercent)
  }
  if(value)value.textContent=String(volumePercent);
  if(max)max.textContent='100';
  updateQuickPlaybackStatus(now);
  const quickOnline=$('quick-box-status');if(quickOnline){quickOnline.textContent=t('mobile_box_online','Online');quickOnline.dataset.online='true'}
  const online=$('mobile-box-status');if(online)online.textContent=t('mobile_box_online','Online')
 }catch(error){
  renderQuickAudioOutput(null);
  const quickOnline=$('quick-box-status');if(quickOnline){quickOnline.textContent=t('mobile_box_offline','Nicht erreichbar');quickOnline.dataset.online='false'}
  for(const id of ['quick-previous','quick-next','quick-toggle'])$(id).disabled=true;
  clearInterval(quickProgressTimer);quickProgressTimer=null;
  const online=$('mobile-box-status');if(online)online.textContent=t('mobile_box_offline','Nicht erreichbar');
  if(!silent)message(error.message,true)
 }finally{
  if(authState.authenticated&&!$('admin-quick-panel').hidden&&!document.hidden)mobileDashboardTimer=setTimeout(()=>refreshMobileDashboard(true),2500)
 }
}
async function setMobileVolume(value){
 try{
  const raw=rawBoxVolumeFromPercent(value,mobileRuntimeMaxVolume);
  const status=await request('/api/command',{method:'POST',body:JSON.stringify({action:'volume',value:raw})});
  const max=Math.max(1,Number(status.max_volume??mobileRuntimeMaxVolume));
  mobileRuntimeMaxVolume=max;
  if($('mobile-volume-value'))$('mobile-volume-value').textContent=String(normalizedBoxVolumePercent(status.volume??raw,max))
 }catch(error){message(error.message,true);refreshMobileDashboard(true)}
}
async function sendMobileTTS(){
 const input=$('mobile-tts-text'),button=$('mobile-tts-send'),text=(input?.value||'').trim();
 if(!text)return;
 button.disabled=true;
 try{
  await request('/api/speak',{method:'POST',body:JSON.stringify({text})});
  input.value='';
  message(t('mobile_tts_sent','Nachricht wird auf der Box gesprochen.'))
 }catch(error){message(error.message,true)}
 finally{button.disabled=false}
}
function openMobileMore(){
 const sheet=$('mobile-more-sheet');if(!sheet)return;
 // A new opening starts at the top, regardless of where the drawer was last
 // scrolled. Any previous search filter must not hide all other groups.
 const search=$('mobile-more-search');if(search)search.value='';
 const list=sheet.querySelector('.mobile-more-list');if(list)list.scrollTop=0;
 // Show the active page's group on each opening, even after the user
 // explored a different group. Keep nested toggles independently reversible.
 const path=location.hash.replace(/^#/,'').split('/');
 mobileExpandedGroup=path[0]==='quick'?'':adminGroupForRoute(path[0],path[1]||'');
 if(!MOBILE_MENU_GROUPS.includes(mobileExpandedGroup))mobileExpandedGroup='';
 renderMobileMore();sheet.hidden=false;document.body.classList.add('mobile-sheet-open');
 if(list)list.scrollTop=0;
 document.querySelector('[data-mobile-more-open]')?.setAttribute('aria-expanded','true');
}
function closeMobileMore(){
 const sheet=$('mobile-more-sheet');if(!sheet)return;
 sheet.hidden=true;document.body.classList.remove('mobile-sheet-open');
 document.querySelector('[data-mobile-more-open]')?.setAttribute('aria-expanded','false');
}
function initMobileAdmin(){
 const onMediaChange=()=>{syncAdminPresentationTheme();if(!isMobileAdmin())closeMobileMore();if(authState.authenticated&&!$('admin-quick-panel').hidden&&!document.hidden)void refreshMobileDashboard(true)};
 if(mobileAdminMedia.addEventListener)mobileAdminMedia.addEventListener('change',onMediaChange);else mobileAdminMedia.addListener(onMediaChange);
 document.querySelectorAll('[data-mobile-route]').forEach(button=>button.addEventListener('click',()=>{
  closeMobileMore();
  const [view,subview='']=button.dataset.mobileRoute.split('/');
  navigateAdmin(view,subview||adminDefaultSubview(view))
 }));
 const mobileMenu=document.querySelector('#mobile-more-sheet .mobile-more-list');
 mobileMenu?.addEventListener('click',event=>{
  const link=event.target.closest('button[data-mobile-route]');
  if(!link||!mobileMenu.contains(link))return;
  const [view,subview='']=link.dataset.mobileRoute.split('/');
  closeMobileMore();navigateAdmin(view,subview||adminDefaultSubview(view));
 });
 $('mobile-more-search')?.addEventListener('input',renderMobileMore);
 document.querySelectorAll('[data-mobile-more-open]').forEach(button=>button.addEventListener('click',openMobileMore));
 document.querySelectorAll('[data-mobile-more-close]').forEach(button=>button.addEventListener('click',closeMobileMore));
 $('quick-reboot').addEventListener('click',()=>quickPowerAction('reboot'));
 $('quick-poweroff').addEventListener('click',()=>quickPowerAction('poweroff'));
 $('quick-previous').addEventListener('click',()=>sendQuickTransport('previous'));
 $('quick-toggle').addEventListener('click',()=>sendQuickTransport('toggle'));
 $('quick-next').addEventListener('click',()=>sendQuickTransport('next'));
 $('quick-volume-down').addEventListener('click',()=>stepQuickVolume(-(settings?.audio?.volume_step_percent||5)));
 $('quick-volume-up').addEventListener('click',()=>stepQuickVolume(settings?.audio?.volume_step_percent||5));
 document.addEventListener('visibilitychange',()=>{if(document.hidden)clearTimeout(mobileDashboardTimer);else if(authState.authenticated&&!$('admin-quick-panel').hidden){void refreshMobileDashboard(true);void refreshQuickDiagnostics()}});
 $('mobile-volume')?.addEventListener('input',event=>{if($('mobile-volume-value'))$('mobile-volume-value').textContent=event.target.value});
 $('mobile-volume')?.addEventListener('change',event=>setMobileVolume(event.target.value));
 $('mobile-tts-send')?.addEventListener('click',sendMobileTTS);
 $('mobile-tts-text')?.addEventListener('keydown',event=>{if((event.ctrlKey||event.metaKey)&&event.key==='Enter')sendMobileTTS()});
 syncAdminPresentationTheme()
}

initMobileAdmin();
if('serviceWorker' in navigator&&window.isSecureContext)window.addEventListener('load',()=>navigator.serviceWorker.register('/admin/sw.js',{scope:'/admin/',updateViaCache:'none'}).catch(()=>{}));

bootstrap();
setVisibleInterval(()=>{if(authState.authenticated)void checkQuickUpdateAvailability()},60*1000);
document.addEventListener('visibilitychange',()=>{if(!document.hidden&&authState.authenticated)void checkQuickUpdateAvailability()});
setInterval(()=>{
 const view=document.querySelector('[data-admin-view="navigation"]');
 if(!document.hidden&&authState.authenticated&&view&&!view.hidden)refreshContentStorage()
},15000);
let notificationTemplates=[];
function refreshNotificationSoundDescription(){
 const selected=field('notification_sound_id')?.value;
 const item=notificationTemplates.find(sound=>sound.id===selected);
 if($('notification-sound-description'))$('notification-sound-description').textContent=item?.description||'';
}
async function loadNotificationSounds(){
 const select=field('notification_sound_id');if(!select)return;
 const data=await request('/api/admin/notification-sounds');
 notificationTemplates=data.sounds||[];
 const previous=select.value||settings?.audio?.notification_sound_id||data.selected||'notification_bubble_pop';
 select.replaceChildren(...notificationTemplates.map(sound=>new Option(sound.name,sound.id)));
 if(notificationTemplates.some(sound=>sound.id===previous))select.value=previous;
 else if(notificationTemplates.some(sound=>sound.id===data.selected))select.value=data.selected;
 refreshNotificationSoundDescription();
}
async function previewNotificationSound(){
 const id=field('notification_sound_id')?.value;if(!id)return;
 const button=$('notification-sound-preview');button.disabled=true;
 try{await request('/api/admin/notification-sounds/preview',{method:'POST',body:JSON.stringify({id})})}
 catch(e){message('Vorschau fehlgeschlagen: '+e.message,true)}
 finally{button.disabled=false}
}
$('notification-sound-select')?.addEventListener('change',refreshNotificationSoundDescription);
$('notification-sound-preview')?.addEventListener('click',previewNotificationSound);
$('notification-sound-default')?.addEventListener('click',()=>{
 const select=field('notification_sound_id');if(!select)return;
 select.value='notification_bubble_pop';refreshNotificationSoundDescription();
 message('Original-Plopp ausgewählt. Bitte Audio-Einstellungen speichern.');
});
const eqHz=[60,120,250,500,1000,2000,4000,8000];
let eqProfiles={};
let eqActiveTarget='';
let eqLiveActive=false;
let eqPreviewTimer=null;
let eqPreviewChain=Promise.resolve();
const eqDb=value=>(Number(value)>0?'+':'')+Number(value)+' dB';
function eqHeadroomInfo(effectivePreamp,profile){
 const status=$('eq-safety-status');if(!status)return;
 if(!profile.enabled){status.textContent=t('eq_ready','Bereit – wird beim Aktivieren automatisch angewendet.');return}
 if(!Number.isFinite(Number(effectivePreamp))||effectivePreamp===null){
  status.textContent=t('eq_safety_calc','Die Pegelreserve wird automatisch berechnet.');return;
 }
 const reduction=Math.max(0,Number(profile.preamp)-Number(effectivePreamp));
 const level=Number(effectivePreamp).toFixed(1);
 status.textContent=reduction>.05?t('eq_reduction','Automatische Absenkung: −{reduction} dB · Effektiver Pegel: {level} dB').replace('{reduction}',reduction.toFixed(1)).replace('{level}',level):t('eq_no_reduction','Keine zusätzliche Absenkung nötig · Effektiver Pegel: {level} dB').replace('{level}',level);
}

function eqProfileFromControls(){
 return {
  enabled:$('eq-enabled').checked,
  preamp:Number($('eq-preamp').value),
  bands:[...document.querySelectorAll('#eq-bands input')].map(e=>Number(e.value))
 };
}
function eqShow(){
 const p=eqProfiles[$('eq-target').value]||{enabled:false,preamp:0,bands:[]};
 $('eq-enabled').checked=!!p.enabled;
 document.querySelectorAll('#eq-bands input').forEach((e,i)=>{e.value=p.bands?.[i]??0;e.closest('label').querySelector('output').textContent=eqDb(e.value)});
 $('eq-preamp').value=p.preamp??0;
 $('eq-preamp-value').textContent=eqDb(p.preamp??0);
 eqHeadroomInfo(null,p);
}
async function eqLoad(){
 const select=$('eq-target');if(!select)return;
 try{
  const data=await request('/api/admin/audio/equalizer');
  eqProfiles=data.profiles||{};
  eqActiveTarget=data.selected||'local';
  eqLiveActive=!!data.dsp_active;
  select.replaceChildren();
  (data.targets||[]).forEach(o=>select.add(new Option(o.name+' · '+o.subtitle,o.id)));
  if([...select.options].some(o=>o.value===data.selected))select.value=data.selected;
  eqShow();
  if(select.value===eqActiveTarget)eqHeadroomInfo(data.effective_preamp,eqProfileFromControls());
  $('eq-feedback').textContent=eqLiveActive?t('eq_active','Equalizer auf der Box aktiv – Live-Vorschau bereit.'):t('eq_off','Equalizer aktuell aus. Zum Aktivieren Profil speichern.');
 }catch(e){$('eq-feedback').textContent=String(e)}
}
function eqSchedulePreview(){
 clearTimeout(eqPreviewTimer);
 const target_id=$('eq-target').value;
 const profile=eqProfileFromControls();
 if(target_id!==eqActiveTarget||!eqLiveActive||!profile.enabled||!eqProfiles[target_id]?.enabled){
  $('eq-feedback').textContent=t('eq_pending','Änderungen werden nach „Profil speichern“ aktiv.');
  eqHeadroomInfo(null,profile);
  return;
 }
 $('eq-feedback').textContent=t('eq_preview_applying','Live-Vorschau wird übernommen …');
 eqHeadroomInfo(null,profile);
 eqPreviewTimer=setTimeout(()=>{
  eqPreviewChain=eqPreviewChain.catch(()=>{}).then(async()=>{
   const current=$('eq-target')?.value;
   if(current!==target_id)return;
   try{
    const result=await request('/api/admin/audio/equalizer/preview',{method:'POST',body:JSON.stringify({target_id,profile})});
    eqHeadroomInfo(result.effective_preamp,profile);
    $('eq-feedback').textContent=t('eq_preview_active','Live-Vorschau aktiv – noch nicht dauerhaft gespeichert.');
   }catch(error){$('eq-feedback').textContent=t('eq_preview_unavailable','Live-Vorschau nicht verfügbar: ')+error.message}
  });
 },150);
}
function eqSetup(){
 const el=$('eq-bands');if(!el)return;
 eqHz.forEach(hz=>{
  const label=document.createElement('label'),title=document.createElement('span'),track=document.createElement('div'),slider=document.createElement('input'),value=document.createElement('output');
  title.className='eq-frequency';
  title.textContent=hz>=1000?(hz/1000)+' kHz':hz+' Hz';
  track.className='eq-slider-track';
  slider.type='range';slider.min=-12;slider.max=12;slider.step=.5;slider.value=0;
  slider.setAttribute('aria-label',title.textContent);
  value.textContent='0 dB';
  slider.addEventListener('input',()=>{value.textContent=eqDb(slider.value);eqSchedulePreview()});
  track.append(slider);
  label.append(title,track,value);el.append(label);
 });
 $('eq-target').addEventListener('change',()=>{
  clearTimeout(eqPreviewTimer);
  eqShow();
  $('eq-feedback').textContent=t('eq_selected_profile','Profil des ausgewählten Geräts. Änderungen mit „Profil speichern“ übernehmen.');
 });
 $('eq-enabled').addEventListener('change',eqSchedulePreview);
 $('eq-preamp').addEventListener('input',e=>{$('eq-preamp-value').textContent=eqDb(e.target.value);eqSchedulePreview()});
 $('eq-flat').addEventListener('click',()=>{
  document.querySelectorAll('#eq-bands input').forEach(e=>{e.value=0;e.closest('label').querySelector('output').textContent='0 dB'});
  $('eq-preamp').value=0;$('eq-preamp-value').textContent='0 dB';
  eqSchedulePreview();
 });
 $('eq-save').addEventListener('click',async()=>{
  clearTimeout(eqPreviewTimer);
  const target_id=$('eq-target').value;if(!target_id)return;
  const profile=eqProfileFromControls();
  const button=$('eq-save');
  button.disabled=true;
  try{
   await eqPreviewChain.catch(()=>{});
   const result=await request('/api/admin/audio/equalizer',{method:'PUT',body:JSON.stringify({target_id,profile})});
   eqProfiles[target_id]=profile;
   eqLiveActive=!!result.dsp_active;
   eqHeadroomInfo(result.effective_preamp,profile);
   $('eq-feedback').textContent=!result.dsp_supported?'Profil gespeichert. Externe Music-Assistant-Player benötigen DSP am Empfänger.':result.dsp_active?'Profil gespeichert – Equalizer aktiv.':profile.enabled?'Profil gespeichert, aber Filter noch nicht aktiv.':'Profil gespeichert – Equalizer deaktiviert.';
  }catch(e){$('eq-feedback').textContent=String(e)}
  finally{button.disabled=false}
 });
}
eqSetup();

// Gallery provider settings deliberately do not include the API key.
function galleryImmichSelectedAlbums(){
 const checkboxes=document.querySelectorAll('#gallery-immich-albums input[data-immich-album]');
 if(!checkboxes.length)return [...(settings?.services?.gallery?.immich_albums||[])];
 return Array.from(checkboxes).filter(c=>c.checked).map(c=>c.dataset.immichAlbum);
}
async function loadGalleryImmichStatus(){
 const el=$('gallery-immich-status');
 try{
  const result=await request('/api/admin/gallery/immich/status');
  el.textContent=result.key_configured?t('gallery_immich_key_ok','API-Key hinterlegt.'):t('gallery_immich_key_missing','Kein API-Key hinterlegt.');
 }catch(err){el.textContent=err.message}
}
async function saveGalleryImmichKey(){
 const key=$('gallery-immich-key').value.trim();
 if(!key){message(t('gallery_immich_key_required','API-Key eingeben.'),true);return}
 try{
  await request('/api/admin/gallery/immich/key',{method:'PUT',body:JSON.stringify({key})});
  $('gallery-immich-key').value='';
  adminOwnSaved('gallery-immich-save-key');
  await loadGalleryImmichStatus();
  message(t('gallery_immich_key_saved','Immich API-Key gespeichert.'));
  return true;
 }catch(err){message(err.message,true);return false}
}
async function deleteGalleryImmichKey(){
 if(!window.confirm(t('gallery_immich_key_confirm','Immich API-Key wirklich löschen?')))return;
 try{
  await request('/api/admin/gallery/immich/key',{method:'DELETE'});
  $('gallery-immich-albums').replaceChildren();
  await loadGalleryImmichStatus();
  message(t('gallery_immich_key_deleted','API-Key gelöscht.'));
 }catch(err){message(err.message,true)}
}
async function testGalleryImmich(){
 try{
  const result=await request('/api/admin/gallery/immich/test',{method:'POST',body:'{}'});
  message(t('gallery_immich_connection_ok','Immich verbunden: ') + result.albums + ' Alben');
 }catch(err){message(err.message,true)}
}
async function loadGalleryImmichAlbums(){
 const el=$('gallery-immich-albums');
 const selected=new Set(galleryImmichSelectedAlbums());
 el.textContent=t('gallery_immich_loading','Alben werden geladen …');
 try{
  const result=await request('/api/admin/gallery/immich/albums');
  el.replaceChildren();
  const listed=new Set();
  const heading=(value)=>{const h=document.createElement('strong');h.textContent=value;el.append(h)};
  const hint=(value)=>{const p=document.createElement('p');p.className='hint';p.textContent=value;el.append(p)};
  const choice=(id,name,checked,before)=>{
   const label=document.createElement('label');label.className='toggle';
   const input=document.createElement('input');input.type='checkbox';
   input.dataset.immichAlbum=id;
   input.checked=checked;
   const text=document.createElement('span');
   text.textContent=name;
   label.append(input,text);
   if(before)before.before(label);else el.append(label);
   listed.add(id);
   return input;
  };
  for(const album of result.albums||[])choice(album.id,album.albumName+' ('+album.assetCount+')',selected.has(album.id));
  if(!(result.albums||[]).length)hint(t('gallery_immich_empty','Keine Alben gefunden.'));
  heading(t('gallery_immich_more','Favoriten, Erinnerungen und Personen'));
  choice('favorites',t('gallery_immich_favorites','Favoriten (Fotos mit Herz)'),selected.has('favorites'));
  if(result.memories_allowed||selected.has('memories'))choice('memories',t('gallery_immich_memories','Erinnerungen (heute vor einem Jahr und früher)'),selected.has('memories'));
  if(!result.memories_allowed)hint(t('gallery_immich_memories_missing','Für Erinnerungen fehlt dem API-Key das Recht memory.read.'));
  const people=result.people||[];
  const names=new Map(people.map(person=>[person.id,person.name]));
  for(const person of people)choice('people-'+person.id,person.name,selected.has('people-'+person.id));
  // Chosen earlier: several people together, or someone Immich no longer lists.
  for(const id of selected){
   if(listed.has(id)||!id.startsWith('people-'))continue;
   choice(id,id.slice(7).split('_').map(person=>names.get(person)||t('gallery_immich_person_unknown','Unbekannte Person')).join(' & '),true);
  }
  if(!result.people_allowed)hint(t('gallery_immich_people_missing','Für Personen fehlt dem API-Key das Recht person.read.'));
  else if(!people.length)hint(t('gallery_immich_people_empty','Keine Personen mit Namen gefunden. Namen vergibst du in Immich.'));
  if(people.length>1){
   const row=document.createElement('div');row.className='toolbar';
   const selects=[0,1,2].map(index=>{
    const select=document.createElement('select');
    select.setAttribute('aria-label',t('gallery_immich_together','Gemeinsames Album')+' '+(index+1));
    select.append(new Option('–',''));
    for(const person of people)select.append(new Option(person.name,person.id));
    row.append(select);
    return select;
   });
   const add=document.createElement('button');add.type='button';
   add.textContent=t('gallery_immich_together_add','Gemeinsames Album hinzufügen');
   add.addEventListener('click',()=>{
    const ids=[...new Set(selects.map(select=>select.value).filter(Boolean))];
    if(ids.length<2){message(t('gallery_immich_together_two','Bitte mindestens zwei Personen wählen.'),true);return}
    // The same people in another order are the same album.
    const same=Array.from(el.querySelectorAll('input[data-immich-album^="people-"]')).find(input=>input.dataset.immichAlbum.slice(7).split('_').sort().join()===[...ids].sort().join());
    const input=same||choice('people-'+ids.join('_'),ids.map(id=>names.get(id)).join(' & '),false,row);
    if(!input.checked){input.checked=true;input.dispatchEvent(new Event('change',{bubbles:true}))}
    for(const select of selects)select.value='';
   });
   row.append(add);
   hint(t('gallery_immich_together_hint','Ein gemeinsames Album zeigt die Fotos, auf denen zwei oder drei Personen zusammen sind.'));
   el.append(row);
  }
 }catch(err){el.textContent=err.message;message(err.message,true)}
}


// Only album identities, not Immich credentials or private image URLs, are
// stored in the public display settings. The gallery endpoint already limits
// the list to the sources and Immich albums shared with this box.
function setScreensaverGallerySelectedId(id){
 const select=field('screensaver_gallery_album');if(!select)return;
 const value=String(id||'');
 if(value&&!Array.from(select.options).some(o=>o.value===value)){
  const option=document.createElement('option');
  option.value=value;option.textContent=t('screensaver_gallery_saved','Gespeichertes Album');
  select.append(option);
 }
 select.value=value;
}
async function loadScreensaverGalleryAlbums(){
 const select=field('screensaver_gallery_album');if(!select)return;
 const selected=select.value;
 const button=$('screensaver-gallery-reload');if(button)button.disabled=true;
 try{
  const result=await request('/api/gallery/albums');
  select.replaceChildren();
  const auto=document.createElement('option');
  auto.value='';auto.textContent=t('screensaver_gallery_auto','Erstes verfügbares Album');select.append(auto);
  for(const album of result.albums||[]){
   // The stand-in for unavailable sources is used automatically.
   if(album.fallback)continue;
   const key=String(album.source||'')+':'+String(album.id||album.name||'');
   if(key===':')continue;
   const option=document.createElement('option');option.value=key;
   option.textContent=(album.name||'Album')+' ('+(album.source_name||album.source||'')+')';
   select.append(option);
  }
  setScreensaverGallerySelectedId(selected);
 }catch(error){message(error.message,true)}
 finally{if(button)button.disabled=false}
}

// A tab opened before deployment cannot replace loaded JS just because the
// server has a new version. Offer a one-click reload, respecting unsaved forms
// through the existing beforeunload protection. No forced disruptive reload.
const adminLoadedBuild=document.querySelector('meta[name="mupibox-admin-version"]')?.content||'';
let adminVersionCheckRunning=false;
async function checkAdminBuildVersion(){
 if(!adminLoadedBuild||adminVersionCheckRunning||document.hidden)return;
 adminVersionCheckRunning=true;
 try{
  const response=await fetch('/admin/version',{cache:'no-store'});
  if(!response.ok)return;
  const live=(await response.text()).trim();
  if(/^[a-f0-9]{16}$/.test(live)&&live!==adminLoadedBuild){
   const button=$('admin-reload-update');if(button)button.hidden=false;
  }
 }catch(_){/* Offline: keep the current admin page usable. */}
 finally{adminVersionCheckRunning=false}
}
$('admin-reload-update').addEventListener('click',()=>window.location.reload());
setVisibleInterval(()=>void checkAdminBuildVersion(),60000);
window.addEventListener('focus',()=>void checkAdminBuildVersion());
document.addEventListener('visibilitychange',()=>{if(!document.hidden)void checkAdminBuildVersion()});
window.addEventListener('load',()=>void checkAdminBuildVersion());

// Hardware power setup is independent of the normal GPIO button enable switch.
document.querySelectorAll('[name="power_hardware"]').forEach(input=>input.addEventListener('change',updatePowerSetupUI));
$('power-button-enabled').addEventListener('change',updatePowerSetupUI);
$('power-setup-open-hat').addEventListener('click',()=>navigateAdmin('hardware','mupihat'));
$('power-setup-open-shim').addEventListener('click',()=>navigateAdmin('hardware','onoff-shim'));
$('power-setup-open-standby').addEventListener('click',()=>navigateAdmin('box','display-power'));

// The kernel input device is authoritative after reboot. Configuration alone is
// not proof that a physical power button is active.
async function loadPowerSetupStatus(){
 try{
  const diag=await request('/api/admin/standby/diagnostics');
  const running=diag.button?.gpio>=0;
  const mode=diag.mupihat_enabled?'MuPiHAT+':diag.onoff_shim_enabled?'OnOff SHIM':t('power_setup_basic','Netzteil / Standard-GPIO');
  $('power-setup-status').replaceChildren(
   statusItem(t('power_setup_hardware','Hardware für die Stromsteuerung'),mode),
   statusItem(t('power_setup_diag_kernel','Vom Kernel erkannt'),running?'GPIO '+diag.button.gpio:t('power_setup_diag_missing','Kein GPIO-Power-Taster erkannt')),
   statusItem(t('power_setup_diag_cut','Hardware-Stromabschaltung'),diag.power_cut?'GPIO '+diag.power_cut_gpio:t('no','Nein')),
   statusItem(t('power_setup_diag_boot','Boot-Konfiguration'),(diag.config_lines||[]).filter(line=>line.line.startsWith('dtoverlay=gpio-shutdown')).map(line=>line.line).join(' · ')||t('power_setup_diag_missing_line','Kein gpio-shutdown-Overlay'))
  );
 }catch(error){$('power-setup-status').replaceChildren(statusItem('Power',error.message))}
}
$('power-setup-refresh').addEventListener('click',loadPowerSetupStatus);

// Only configured hardware types belong in a public issue. Keep device names,
// addresses, paths and other instance settings out of these copy fields.
function bugReportHardware(model, config){
 const hardware=[];
 const board=String(model||'').split('\0',1)[0].trim();
 if(/^Raspberry Pi [a-z0-9+ .-]+$/i.test(board))hardware.push(board);
 const hat=config?.mupihat;
 if(hat?.enabled||hat?.audio_enabled){
  const revision=['3.0','3.1','3.2'].includes(hat.revision)?' V'+hat.revision:'';
  hardware.push('MuPiHAT'+revision);
 }
 if(config?.onoff_shim?.enabled)hardware.push('OnOff SHIM');
 if(config?.rfid?.enabled){
  const reader=rfidReaderTypeLabel(config.rfid.selected_reader_type);
  hardware.push(reader?'RFID '+reader:'RFID');
 }
 if(config?.buttons?.enabled)hardware.push(t('buttons_title','Hardwaretasten & LEDs'));
 if(config?.rotary?.enabled)hardware.push(t('rotary_title','Lautstärke-Drehregler'));
 if(config?.fan?.enabled)hardware.push(t('fan_title','Lüfter'));
 return hardware.join(', ')
}

async function loadBugReportDetails(){
 const hardware=$('diagnostics-report-hardware'),copyHardware=$('diagnostics-copy-hardware');
 const version=$('diagnostics-report-version'),copyVersion=$('diagnostics-copy-version');
 hardware.value=bugReportHardware(systemStatus?.model,settings);
 copyHardware.disabled=!hardware.value;
 version.value='';
 copyVersion.disabled=true;
 $('diagnostics-copy-state').textContent='';
 try{
  const data=await request('/api/admin/system/update/status',{cache:'no-store'});
  if(!authState.authenticated)return;
  const installed=data.current_version||data.status?.current_version||'';
  if(!/^[0-9][0-9a-z.+-]*$/i.test(installed))return;
  const channel=['auto','stable','alpha','test','development'].includes(data.channel)?data.channel:t('unknown','Unbekannt');
  version.value=installed+' · '+t('alpha_channel','Update-Kanal')+': '+channel;
  copyVersion.disabled=false;
 }catch{
  // Hardware stays available even if the updater status cannot be read.
 }
}

async function copyBugReportField(input){
 if(!input.value)return;
 const state=$('diagnostics-copy-state');
 if(window.isSecureContext&&navigator.clipboard?.writeText){
  try{
   await navigator.clipboard.writeText(input.value);
   state.textContent=t('diagnostics_report_copied','In die Zwischenablage kopiert.');
   return;
  }catch{}
 }
 input.focus();
 input.select();
 let copied=false;
 try{copied=document.execCommand('copy')}catch{}
 state.textContent=copied
  ?t('diagnostics_report_copied','In die Zwischenablage kopiert.')
  :t('diagnostics_report_copy_manually','Der Text ist markiert und kann manuell kopiert werden.');
}
$('diagnostics-copy-version').addEventListener('click',()=>void copyBugReportField($('diagnostics-report-version')));
$('diagnostics-copy-hardware').addEventListener('click',()=>void copyBugReportField($('diagnostics-report-hardware')));
$('fact-sheet-copy').addEventListener('click',async()=>{
 const button=$('fact-sheet-copy'),sheet=$('fact-sheet-text');
 button.disabled=true;$('diagnostics-copy-state').textContent='';
 try{
  const {text}=await request('/api/admin/diagnostics/fact-sheet',{cache:'no-store'});
  sheet.value=text;sheet.hidden=false;
  await copyBugReportField(sheet)
 }catch(e){$('diagnostics-copy-state').textContent=e.message}
 finally{button.disabled=false}
});

// Guided bug reports: no background upload, all data remain in a user-downloaded ZIP.
$('quick-diagnostics')?.addEventListener('click',()=>navigateAdmin('maintenance','diagnostics'));
$('diagnostics-export')?.addEventListener('click',async()=>{
 const button=$('diagnostics-export'),state=$('diagnostics-state');
 button.disabled=true;state.textContent=t('diagnostics_generating','Diagnosebericht wird zusammengestellt …');
 try{
  const minutes=$('diagnostics-minutes').value;
  const response=await fetch('/api/admin/diagnostics/export?minutes='+encodeURIComponent(minutes),{cache:'no-store',credentials:'same-origin'});
  if(!response.ok){
   if(response.status===401)showLogin();
   const data=await response.json().catch(()=>({}));
   throw new Error(data.error||('HTTP '+response.status));
  }
  const blob=await response.blob();
  const header=response.headers.get('Content-Disposition')||'';
  const filename=/filename="([a-zA-Z0-9._-]+)"/.exec(header)?.[1]||'mupibox-ng-diagnose.zip';
  const url=URL.createObjectURL(blob),a=document.createElement('a');
  a.href=url;a.download=filename;document.body.append(a);a.click();a.remove();
  setTimeout(()=>URL.revokeObjectURL(url),10000);
  state.textContent=t('diagnostics_ready','Diagnose-ZIP heruntergeladen. Bitte vor dem Teilen auf private Daten prüfen.');
 }catch(error){state.textContent=t('diagnostics_error','Diagnose fehlgeschlagen: ')+(error.message||String(error))}
 finally{button.disabled=false}
});
$('diagnostics-debug')?.addEventListener('click',async()=>{
 const button=$('diagnostics-debug'),state=$('diagnostics-state');button.disabled=true;
 try{
  await request('/api/admin/logs/debug',{method:'PUT',body:JSON.stringify({hours:1})});
  state.textContent=t('diagnostics_debug_on','Ausführliche Player-Logs für 1 Stunde aktiv. Fehler jetzt nachstellen und danach das ZIP laden.');
 }catch(error){state.textContent=t('diagnostics_error','Diagnose fehlgeschlagen: ')+(error.message||String(error))}
 finally{button.disabled=false}
});
