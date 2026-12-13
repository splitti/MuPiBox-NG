'use strict';
// Page-level save dock. Only the /api/admin/settings scopes share an API, and
// even those are saved one by one to preserve each scope's validation and
// post-save callbacks. Credentials, profiles and system changes NEVER go
// through that endpoint. Their existing button remains the only entry point.
const ADMIN_SPECIAL_SAVE_IDS=[
 'save-password','save-system-password','hostname-save','additional-hostnames-save','timezone-save',
 'save-network-adapter','connect-wifi','save-samba','splash-designer-save-draft','splash-designer-save-active',
 'jellyfin-save-token','music-assistant-save-token','gallery-immich-save-key',
 'nas-save','spotify-save-client-id','spotify-save-soloist-key','eq-save',
 'audio-save-soundcard','audio-save-device','rfid-save-binding',
 'alpha-update-save','display-mode-apply','display-profile-apply','bootloader-apply',
 'tts2-azure-save','tts2-google-cloud-save','tts2-save'
];
let adminPersistentSaveScopes=[];
let adminPersistentSaveSpecials=[];
let adminPersistentSaveBusy=false;
let adminPersistentSaveResult='';
function adminPersistentSaveVisible(element){
 // renderAdminSubview toggles the actual fieldsets with hidden, not just tabs.
 // Offset dimensions also exclude elements inside CSS-hidden/closed panels.
 return !!element&&!element.disabled&&!element.closest('[hidden]')&&element.getClientRects().length>0;
}
function adminPersistentSaveActions(section){
 if(!section||section.hidden)return {scopes:[],specials:[]};
 const scopes=[],specials=[];
 for(const b of section.querySelectorAll('.scoped-settings-save')){
  const scope=b.dataset.settingsScope;
  if(scope&&adminPersistentSaveVisible(b)&&!scopes.includes(scope))scopes.push(scope);
 }
 for(const id of ADMIN_SPECIAL_SAVE_IDS){
  const b=section.querySelector('#'+id);
  if(b&&adminPersistentSaveVisible(b))specials.push(b);
 }
 return {scopes,specials};
}
function adminPersistentSaveLabel(button){
 return button.textContent.trim()||button.id;
}
function adminPersistentSaveStateText(){
 if(adminPersistentSaveBusy)return t('persistent_save_running','Speichert …');
 if(adminPersistentSaveResult==='saved')return t('persistent_save_done','Einstellungen gespeichert.');
 if(adminPersistentSaveResult==='error')return t('persistent_save_error','Nicht alle Änderungen wurden gespeichert. Bitte prüfen.');
 const dirty=adminPersistentSaveScopes.filter(scope=>typeof adminDirtyScopes!=='undefined'&&adminDirtyScopes.has(scope));
 if(dirty.length)return t('persistent_save_dirty','Ungespeicherte Änderungen');
 const specialOnly=adminPersistentSaveScopes.length===0;
 if(specialOnly)return t('persistent_save_special','Eigener Speichervorgang – bitte im Abschnitt bestätigen.');
 if(adminPersistentSaveSpecials.length)return t('persistent_save_mixed','Speichert allgemeine Einstellungen. Zugangsdaten und Spezialaktionen separat.');
 return t('persistent_save_ready','Die Einstellungen dieser Seite können gespeichert werden.');
}
function updateAdminPersistentSaveState(){
 const dock=document.getElementById('admin-persistent-save');if(!dock||dock.hidden)return;
 const primary=document.getElementById('admin-persistent-save-button');
 const status=document.getElementById('admin-persistent-save-status');
 const hasScopes=adminPersistentSaveScopes.length>0;
 status.textContent=adminPersistentSaveStateText();
 status.dataset.state=adminPersistentSaveBusy?'saving':adminPersistentSaveResult||'ready';
 primary.disabled=adminPersistentSaveBusy;
 primary.textContent=hasScopes?(adminPersistentSaveBusy?t('persistent_save_running','Speichert …'):t('save','Speichern')):t('persistent_save_jump','Zum Speichern');
}
function renderAdminPersistentSave(){
 const dock=document.getElementById('admin-persistent-save');if(!dock)return;
 const section=document.querySelector('#admin-main>[data-admin-view]:not([hidden]),#settings-form>[data-admin-view]:not([hidden])');
 const route=section?section.dataset.adminView:'';
 // Content has its independent autosave+manual-save dock. Avoid duplicates.
 if(!section||route==='quick'||route==='navigation'||
    (route==='maintenance'&&section.dataset.activeSubview==='updates')){
  adminPersistentSaveScopes=[];adminPersistentSaveSpecials=[];if(!dock.hidden)dock.hidden=true;return;
 }
 const {specials}=adminPersistentSaveActions(section);
 // Normal settings are handled by the bottom dirty-state bar. Do not offer
 // another global Save button before anything has changed, especially beside
 // immediately-persisted options such as the status-bar clock and Bluetooth.
 // This dock is reserved for genuinely separate save actions: credentials,
 // device changes and other APIs that need their own explicit confirmation.
 if(!specials.length){
  adminPersistentSaveScopes=[];adminPersistentSaveSpecials=[];if(!dock.hidden)dock.hidden=true;return;
 }
 const signature=[route,section.dataset.activeSubview||'',specials.map(b=>b.id).join(',')].join('|');
 if(dock.dataset.signature!==signature){adminPersistentSaveResult='';dock.dataset.signature=signature}
 adminPersistentSaveScopes=[];
 adminPersistentSaveSpecials=specials;
 if(dock.hidden)dock.hidden=false;
 const select=document.getElementById('admin-persistent-save-target');
 const secondary=document.getElementById('admin-persistent-save-special');
 const hasScopes=false;
 // Normal settings use the dirty-state bar; special actions
 // are explicitly labelled and navigated to. No surprise credentials writes.
 const priorSelection=select.value;
 select.replaceChildren();
 for(const button of specials){
  const option=document.createElement('option');option.value=button.id;
  option.textContent=adminPersistentSaveLabel(button);select.append(option);
 }
 if(specials.some(button=>button.id===priorSelection))select.value=priorSelection;
 if(select.hidden!==(specials.length<2))select.hidden=specials.length<2;
 if(secondary.hidden!==(!hasScopes||!specials.length))secondary.hidden=!hasScopes||!specials.length;
 secondary.textContent=t('persistent_save_other','Weitere Speicheraktion');
 document.getElementById('admin-persistent-save-title').textContent=hasScopes?t('persistent_save_title','Einstellungen speichern'):t('persistent_save_special_title','Gesondert speichern');
 updateAdminPersistentSaveState();
}
function adminPersistentSaveFocusTarget(){
 const select=document.getElementById('admin-persistent-save-target');
 const button=adminPersistentSaveSpecials.find(b=>b.id===select.value)||adminPersistentSaveSpecials[0];
 if(!button)return;
 // Navigation, not submission: special actions can require form validation,
 // user confirmation, or separate secure API calls.
 button.scrollIntoView({behavior:'smooth',block:'center'});
 button.focus({preventScroll:true});
}
async function adminPersistentSaveClick(){
 if(adminPersistentSaveBusy)return;
 if(!adminPersistentSaveScopes.length){adminPersistentSaveFocusTarget();return}
 const scopes=[...adminPersistentSaveScopes];
 const originSignature=document.getElementById('admin-persistent-save').dataset.signature;
 adminPersistentSaveBusy=true;adminPersistentSaveResult='';updateAdminPersistentSaveState();
 let success=true;
 try{
  for(const scope of scopes){
   // Recheck against current route: navigating away while saving must not
   // overwrite a different page's settings.
   if(!adminPersistentSaveScopes.includes(scope)){success=false;break}
   const button=[...document.querySelectorAll('.scoped-settings-save')].find(b=>b.dataset.settingsScope===scope&&adminPersistentSaveVisible(b));
   if(!button){success=false;break}
   // Existing scope save handles validation, provider warnings and runtime.
   if(await persistSettingsScope(scope,button,false)!==true){success=false;break}
  }
 }catch(error){success=false;message(error.message,true)}
 finally{
  adminPersistentSaveBusy=false;
  // A route change while an async save was in flight must not report that the
  // new page's settings were saved.
  if(document.getElementById('admin-persistent-save').dataset.signature===originSignature)
   adminPersistentSaveResult=success?'saved':'error';
  renderAdminPersistentSave();
 }
}
function initAdminPersistentSave(){
 const dock=document.getElementById('admin-persistent-save');if(!dock)return;
 document.getElementById('admin-persistent-save-button').addEventListener('click',()=>void adminPersistentSaveClick());
 document.getElementById('admin-persistent-save-special').addEventListener('click',adminPersistentSaveFocusTarget);
 // Changes inside the currently visible section update status immediately.
 document.getElementById('settings-form')?.addEventListener('input',()=>{
  if(adminPersistentSaveResult){adminPersistentSaveResult='';updateAdminPersistentSaveState()}
 });
 document.getElementById('settings-form')?.addEventListener('change',()=>{
  if(adminPersistentSaveResult){adminPersistentSaveResult='';updateAdminPersistentSaveState()}
 });
 let scheduled=false;
 const schedule=()=>{
  if(scheduled)return;scheduled=true;
  requestAnimationFrame(()=>{scheduled=false;renderAdminPersistentSave()});
 };
 // E.g. the NAS editor or RFID assign form becomes visible without a route change.
 // Observe only hidden toggles; content values never trigger a redraw.
 new MutationObserver(records=>{
  if(records.some(record=>!record.target.closest('#admin-persistent-save')))schedule();
 }).observe(document.getElementById('admin-main'),{subtree:true,attributes:true,attributeFilter:['hidden','data-active-subview']});
 renderAdminPersistentSave();
}
initAdminPersistentSave();
