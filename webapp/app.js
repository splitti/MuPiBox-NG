'use strict';

const $=id=>document.getElementById(id);
const STORAGE_KEY='mupibox.app.boxes.v1';
const ACTIVE_KEY='mupibox.app.active.v1';
const LANGUAGE_KEY='mupibox.app.language.v1';
const DEVICE_NAME_KEY='mupibox.app.deviceName.v1';
const I18N={
 en:{
  profileGlobalRules:"Box-wide time rules",profileListeningEnabled:"Enable listening limits",profileGameEnabled:"Enable game limits",profileScheduleEnabled:"Restrict allowed hours",profileAllowedStart:"Allowed from",profileAllowedEnd:"Allowed until",profileSaveSchedule:"Save allowed hours",profileMasterHint:"The master parental-control switch and provider restrictions remain in local Admin.",
  profileManage:"Profiles and weekly limits",profileChoose:"Manage profile",profileSettings:"Profile settings",profileActivate:"Activate profile",profileDelete:"Delete inactive profile",profileName:"Profile name",profileRename:"Rename",profileWeekly:"Weekly limits (minutes)",profileLimitHint:"0 means unlimited for this rule. Box-wide rules still apply. Enable box-wide limits separately.",profileDay:"Weekday",profileLimitType:"Time budget",profileListen:"Listening",profileGames:"Games",profilePhotos:"Photos",profileMinutes:"Minutes",profileSaveLimit:"Save limit",profilePhotoMode:"Photo time mode",profilePhotoOff:"No separate budget",profilePhotoShared:"Share listening time",profilePhotoIndependent:"Independent photo time",profileSaveMode:"Save mode",profileToday:"Today's time budgets",profileExtendMinutes:"Extra minutes",profileExtend:"Extend selected budget",profileReset:"Reset selected budget",profilePhotoFree:"Free photo time today",profileQuiet:"Quiet times",profileQuietHint:"Replace or remove all quiet windows starting on the selected weekday for the selected scope. Other weekdays stay unchanged.",profileQuietStart:"Start",profileQuietEnd:"End",profileQuietSave:"Save weekday quiet time",profileQuietRemove:"Remove weekday quiet times",profileCreate:"Create profile",profileID:"Profile ID (a-z, 0-9, - or _)",profileBox:"Box-wide rules",profileActive:"Active",profileInactive:"Inactive",profileInvalid:"Check the entered values.",profileExists:"Profile ID already exists. Select it to rename.",profileConfirm:"Apply this change to",profileOutcomeUnknown:"The result could not be confirmed. Refresh before retrying.",profileOff:"Disabled",profileNoQuiet:"No quiet times configured.",profileUnsupported:"Update the MuPiBox to use the profile editor.",profileGlobalQuiet:"Box-wide quiet windows can be edited in local Admin.",profileParentDisabled:"Parental control is disabled on this box.",profileLimitDisabled:"Configured value; rule disabled",
  sharedActions:'Remote control commands',chooseAction:'Choose an action',runAction:'Execute',actionHelp:'Available commands',confirmAction:'Execute this action?',gameExtend:'+15 min game time',gameReset:'Reset game time',gameToday:'Game time today',gameRemaining:'Game time remaining',
  language:'Language',install:'Install',installHelpTitle:'Install MuPiBox App',installIOS:'On iPhone/iPad: open app.mupibox.de in Safari, tap Share, choose “Add to Home Screen”, enable “Open as Web App”, then tap Add.',installGeneric:'Use your browser menu to add MuPiBox to the Home Screen or install it as an app.',localConnection:'Local connection',connectTitle:'Connect your MuPiBox',
  connectLead:'The app connects directly on your local network whenever possible. Optional remote access uses a stateless end-to-end encrypted relay.',
  noTracking:'No tracking',privacyText:'No analytics, no telemetry and no central device database. Remote access necessarily exposes connection metadata such as IP address, a random channel ID and packet timing to the network infrastructure; commands and status remain end-to-end encrypted and are not persistently stored by the relay.',
  boxAddress:'MuPiBox address',pairingCode:'Pairing code',deviceName:'Device name',deviceNameHint:'Shown under Connected apps in the MuPiBox Admin. Browsers cannot reliably read your personal phone name, so you can change it here.',connectButton:'Connect MuPiBox',
  pairHint:'Generate the code on your MuPiBox under Admin → Box → Security → MuPiBox App. If you open the app directly from there on this phone, the address and code are filled in automatically.',
  yourBoxes:'Your MuPiBoxes',myBoxes:'My MuPiBoxes',addBox:'+ MuPiBox',privacyTagline:'Direct. Local. Private.',privacyPolicy:'Privacy notice',
  communication:'Communication: direct on your LAN, otherwise end-to-end encrypted via the stateless MuPiBox relay.',backBoxes:'← MuPiBoxes',refresh:'Refresh',
  yourBox:'Your MuPiBox',connecting:'Connecting …',powerOff:'Power off',restart:'Restart',changeImageAria:'Change MuPiBox image',
  previous:'Previous',next:'Next',volume:'Volume',audioOutput:'Audio output',audioOutputUnavailable:'Not detected',ttsHeading:'Send a message to your MuPiBox',
  ttsPlaceholder:'What should the MuPiBox say?',sendMessage:'Send message',openLocalAdmin:'Open local admin',
  removeBox:'Remove MuPiBox from app',offlineHint:'The app always prefers the direct local connection. If remote access is enabled for this pairing, it automatically falls back to the end-to-end encrypted relay while you are away.',
  imageEyebrow:'MuPiBox image',changeImage:'Change image',close:'Close',preview:'Preview',
  imageHint:'The image is stored directly on this MuPiBox. Use a transparent PNG or JPEG, up to 5 MB.',
  useCustomImage:'Use custom image',useDefaultMuPi:'Use default MuPi',
  networkDenied:'Your browser is blocking access to the local network. Open the site settings for app.mupibox.de and allow local network access.',
  networkUnreachable:'The MuPiBox cannot be reached on your local network. Make sure your phone is connected to the same Wi-Fi and that the browser is allowed to access the local network.',
  enterLocalAddress:'Please enter the local address of your MuPiBox.',addressHttp:'The local MuPiBox address must start with http://.',
  addressPrivate:'Please use a local .local address or a private LAN IP address.',boxUnreachable:'MuPiBox is unreachable.',
  wifi:'Wi-Fi',wifiConnected:'Wi-Fi connected',signal:'Signal',battery:'Battery',charging:'Charging',power:'Power',
  batteryCharging:'Battery is charging',externalPower:'External power connected',runningBattery:'Running on battery',
  hatPower:'HAT · Power',hatDetected:'MuPiHAT detected',online:'Online',reconnect:'Reconnect',unreachable:'Unreachable',
  noBoxTitle:'No MuPiBox connected yet.',noBoxBody:'Add your first MuPiBox using a pairing code.',
  pairCodeSix:'The pairing code must contain 6 digits.',pairing:'Connecting directly to the MuPiBox on your local network …',
  connectionFailed:'Connection failed.',connected:'MuPiBox connected.',playing:'Playing',ready:'Ready',localPlayer:'Local player',spotifyUpdateRequired:'Update your MuPiBox NG to control Spotify from this app.',
  paused:'Paused',stopped:'Stopped',idle:'Idle',buffering:'Buffering',
  ttsSpoken:'The message is being spoken on the MuPiBox.',
  confirmPoweroff:'Power off this MuPiBox? It will not be reachable again until it is powered on.',
  confirmRestart:'Restart this MuPiBox? The connection will be interrupted briefly.',
  poweringOff:'Powering off …',restarting:'Restarting …',toastPoweroff:'MuPiBox is powering off.',toastRestart:'MuPiBox is restarting.',
  confirmRemove:'Remove this MuPiBox from the app? You can also revoke the pairing in the MuPiBox local admin interface.',
  alreadyConnected:'MuPiBox is already connected.',selectImage:'Please select a PNG or JPEG image first.',
  maxImage:'The image must not exceed 5 MB.',imageSaved:'MuPiBox image saved.',defaultRestored:'Default MuPi restored.',
  parentArea:'Parents',parentalControl:'Parental Control',quietNow:'Quiet now',liftLock:'Lift lock',extend15:'+15 min listening',extend30:'+30 min listening',allow30:'Allow for 30 min',sleepTimer:'Sleep timer',startTimer:'Start timer',cancelTimer:'Cancel timer',parentScopeHint:'This area is visible only to an app pairing created with parent privileges.',
  remoteUnavailable:'The MuPiBox is not reachable locally or through the remote relay.',remoteOnline:'Remote',
  parentStatus:'Status',parentLocked:'Locked',parentOpen:'Available',parentOff:'Disabled',parentRule:'Rule',parentToday:'Listened today',parentRemaining:'Remaining',parentNext:'Next change',parentHistory:'Last 7 days',parentActionSaved:'Parental control updated.',parentReasonSchedule:'Outside allowed hours',parentReasonQuiet:'Quiet time',parentReasonQuietNow:'Immediate lock',parentReasonLimit:'Daily limit reached',parentReasonSleep:'Sleep timer expired',parentReasonNone:'No lock active'
 },
 de:{
  profileGlobalRules:"Boxweite Zeitregeln",profileListeningEnabled:"Hörzeitlimits aktivieren",profileGameEnabled:"Spielzeitlimits aktivieren",profileScheduleEnabled:"Erlaubte Uhrzeiten begrenzen",profileAllowedStart:"Erlaubt ab",profileAllowedEnd:"Erlaubt bis",profileSaveSchedule:"Erlaubte Uhrzeiten speichern",profileMasterHint:"Hauptschalter der Elternkontrolle und Anbietersperren bleiben im lokalen Admin.",
  profileManage:"Benutzerprofile und Wochenlimits",profileChoose:"Profil verwalten",profileSettings:"Profileinstellungen",profileActivate:"Profil aktivieren",profileDelete:"Inaktives Profil löschen",profileName:"Profilname",profileRename:"Umbenennen",profileWeekly:"Wochenlimits (Minuten)",profileLimitHint:"0 bedeutet für diese Regel unbegrenzt. Boxweite Regeln gelten weiterhin. Boxweite Limits separat aktivieren.",profileDay:"Wochentag",profileLimitType:"Zeitkonto",profileListen:"Hörzeit",profileGames:"Spielzeit",profilePhotos:"Bildzeit",profileMinutes:"Minuten",profileSaveLimit:"Limit speichern",profilePhotoMode:"Bildzeit-Modus",profilePhotoOff:"Kein separates Zeitkonto",profilePhotoShared:"Gemeinsame Hörzeit",profilePhotoIndependent:"Eigene Bildzeit",profileSaveMode:"Modus speichern",profileToday:"Heutige Zeitkonten",profileExtendMinutes:"Zusätzliche Minuten",profileExtend:"Ausgewähltes Zeitkonto verlängern",profileReset:"Ausgewähltes Zeitkonto zurücksetzen",profilePhotoFree:"Bildzeit heute freigeben",profileQuiet:"Ruhezeiten",profileQuietHint:"Alle Ruhezeiten im gewählten Geltungsbereich ersetzen oder entfernen, die am ausgewählten Wochentag beginnen. Andere Tage bleiben unverändert.",profileQuietStart:"Beginn",profileQuietEnd:"Ende",profileQuietSave:"Ruhezeit für Wochentag speichern",profileQuietRemove:"Ruhezeiten des Wochentags entfernen",profileCreate:"Profil erstellen",profileID:"Profil-ID (a-z, 0-9, - oder _)",profileBox:"Boxweite Regeln",profileActive:"Aktiv",profileInactive:"Inaktiv",profileInvalid:"Bitte die Eingaben prüfen.",profileExists:"Profil-ID existiert bereits. Zum Umbenennen auswählen.",profileConfirm:"Diese Änderung anwenden auf",profileOutcomeUnknown:"Das Ergebnis konnte nicht bestätigt werden. Vor erneutem Versuch aktualisieren.",profileOff:"Deaktiviert",profileNoQuiet:"Keine Ruhezeiten eingerichtet.",profileUnsupported:"Bitte MuPiBox aktualisieren, um die Profilverwaltung zu nutzen.",profileGlobalQuiet:"Boxweite Ruhezeiten lassen sich im lokalen Admin bearbeiten.",profileParentDisabled:"Die Elternkontrolle dieser Box ist deaktiviert.",profileLimitDisabled:"Gespeicherter Wert; Regel deaktiviert",
  sharedActions:'Weitere Fernsteuerung',chooseAction:'Aktion auswählen',runAction:'Ausführen',actionHelp:'Verfügbare Befehle',confirmAction:'Diese Aktion ausführen?',gameExtend:'+15 Min Spielzeit',gameReset:'Spielzeit zurücksetzen',gameToday:'Spielzeit heute',gameRemaining:'Spielzeit übrig',
  language:'Sprache',install:'Installieren',installHelpTitle:'MuPiBox App installieren',installIOS:'Auf iPhone/iPad: app.mupibox.de in Safari öffnen, Teilen antippen, „Zu Home-Bildschirm hinzufügen“ wählen, „Als Web-App öffnen“ aktivieren und anschließend „Hinzufügen“ antippen.',installGeneric:'Nutze das Browser-Menü, um MuPiBox zum Home-Bildschirm hinzuzufügen oder als App zu installieren.',localConnection:'Lokale Verbindung',connectTitle:'MuPiBox verbinden',
  connectLead:'Die App verbindet sich im Heimnetz direkt mit deiner MuPiBox. Optionaler Fernzugriff nutzt einen flüchtigen, Ende-zu-Ende-verschlüsselten Relay.',
  noTracking:'Kein Tracking',privacyText:'Keine Analytics, keine Telemetrie und keine zentrale Gerätedatenbank. Beim Fernzugriff fallen technisch Verbindungsdaten wie IP-Adresse, zufällige Kanal-ID und Paket-Timing an; Befehle und Status bleiben Ende-zu-Ende verschlüsselt und werden vom Relay nicht dauerhaft gespeichert.',
  boxAddress:'Adresse der Box',pairingCode:'Verbindungscode',deviceName:'Gerätename',deviceNameHint:'Dieser Name erscheint im MuPiBox-Admin unter „Verbundene Apps“. Browser dürfen den persönlichen Handynamen nicht zuverlässig auslesen – du kannst ihn hier frei eintragen.',connectButton:'Box verbinden',
  pairHint:'Den Code erzeugst du auf der Box unter Admin → Box → Sicherheit → MuPiBox App. Öffnest du die App dort direkt auf diesem Smartphone, werden Adresse und Code automatisch übernommen.',
  yourBoxes:'Deine MuPiBoxen',myBoxes:'Meine Boxen',addBox:'+ Box',privacyTagline:'Direkt. Lokal. Privat.',privacyPolicy:'Datenschutzerklärung',
  communication:'Box-Kommunikation: im Heimnetz direkt, unterwegs Ende-zu-Ende-verschlüsselt über den flüchtigen MuPiBox-Relay.',backBoxes:'← Boxen',refresh:'Aktualisieren',
  yourBox:'Deine MuPiBox',connecting:'Verbinde …',powerOff:'Ausschalten',restart:'Neustart',changeImageAria:'Box-Bild ändern',
  previous:'Zurück',next:'Weiter',volume:'Lautstärke',audioOutput:'Audioausgabe',audioOutputUnavailable:'Nicht erkannt',ttsHeading:'Nachricht an Box senden',
  ttsPlaceholder:'Was soll die MuPiBox sagen?',sendMessage:'Nachricht senden',openLocalAdmin:'Lokales Admin öffnen',
  removeBox:'Box aus App entfernen',offlineHint:'Die App bevorzugt immer die direkte lokale Verbindung. Ist Fernzugriff für diese Kopplung aktiviert, wechselt sie unterwegs automatisch auf den Ende-zu-Ende-verschlüsselten Relay.',
  imageEyebrow:'Box-Bild',changeImage:'Bild ändern',close:'Schließen',preview:'Vorschau',
  imageHint:'Das Bild wird direkt auf dieser MuPiBox gespeichert. PNG mit Transparenz oder JPEG, maximal 5 MB.',
  useCustomImage:'Eigenes Bild verwenden',useDefaultMuPi:'Standard-MuPi verwenden',
  networkDenied:'Der Browser blockiert den Zugriff auf dein lokales Netzwerk. Öffne die Website-Einstellungen für app.mupibox.de und erlaube den Zugriff auf das lokale Netzwerk.',
  networkUnreachable:'Die MuPiBox ist im lokalen Netzwerk nicht erreichbar. Prüfe, ob das Smartphone im selben WLAN ist und ob der Browser den Zugriff auf das lokale Netzwerk erlaubt.',
  enterLocalAddress:'Bitte die lokale Adresse der MuPiBox eingeben.',addressHttp:'Die lokale MuPiBox-Adresse muss mit http:// beginnen.',
  addressPrivate:'Bitte eine lokale .local-Adresse oder private LAN-IP verwenden.',boxUnreachable:'MuPiBox nicht erreichbar.',
  wifi:'WLAN',wifiConnected:'WLAN verbunden',signal:'Signal',battery:'Akku',charging:'Lädt',power:'Netz',
  batteryCharging:'Akku wird geladen',externalPower:'Netzteil angeschlossen',runningBattery:'Akkubetrieb',
  hatPower:'HAT · Netz',hatDetected:'MuPiHAT erkannt',online:'Online',reconnect:'Verbindung erneuern',unreachable:'Nicht erreichbar',
  noBoxTitle:'Noch keine MuPiBox verbunden.',noBoxBody:'Füge deine erste Box über einen Verbindungscode hinzu.',
  pairCodeSix:'Der Verbindungscode muss 6-stellig sein.',pairing:'Verbinde direkt mit der MuPiBox im lokalen Netzwerk …',
  connectionFailed:'Verbindung fehlgeschlagen.',connected:'MuPiBox verbunden.',playing:'Wiedergabe läuft',ready:'Bereit',localPlayer:'Lokaler Player',spotifyUpdateRequired:'Aktualisiere deine MuPiBox NG, um Spotify über die App zu steuern.',
  paused:'Pausiert',stopped:'Gestoppt',idle:'Bereit',buffering:'Puffert …',
  ttsSpoken:'Nachricht wird auf der Box gesprochen.',
  confirmPoweroff:'MuPiBox wirklich ausschalten? Sie ist danach erst wieder erreichbar, wenn sie eingeschaltet wird.',
  confirmRestart:'MuPiBox wirklich neu starten? Die Verbindung ist für kurze Zeit unterbrochen.',
  poweringOff:'Wird ausgeschaltet …',restarting:'Startet neu …',toastPoweroff:'MuPiBox wird ausgeschaltet.',toastRestart:'MuPiBox startet neu.',
  confirmRemove:'Diese MuPiBox aus der App entfernen? Die Kopplung kann zusätzlich im lokalen Admin der Box widerrufen werden.',
  alreadyConnected:'MuPiBox ist bereits verbunden.',selectImage:'Bitte zuerst ein PNG- oder JPEG-Bild auswählen.',
  maxImage:'Das Bild darf maximal 5 MB groß sein.',imageSaved:'Box-Bild gespeichert.',defaultRestored:'Standard-MuPi wiederhergestellt.',
  remoteUnavailable:'Die MuPiBox ist weder lokal noch über den Fernzugriff erreichbar.',remoteOnline:'Fernzugriff',
  parentArea:'Eltern',parentalControl:'Elternkontrolle',quietNow:'Jetzt Ruhe',liftLock:'Sperre aufheben',extend15:'+15 Min Hörzeit',extend30:'+30 Min Hörzeit',allow30:'30 Min freigeben',sleepTimer:'Schlaf-Timer',startTimer:'Timer starten',cancelTimer:'Timer beenden',parentScopeHint:'Dieser Bereich ist nur mit einer App-Verbindung sichtbar, die ausdrücklich mit Elternrechten gekoppelt wurde.',
  parentStatus:'Status',parentLocked:'Gesperrt',parentOpen:'Freigegeben',parentOff:'Deaktiviert',parentRule:'Regel',parentToday:'Heute gehört',parentRemaining:'Verbleibend',parentNext:'Nächste Änderung',parentHistory:'Letzte 7 Tage',parentActionSaved:'Elternsteuerung aktualisiert.',parentReasonSchedule:'Außerhalb des erlaubten Zeitfensters',parentReasonQuiet:'Ruhezeit',parentReasonQuietNow:'Sofortsperre',parentReasonLimit:'Tageslimit erreicht',parentReasonSleep:'Schlaf-Timer abgelaufen',parentReasonNone:'Keine Sperre aktiv'
 }
};
let currentLanguage='en';
function t(key){return I18N[currentLanguage]?.[key]??I18N.en[key]??key}
function applyLanguage(lang){
 currentLanguage=lang==='de'?'de':'en';
 document.documentElement.lang=currentLanguage;
 if($('language-select'))$('language-select').value=currentLanguage;
 document.querySelectorAll('[data-i18n]').forEach(el=>{el.textContent=t(el.dataset.i18n)});
 document.querySelectorAll('[data-i18n-placeholder]').forEach(el=>{el.placeholder=t(el.dataset.i18nPlaceholder)});
 document.querySelectorAll('[data-i18n-aria-label]').forEach(el=>{el.setAttribute('aria-label',t(el.dataset.i18nAriaLabel))});
 document.querySelectorAll('[data-i18n-alt]').forEach(el=>{el.alt=t(el.dataset.i18nAlt)})
}
function setLanguage(lang){
 const next=lang==='de'?'de':'en';
 try{localStorage.setItem(LANGUAGE_KEY,next)}catch{}
 applyLanguage(next);
 if(!$('boxes-view')?.hidden)renderBoxList();
 if(activeBox&&!$('box-detail-view')?.hidden){renderActiveBox();refreshStatus(true)}
}
function browserDefaultLanguage(){
 const primary=(navigator.languages?.[0]||navigator.language||'').toLowerCase();
 return primary==='de'||primary.startsWith('de-')?'de':'en'
}
function setupLanguage(){
 let stored='';
 try{stored=localStorage.getItem(LANGUAGE_KEY)||''}catch{}
 applyLanguage(stored||browserDefaultLanguage());
 $('language-select')?.addEventListener('change',event=>setLanguage(event.target.value))
}
function isIOSDevice(){
 const ua=navigator.userAgent||'',platform=navigator.platform||'';
 return /iPhone|iPad|iPod/i.test(ua)||(platform==='MacIntel'&&Number(navigator.maxTouchPoints)>1)
}
function coarseDeviceName(){
 const ua=navigator.userAgent||'';
 const platform=String(navigator.userAgentData?.platform||navigator.platform||'');
 if(/iPad/i.test(ua)||(platform==='MacIntel'&&Number(navigator.maxTouchPoints)>1))return 'iPad';
 if(/iPhone/i.test(ua))return 'iPhone';
 if(/Android/i.test(ua)||/Android/i.test(platform))return 'Android';
 if(/Windows/i.test(platform)||/Windows NT/i.test(ua))return 'Windows PC';
 if(/Mac/i.test(platform)||/Macintosh/i.test(ua))return 'Mac';
 if(/Linux/i.test(platform)||/Linux/i.test(ua))return 'Linux device';
 return 'MuPiBox App'
}
async function detectedDeviceName(){
 let fallback=coarseDeviceName();
 try{
  const uaData=navigator.userAgentData;
  if(uaData?.getHighEntropyValues){
   const details=await uaData.getHighEntropyValues(['model']);
   const model=String(details?.model||'').trim();
   if(model)return model
  }
 }catch{}
 return fallback
}
async function setupDeviceName(){
 const input=$('device-name');if(!input)return;
 let stored='';
 try{stored=localStorage.getItem(DEVICE_NAME_KEY)||''}catch{}
 input.value=stored||await detectedDeviceName();
 input.addEventListener('change',()=>{
  const value=input.value.trim().slice(0,80);input.value=value;
  try{if(value)localStorage.setItem(DEVICE_NAME_KEY,value);else localStorage.removeItem(DEVICE_NAME_KEY)}catch{}
 })
}
function playerStateLabel(state){
 const key=String(state||'').toLowerCase();
 return ['playing','paused','stopped','idle','buffering'].includes(key)?t(key):state||''
}
const DEFAULT_ICON=new URL('icons/mupibox-192.png',document.baseURI).href;
const TRUSTED_APP_ORIGIN='https://app.mupibox.de';
const REMOTE_PROTOCOL='mupibox-remote-v2';
const REMOTE_SECURE_DB='mupibox-secure-v1';
const REMOTE_SECURE_STORE='remote_keys';
const REMOTE_DIRECTION_APP=0x41505031;
const REMOTE_DIRECTION_BOX=0x424f5831;
const remoteTransports=new Map();
const APP_ICON_PRESETS=[]; // Bundled child-friendly motifs will be added here later.

let boxes=[];
let activeBox=null;
let pollTimer=null;
let currentVolumeMax=100;
function normalizedVolumePercent(volume,max){
 const limit=Math.max(1,Number(max)||100);
 const raw=Math.max(0,Math.min(limit,Number(volume)||0));
 return Math.round(raw/limit*100)
}
function rawVolumeFromPercent(percent,max){
 const limit=Math.max(1,Number(max)||100);
 const pct=Math.max(0,Math.min(100,Number(percent)||0));
 return Math.round(limit*pct/100)
}
let listPollTimer=null;
let installPrompt=null;
let pendingPairFallback='';
let pendingPairReturnURL='';
let iconEditorBox=null;
let iconPreviewObjectURL='';
const iconCache=new Map();

function showToast(text){
 const el=$('toast');el.textContent=text;el.hidden=false;
 clearTimeout(showToast.timer);showToast.timer=setTimeout(()=>el.hidden=true,3200)
}
function pairMessage(text,ok=false){
 const el=$('pair-message');el.textContent=text;el.classList.toggle('ok',ok);el.hidden=!text
}
async function localNetworkPermissionState(){
 try{
  if(!navigator.permissions?.query)return '';
  const result=await navigator.permissions.query({name:'local-network'});
  return result?.state||''
 }catch{return ''}
}
async function friendlyNetworkError(error){
 if(error?.status)return error.message||('HTTP '+error.status);
 if(error?.remote)return t('remoteUnavailable');
 const permission=await localNetworkPermissionState();
 if(permission==='denied')return t('networkDenied');
 return t('networkUnreachable')
}
function loadStoredBoxes(){
 try{const value=JSON.parse(localStorage.getItem(STORAGE_KEY)||'[]');return Array.isArray(value)?value:[]}catch{return []}
}
function saveBoxes(){
 const stored=boxes.map(box=>{const copy={...box};delete copy.connection_mode;delete copy.last_local_probe;return copy});
 localStorage.setItem(STORAGE_KEY,JSON.stringify(stored));
 if(activeBox)localStorage.setItem(ACTIVE_KEY,activeBox.box_id);else localStorage.removeItem(ACTIVE_KEY)
}
function isPrivateIPv4(host){
 const p=host.split('.').map(Number);
 if(p.length!==4||p.some(n=>!Number.isInteger(n)||n<0||n>255))return false;
 return p[0]===10||(p[0]===172&&p[1]>=16&&p[1]<=31)||(p[0]===192&&p[1]===168)||(p[0]===169&&p[1]===254)
}
function isLocalHostname(host){
 const h=host.toLowerCase().replace(/^\[|\]$/g,'');
 return h==='localhost'||h.endsWith('.local')||isPrivateIPv4(h)||h.startsWith('fe80:')||h.startsWith('fc')||h.startsWith('fd')
}
function normalizeBoxURL(value){
 let raw=(value||'').trim();
 if(!raw)throw new Error(t('enterLocalAddress'));
 if(!/^https?:\/\//i.test(raw))raw='http://'+raw;
 const u=new URL(raw);
 if(u.protocol!=='http:')throw new Error(t('addressHttp'));
 if(!isLocalHostname(u.hostname))throw new Error(t('addressPrivate'));
 if(!u.port)u.port='8090';
 u.pathname='/';u.search='';u.hash='';
 return u.origin
}
function isEmbeddedLocalApp(){
 return location.protocol==='http:' && location.pathname.startsWith('/app/')
}
function encodePairPayload(data){
 const bytes=new TextEncoder().encode(JSON.stringify(data));
 let binary='';bytes.forEach(byte=>binary+=String.fromCharCode(byte));
 return btoa(binary).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'')
}
function iOSLocalAppURL(base,code,fallback=''){
 const u=new URL(base);
 u.pathname='/app/';u.search='';
 const returnURL=location.origin===TRUSTED_APP_ORIGIN?TRUSTED_APP_ORIGIN:'';
 u.hash='pair='+encodePairPayload({v:1,url:base,fallback_url:fallback||'',return_url:returnURL,code});
 return u.toString()
}
function localFetch(base,path,options={},token=''){
 const headers=new Headers(options.headers||{});
 if(token)headers.set('Authorization','Bearer '+token);
 if(options.body&&!(options.body instanceof FormData)&&!headers.has('Content-Type'))headers.set('Content-Type','application/json');
 return fetch(base+path,{
  ...options,headers,mode:'cors',cache:'no-store',targetAddressSpace:'local'
 })
}
async function localJSON(base,path,options={},token=''){
 const response=await localFetch(base,path,options,token);
 const data=await response.json().catch(()=>({}));
 if(!response.ok){const error=new Error(data.error||('HTTP '+response.status));error.status=response.status;throw error}
 return data
}
function bytesToBase64URL(bytes){
 let binary='';for(const byte of bytes)binary+=String.fromCharCode(byte);
 return btoa(binary).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'')
}
function base64URLToBytes(value){
 let raw=String(value||'').replace(/-/g,'+').replace(/_/g,'/');
 while(raw.length%4)raw+='=';
 const binary=atob(raw);
 return Uint8Array.from(binary,c=>c.charCodeAt(0))
}
function concatBytes(...parts){
 const size=parts.reduce((sum,part)=>sum+part.length,0),out=new Uint8Array(size);
 let offset=0;for(const part of parts){out.set(part,offset);offset+=part.length}return out
}
function normalizeRemoteInfo(remote){
 if(!remote?.enabled)return null;
 const channel=String(remote.channel||''),key=String(remote.key||''),keyID=String(remote.key_id||''),relayURL=String(remote.relay_url||'');
 if(!/^[A-Za-z0-9_-]{43}$/.test(channel))return null;
 if(key&&!/^[A-Za-z0-9_-]{43}$/.test(key))return null;
 if(!key&&!/^[A-Za-z0-9_.:-]{16,220}$/.test(keyID))return null;
 let url;try{url=new URL(relayURL)}catch{return null}
 const localDev=['localhost','127.0.0.1'].includes(location.hostname);
 if(url.protocol!=='wss:'&&!(localDev&&url.protocol==='ws:'))return null;
 if(!localDev&&(url.protocol!=='wss:'||url.hostname!=='app.mupibox.de'))return null;
 return {enabled:true,protocol:2,channel,...(key?{key}:{}),...(keyID?{key_id:keyID}:{}),relay_url:url.toString()}
}
function openRemoteSecureDB(){
 return new Promise((resolve,reject)=>{
  if(!window.indexedDB){reject(new Error('IndexedDB unavailable'));return}
  const request=indexedDB.open(REMOTE_SECURE_DB,1);
  request.onupgradeneeded=()=>{const db=request.result;if(!db.objectStoreNames.contains(REMOTE_SECURE_STORE))db.createObjectStore(REMOTE_SECURE_STORE,{keyPath:'id'})};
  request.onsuccess=()=>resolve(request.result);request.onerror=()=>reject(request.error||new Error('secure storage unavailable'))
 })
}
function transactionDone(tx){return new Promise((resolve,reject)=>{tx.oncomplete=()=>resolve();tx.onabort=()=>reject(tx.error||new Error('secure storage aborted'));tx.onerror=()=>reject(tx.error||new Error('secure storage failed'))})}
function remoteKeyID(boxID,channel){return 'remote:'+String(boxID||'unknown')+':'+channel}
async function storeRemotePSK(id,rawBytes){
 if(rawBytes.length!==32)throw new Error('invalid remote key');
 const key=await crypto.subtle.importKey('raw',rawBytes,{name:'HMAC',hash:'SHA-256'},false,['sign','verify']);
 const db=await openRemoteSecureDB();try{
  const tx=db.transaction(REMOTE_SECURE_STORE,'readwrite');tx.objectStore(REMOTE_SECURE_STORE).put({id,key,updated_at:Date.now()});await transactionDone(tx)
 }finally{db.close()}
 return key
}
async function loadRemotePSK(id){
 const db=await openRemoteSecureDB();try{
  const value=await new Promise((resolve,reject)=>{const tx=db.transaction(REMOTE_SECURE_STORE,'readonly'),req=tx.objectStore(REMOTE_SECURE_STORE).get(id);req.onsuccess=()=>resolve(req.result||null);req.onerror=()=>reject(req.error)});
  const key=value?.key;
  if(!key||key.type!=='secret'||key.algorithm?.name!=='HMAC'||key.extractable)throw new Error('remote key unavailable');
  return key
 }finally{db.close()}
}
async function deleteRemotePSK(id){
 if(!id)return;
 try{const db=await openRemoteSecureDB();try{const tx=db.transaction(REMOTE_SECURE_STORE,'readwrite');tx.objectStore(REMOTE_SECURE_STORE).delete(id);await transactionDone(tx)}finally{db.close()}}catch{}
}
async function secureRemoteInfo(boxID,remoteInput){
 const remote=normalizeRemoteInfo(remoteInput);if(!remote)return null;
 if(!remote.key)return remote;
 const raw=base64URLToBytes(remote.key);if(raw.length!==32)throw new Error('invalid remote key');
 const keyID=remote.key_id||remoteKeyID(boxID,remote.channel);
 await storeRemotePSK(keyID,raw);
 return {enabled:true,protocol:2,channel:remote.channel,key_id:keyID,relay_url:remote.relay_url}
}
async function migrateRemoteKeys(){
 let changed=false;
 for(const box of boxes){
  const remote=normalizeRemoteInfo(box.remote);if(!remote?.key)continue;
  try{box.remote=await secureRemoteInfo(box.box_id,remote);changed=true}catch{/* keep local pairing usable; remote stays disabled until secure storage works */}
 }
 if(changed)saveBoxes()
}
function remoteIV(direction,seq){
 const iv=new Uint8Array(12),view=new DataView(iv.buffer);
 view.setUint32(0,direction,false);
 const high=Math.floor(seq/0x100000000),low=seq>>>0;
 view.setUint32(4,high,false);view.setUint32(8,low,false);
 return iv
}
function remoteAAD(channel,direction,seq){
 const label=direction===REMOTE_DIRECTION_APP?'app-to-box':'box-to-app';
 return new TextEncoder().encode(REMOTE_PROTOCOL+'|'+channel+'|'+label+'|'+seq)
}
function encodeHelloPayload(value){return bytesToBase64URL(new TextEncoder().encode(JSON.stringify(value)))}
function decodeHelloPayload(value){
 const raw=base64URLToBytes(value);if(!raw.length||raw.length>2048)throw new Error('invalid handshake');
 return JSON.parse(new TextDecoder().decode(raw))
}
function remoteTranscript(channel,appNonce,boxNonce,appPublic,boxPublic){
 return new TextEncoder().encode([REMOTE_PROTOCOL,channel,appNonce,boxNonce,appPublic,boxPublic].join('\0'))
}
function proofInput(transcript,label){return concatBytes(transcript,new TextEncoder().encode('\0'+label))}
async function remoteProof(pskKey,transcript,label){
 return bytesToBase64URL(new Uint8Array(await crypto.subtle.sign('HMAC',pskKey,proofInput(transcript,label))))
}
async function verifyRemoteProof(pskKey,transcript,label,encoded){
 let proof;try{proof=base64URLToBytes(encoded)}catch{return false}
 if(proof.length!==32)return false;
 return crypto.subtle.verify('HMAC',pskKey,proof,proofInput(transcript,label))
}
async function createRemoteEphemeral(){
 const pair=await crypto.subtle.generateKey({name:'ECDH',namedCurve:'P-256'},false,['deriveBits']);
 const publicRaw=new Uint8Array(await crypto.subtle.exportKey('raw',pair.publicKey));
 if(publicRaw.length!==65)throw new Error('invalid ephemeral key');
 return {privateKey:pair.privateKey,publicKey:bytesToBase64URL(publicRaw)}
}
async function deriveRemoteHKDF(ikm,transcript,label){
 const key=await crypto.subtle.importKey('raw',ikm,'HKDF',false,['deriveBits']);
 const salt=new Uint8Array(await crypto.subtle.digest('SHA-256',transcript));
 const info=new TextEncoder().encode(REMOTE_PROTOCOL+'\0'+label);
 return new Uint8Array(await crypto.subtle.deriveBits({name:'HKDF',hash:'SHA-256',salt,info},key,256))
}
async function deriveRemoteSession(pskKey,privateKey,peerPublicEncoded,transcript){
 const peerRaw=base64URLToBytes(peerPublicEncoded);if(peerRaw.length!==65)throw new Error('invalid peer key');
 const peerKey=await crypto.subtle.importKey('raw',peerRaw,{name:'ECDH',namedCurve:'P-256'},false,[]);
 const shared=new Uint8Array(await crypto.subtle.deriveBits({name:'ECDH',public:peerKey},privateKey,256));
 const binder=new Uint8Array(await crypto.subtle.sign('HMAC',pskKey,proofInput(transcript,'session')));
 const ikm=concatBytes(shared,binder);
 const appToBox=await deriveRemoteHKDF(ikm,transcript,'app-to-box');
 const boxToApp=await deriveRemoteHKDF(ikm,transcript,'box-to-app');
 return {
  tx:await crypto.subtle.importKey('raw',appToBox,{name:'AES-GCM'},false,['encrypt']),
  rx:await crypto.subtle.importKey('raw',boxToApp,{name:'AES-GCM'},false,['decrypt'])
 }
}
async function remoteEncrypt(key,channel,seq,value){
 const plain=new TextEncoder().encode(JSON.stringify(value));
 const data=await crypto.subtle.encrypt({name:'AES-GCM',iv:remoteIV(REMOTE_DIRECTION_APP,seq),additionalData:remoteAAD(channel,REMOTE_DIRECTION_APP,seq),tagLength:128},key,plain);
 return bytesToBase64URL(new Uint8Array(data))
}
async function remoteDecrypt(key,channel,seq,value){
 const cipher=base64URLToBytes(value);
 const data=await crypto.subtle.decrypt({name:'AES-GCM',iv:remoteIV(REMOTE_DIRECTION_BOX,seq),additionalData:remoteAAD(channel,REMOTE_DIRECTION_BOX,seq),tagLength:128},key,cipher);
 return JSON.parse(new TextDecoder().decode(data))
}
class RemoteBoxTransport{
 constructor(box){
  this.box=box;this.remote=normalizeRemoteInfo(box.remote);this.ws=null;this.connectPromise=null;this.ready=false;
  this.readyResolve=null;this.readyReject=null;this.readyTimer=null;this.appNonce='';this.boxNonce='';this.keys=null;this.pskKey=null;
  this.ephemeral=null;this.transcript=null;this.sendSeq=0;this.recvSeq=0;this.pending=new Map();this.sendChain=Promise.resolve()
 }
 signature(){return JSON.stringify(this.remote||{})}
 async ensureReady(){
  if(this.ready&&this.ws?.readyState===WebSocket.OPEN)return;
  if(this.connectPromise)return this.connectPromise;
  this.connectPromise=this.connect();
  try{return await this.connectPromise}finally{if(!this.ready)this.connectPromise=null}
 }
 connect(){
  if(!this.remote?.key_id)return Promise.reject(Object.assign(new Error(t('remoteUnavailable')),{remote:true}));
  return new Promise((resolve,reject)=>{
   let settled=false;
   const fail=error=>{
    if(settled)return;settled=true;clearTimeout(this.readyTimer);this.readyReject=null;this.readyResolve=null;
    const err=error instanceof Error?error:new Error(t('remoteUnavailable'));err.remote=true;reject(err)
   };
   this.readyResolve=()=>{if(settled)return;settled=true;clearTimeout(this.readyTimer);this.readyResolve=null;this.readyReject=null;this.ready=true;resolve()};
   this.readyReject=fail;
   this.readyTimer=setTimeout(()=>{fail(new Error(t('remoteUnavailable')));this.close()},9000);
   let ws;try{ws=new WebSocket(this.remote.relay_url)}catch(error){fail(error);return}
   this.ws=ws;
   ws.onopen=()=>ws.send(JSON.stringify({type:'register',role:'app',channel:this.remote.channel}));
   ws.onmessage=event=>{this.handleMessage(event.data).catch(()=>this.close())};
   ws.onerror=()=>{if(!this.ready)fail(new Error(t('remoteUnavailable'))) };
   ws.onclose=()=>{if(!this.ready)fail(new Error(t('remoteUnavailable')));this.failPending(new Error(t('remoteUnavailable')));this.ready=false;this.keys=null;this.pskKey=null;this.ephemeral=null;this.transcript=null;this.connectPromise=null;this.appNonce='';this.boxNonce='';this.sendChain=Promise.resolve()};
  })
 }
 async startHello(){
  if(this.appNonce||!this.ws||this.ws.readyState!==WebSocket.OPEN)return;
  this.pskKey=await loadRemotePSK(this.remote.key_id);
  this.ephemeral=await createRemoteEphemeral();
  this.appNonce=bytesToBase64URL(crypto.getRandomValues(new Uint8Array(16)));
  this.ws.send(JSON.stringify({type:'hello',channel:this.remote.channel,nonce:this.appNonce,payload:encodeHelloPayload({v:2,step:'init',pub:this.ephemeral.publicKey})}))
 }
 async handleMessage(raw){
  const msg=JSON.parse(String(raw||'{}'));
  if(msg.channel&&msg.channel!==this.remote.channel)return;
  if(msg.type==='peer_connected'){await this.startHello();return}
  if(msg.type==='peer_offline'){const err=Object.assign(new Error(t('remoteUnavailable')),{remote:true});if(this.readyReject)this.readyReject(err);this.close();return}
  if(msg.type==='replaced'||msg.type==='error'){this.close();return}
  if(msg.type==='hello'){
   if(!this.appNonce||!this.pskKey||!this.ephemeral)return;
   const payload=decodeHelloPayload(String(msg.payload||''));if(Number(payload.v)!==2)return;
   if(payload.step==='response'){
    const boxNonce=String(msg.nonce||''),boxPublic=String(payload.pub||'');
    if(!/^[A-Za-z0-9_-]{22}$/.test(boxNonce)||!/^[A-Za-z0-9_-]{87}$/.test(boxPublic)||!/^[A-Za-z0-9_-]{43}$/.test(String(payload.proof||'')))return;
    const transcript=remoteTranscript(this.remote.channel,this.appNonce,boxNonce,this.ephemeral.publicKey,boxPublic);
    if(!await verifyRemoteProof(this.pskKey,transcript,'box-proof',String(payload.proof)))throw new Error('remote box authentication failed');
    this.keys=await deriveRemoteSession(this.pskKey,this.ephemeral.privateKey,boxPublic,transcript);
    this.boxNonce=boxNonce;this.transcript=transcript;
    const proof=await remoteProof(this.pskKey,transcript,'app-proof');
    this.ws.send(JSON.stringify({type:'hello',channel:this.remote.channel,nonce:this.appNonce,payload:encodeHelloPayload({v:2,step:'proof',proof})}));
    return
   }
   if(payload.step==='ready'){
    if(!this.keys||!this.transcript||String(msg.nonce||'')!==this.boxNonce)return;
    if(!await verifyRemoteProof(this.pskKey,this.transcript,'ready-proof',String(payload.proof||'')))throw new Error('remote ready authentication failed');
    this.sendSeq=0;this.recvSeq=0;this.ephemeral=null;if(this.readyResolve)this.readyResolve();return
   }
   return
  }
  if(msg.type!=='data'||!this.ready||!this.keys)return;
  const seq=Number(msg.seq||0);if(!Number.isSafeInteger(seq)||seq<=this.recvSeq)return;
  const response=await remoteDecrypt(this.keys.rx,this.remote.channel,seq,String(msg.payload||''));
  this.recvSeq=seq;
  const pending=this.pending.get(response.id);if(!pending)return;
  this.pending.delete(response.id);clearTimeout(pending.timer);
  if(Number(response.status)>=400){
   const message=response.body?.error||response.error||('HTTP '+response.status);
   const error=Object.assign(new Error(message),{status:Number(response.status),remote:true});pending.reject(error)
  }else pending.resolve(response.body??{})
 }
 async request(path,options={}){
  await this.ensureReady();
  const id=crypto.randomUUID?crypto.randomUUID():bytesToBase64URL(crypto.getRandomValues(new Uint8Array(18)));
  let body;
  if(options.body!==undefined&&options.body!==null&&options.body!==''){
   if(typeof options.body==='string')body=JSON.parse(options.body);else body=options.body
  }
  const payload={id,method:String(options.method||'GET').toUpperCase(),path};if(body!==undefined)payload.body=body;
  const responsePromise=new Promise((resolve,reject)=>{
   const timer=setTimeout(()=>{this.pending.delete(id);reject(Object.assign(new Error(t('remoteUnavailable')),{remote:true}))},8000);
   this.pending.set(id,{resolve,reject,timer})
  });
  this.sendChain=this.sendChain.then(async()=>{
   if(!this.ready||this.ws?.readyState!==WebSocket.OPEN)throw Object.assign(new Error(t('remoteUnavailable')),{remote:true});
   const seq=++this.sendSeq,ciphertext=await remoteEncrypt(this.keys.tx,this.remote.channel,seq,payload);
   this.ws.send(JSON.stringify({type:'data',channel:this.remote.channel,seq,payload:ciphertext}))
  });
  try{await this.sendChain}catch(error){
   const pending=this.pending.get(id);if(pending){this.pending.delete(id);clearTimeout(pending.timer);pending.reject(error)}
  }
  return responsePromise
 }
 failPending(error){
  for(const pending of this.pending.values()){clearTimeout(pending.timer);pending.reject(Object.assign(error,{remote:true}))}
  this.pending.clear()
 }
 close(){
  clearTimeout(this.readyTimer);this.readyTimer=null;this.ready=false;this.keys=null;this.pskKey=null;this.ephemeral=null;this.transcript=null;this.appNonce='';this.boxNonce='';
  try{if(this.ws&&this.ws.readyState<2)this.ws.close()}catch{}
  this.ws=null;this.connectPromise=null;this.sendChain=Promise.resolve();this.failPending(new Error(t('remoteUnavailable')))
 }
}
function closeRemoteTransport(boxID){
 const transport=remoteTransports.get(boxID);if(transport){transport.close();remoteTransports.delete(boxID)}
}
function remoteTransportFor(box){
 const remote=normalizeRemoteInfo(box?.remote);if(!remote)return null;
 const signature=JSON.stringify(remote),existing=remoteTransports.get(box.box_id);
 if(existing&&existing.signature()===signature)return existing;
 if(existing)existing.close();
 const next=new RemoteBoxTransport({...box,remote});remoteTransports.set(box.box_id,next);return next
}
async function remoteJSON(box,path,options={}){
 const transport=remoteTransportFor(box);if(!transport)throw Object.assign(new Error(t('remoteUnavailable')),{remote:true});
 const result=await transport.request(path,options);box.connection_mode='remote';return result
}
function boxURLs(box){
 const result=[];
 for(const value of [box?.last_working_url,box?.base_url,box?.fallback_url]){
  if(value&&!result.includes(value))result.push(value)
 }
 return result
}
async function boxFetch(box,path,options={}){
 let lastError=null;
 for(const base of boxURLs(box)){
  try{
   const response=await localFetch(base,path,options,box.token);
   box.last_working_url=base;
   return response
  }catch(error){lastError=error}
 }
 throw lastError||new Error(t('boxUnreachable'))
}
async function boxJSON(box,path,options={}){
 const remote=normalizeRemoteInfo(box?.remote),method=String(options.method||'GET').toUpperCase();
 const now=Date.now(),probeLocal=box.connection_mode!=='remote'||(method==='GET'&&now-Number(box.last_local_probe||0)>30000);
 if(remote&&box.connection_mode==='remote'&&!probeLocal)return remoteJSON(box,path,options);
 let response,controller=null,timer=null;
 try{
  let localOptions=options;
  if(remote&&method==='GET'){
   controller=new AbortController();timer=setTimeout(()=>controller.abort(),1800);
   localOptions={...options,signal:controller.signal};box.last_local_probe=now
  }
  response=await boxFetch(box,path,localOptions)
 }catch(localError){
  if(remote){
   try{return await remoteJSON(box,path,options)}
   catch(remoteError){remoteError.localError=localError;throw remoteError}
  }
  throw localError
 }finally{if(timer)clearTimeout(timer)}
 const data=await response.json().catch(()=>({}));
 if(!response.ok){const error=new Error(data.error||('HTTP '+response.status));error.status=response.status;throw error}
 box.connection_mode='local';closeRemoteTransport(box.box_id);
 return data
}
async function boxJSONOnce(box,path,options){
 const remote=normalizeRemoteInfo(box?.remote);
 if(remote&&box.connection_mode==='remote')return remoteJSON(box,path,options);
 const base=boxURLs(box)[0];
 if(!base)throw new Error(t('boxUnreachable'));
 return localJSON(base,path,options,box.token)
}
function decodeHandoffFragment(){
 const match=location.hash.match(/^#handoff=([^&]+)/);if(!match)return null;
 try{
  let raw=match[1].replace(/-/g,'+').replace(/_/g,'/');while(raw.length%4)raw+='=';
  const binary=atob(raw),bytes=Uint8Array.from(binary,c=>c.charCodeAt(0));
  const data=JSON.parse(new TextDecoder().decode(bytes));return data&&data.v===1?data:null
 }catch{return null}
}
function decodePairFragment(){
 const match=location.hash.match(/^#pair=([^&]+)/);
 if(!match)return null;
 try{
  let raw=match[1].replace(/-/g,'+').replace(/_/g,'/');
  while(raw.length%4)raw+='=';
  const binary=atob(raw);
  const bytes=Uint8Array.from(binary,c=>c.charCodeAt(0));
  const data=JSON.parse(new TextDecoder().decode(bytes));
  return data&&data.v===1?data:null
 }catch{return null}
}
function clearPairFragment(){
 if(location.hash.startsWith('#pair=')||location.hash.startsWith('#handoff='))history.replaceState(null,'',location.pathname+location.search)
}
function updateBoxFromInfo(box,info){
 box.hostname=info.hostname||box.hostname||'MuPiBox';
 box.version=info.version||box.version||'';
 box.tts_enabled=!!info.tts_enabled;
 box.app_icon_custom=!!info.app_icon_custom;
 box.app_icon_revision=info.app_icon_revision||'';
 if(info.pairing_scope)box.pairing_scope=info.pairing_scope;
 if(info.wifi)box.wifi={...info.wifi};
 if(info.mupihat)box.mupihat={...info.mupihat};
 return box
}
function statusChipData(box){
 const chips=[];
 if(!box?.online)return chips;
 const wifi=box?.wifi||{};
 if(wifi.connected){
  const quality=Number(wifi.quality_percent);
  const text=Number.isFinite(quality)&&quality>0?t('wifi')+' '+Math.round(quality)+' %':t('wifi');
  chips.push({kind:'wifi',icon:'⌁',text,title:Number.isFinite(Number(wifi.signal_dbm))&&Number(wifi.signal_dbm)!==0?t('signal')+' '+wifi.signal_dbm+' dBm':t('wifiConnected')});
 }
 const hat=box?.mupihat||{};
 if(hat.hardware_available){
  if(hat.battery_present){
   const percent=Number(hat.battery_percent);
   let text=Number.isFinite(percent)?Math.max(0,Math.min(100,Math.round(percent)))+' %':t('battery');
   if(hat.charging)text=t('charging')+' · '+text;
   else if(hat.external_power)text=t('power')+' · '+text;
   chips.push({kind:'battery',icon:hat.charging?'↯':'▰',text,title:hat.charging?t('batteryCharging'):hat.external_power?t('externalPower'):t('runningBattery')});
  }else{
   chips.push({kind:'hat',icon:'H',text:hat.external_power?t('hatPower'):'HAT',title:t('hatDetected')});
  }
 }
 return chips
}
function renderStatusChips(root,box){
 if(!root)return;
 root.replaceChildren();
 statusChipData(box).forEach(item=>{
  const chip=document.createElement('span');chip.className='status-chip '+item.kind;chip.title=item.title||'';
  const icon=document.createElement('i');icon.textContent=item.icon;
  const text=document.createElement('span');text.textContent=item.text;
  chip.append(icon,text);root.append(chip)
 })
}
function showPairView(){
 clearTimeout(pollTimer);clearTimeout(listPollTimer);
 resetProfileEditor();
 $('pair-view').hidden=false;$('dashboard-view').hidden=true
}
function showBoxesHome(){
 resetProfileEditor();clearTimeout(pollTimer);
 $('pair-view').hidden=true;$('dashboard-view').hidden=false;
 $('boxes-view').hidden=false;$('box-detail-view').hidden=true;
 renderBoxList();refreshBoxList(true)
}
function openBox(id){
 const box=boxes.find(item=>item.box_id===id);
 if(!box)return;
 clearTimeout(listPollTimer);
 activeBox=box;saveBoxes();
 $('pair-view').hidden=true;$('dashboard-view').hidden=false;
 $('boxes-view').hidden=true;$('box-detail-view').hidden=false;
 renderActiveBox();refreshStatus(true)
}
function clearIconCache(boxID){
 const cached=iconCache.get(boxID);
 if(cached?.url)URL.revokeObjectURL(cached.url);
 iconCache.delete(boxID)
}
async function boxIconURL(box){
 if(!box?.app_icon_custom||!box.app_icon_revision)return DEFAULT_ICON;
 const cached=iconCache.get(box.box_id);
 if(cached&&cached.revision===box.app_icon_revision)return cached.url;
 clearIconCache(box.box_id);
 try{
  const response=await boxFetch(box,'/api/app/icon');
  if(!response.ok)return DEFAULT_ICON;
  const blob=await response.blob();
  const url=URL.createObjectURL(blob);
  iconCache.set(box.box_id,{revision:box.app_icon_revision,url});
  return url
 }catch{return DEFAULT_ICON}
}
async function applyBoxIcon(img,box){
 if(!img||!box)return;
 const wantedID=box.box_id;
 const url=await boxIconURL(box);
 if(img.dataset.boxId===wantedID||!img.dataset.boxId)img.src=url
}
function boxStatusLabel(box){
 if(box.online)return box.connection_mode==='remote'?t('remoteOnline'):t('online');
 if(box.auth_error)return t('reconnect');
 return t('unreachable')
}
function renderBoxList(){
 const root=$('box-list');root.replaceChildren();
 if(!boxes.length){
  const empty=document.createElement('section');empty.className='panel empty-boxes';
  const title=document.createElement('strong');title.textContent=t('noBoxTitle');
  const body=document.createElement('span');body.textContent=t('noBoxBody');
  empty.append(title,body);root.append(empty);return
 }
 boxes.forEach(box=>{
  const card=document.createElement('article');card.className='box-list-card'+(box.online?' online':'');card.dataset.boxId=box.box_id;
  const open=document.createElement('button');open.type='button';open.className='box-card-open';open.onclick=()=>openBox(box.box_id);
  const imageWrap=document.createElement('span');imageWrap.className='box-card-image';
  const img=document.createElement('img');img.src=DEFAULT_ICON;img.alt='';img.dataset.boxId=box.box_id;imageWrap.append(img);
  const text=document.createElement('span');text.className='box-card-text';
  const kicker=document.createElement('small');kicker.textContent='MuPiBox';
  const name=document.createElement('strong');name.textContent=box.hostname||box.name||'MuPiBox';
  const state=document.createElement('span');state.className='box-card-state';
  const dot=document.createElement('i');dot.className='dot'+(box.online?' online':'');
  const stateText=document.createElement('em');stateText.textContent=boxStatusLabel(box);
  state.append(dot,stateText);
  const chips=document.createElement('span');chips.className='status-chips compact';
  renderStatusChips(chips,box);
  text.append(kicker,name,state,chips);
  const arrow=document.createElement('b');arrow.textContent='›';
  open.append(imageWrap,text,arrow);
  const edit=document.createElement('button');edit.type='button';edit.className='box-card-edit';edit.setAttribute('aria-label',t('changeImageAria'));edit.textContent='✎';edit.onclick=()=>openIconEditor(box);
  card.append(open,edit);root.append(card);
  applyBoxIcon(img,box)
 })
}
async function refreshBoxList(silent=false){
 clearTimeout(listPollTimer);
 if($('boxes-view').hidden||!boxes.length)return;
 await Promise.all(boxes.map(async box=>{
  try{
   const [health,info]=await Promise.all([boxJSON(box,'/api/health'),boxJSON(box,'/api/app/info')]);
   void health;
   box.online=true;box.auth_error=false;updateBoxFromInfo(box,info)
  }catch(error){
   box.online=false;box.auth_error=error?.status===401;
   if(!silent&&error?.status!==401)showToast(await friendlyNetworkError(error))
  }
 }));
 saveBoxes();renderBoxList();
 if(!$('boxes-view').hidden)listPollTimer=setTimeout(()=>refreshBoxList(true),5000)
}
function renderActiveBox(){
 if(!activeBox)return;
 $('box-name').textContent=activeBox.hostname||activeBox.name||'MuPiBox';
 $('box-state').textContent=boxStatusLabel(activeBox);
 $('online-dot').classList.toggle('online',!!activeBox.online);
 $('poweroff-box').disabled=!activeBox.online;
 $('reboot-box').disabled=!activeBox.online;
 renderStatusChips($('box-status-chips'),activeBox);
 renderAudioOutput(null);
 $('tts-card').hidden=!activeBox.tts_enabled;
 if($('parent-controls'))$('parent-controls').hidden=activeBox.pairing_scope!=='parent';
 resetSharedActions();resetProfileEditor();
 $('parent-status').replaceChildren();$('parent-history').replaceChildren();$('parent-profile-current').textContent='';
 const image=$('box-image');image.dataset.boxId=activeBox.box_id;image.src=DEFAULT_ICON;applyBoxIcon(image,activeBox);
 $('open-local-admin').onclick=()=>{
  const base=activeBox.last_working_url||activeBox.base_url;
  if(base)window.open(base+'/admin/','_blank','noopener')
 }
}
function upsertBox(box){
 const index=boxes.findIndex(item=>item.box_id===box.box_id);
 if(index>=0)boxes[index]={...boxes[index],...box};else boxes.push(box);
 activeBox=boxes.find(item=>item.box_id===box.box_id);
 saveBoxes();openBox(activeBox.box_id)
}
async function pairBox(){
 const button=$('pair-button');button.disabled=true;pairMessage('');
 try{
  const preferred=normalizeBoxURL($('pair-url').value);
  const fallback=pendingPairFallback?normalizeBoxURL(pendingPairFallback):'';
  const code=$('pair-code').value.replace(/\D/g,'');
  if(code.length!==6)throw new Error(t('pairCodeSix'));
  pairMessage(t('pairing'));
  if(isIOSDevice() && location.protocol==='https:' && preferred.startsWith('http://')){
   location.href=iOSLocalAppURL(preferred,code,fallback);
   return
  }
  let result=null,lastError=null,usedBase='';
  for(const base of [...new Set([preferred,fallback].filter(Boolean))]){
   try{
    const enteredName=String($('device-name')?.value||'').trim().slice(0,80);
    if(enteredName){try{localStorage.setItem(DEVICE_NAME_KEY,enteredName)}catch{}}
    result=await localJSON(base,'/api/app/pair',{
     method:'POST',
     body:JSON.stringify({code,name:enteredName||await detectedDeviceName()})
    });
    usedBase=base;break
   }catch(error){lastError=error;if(error.status)break}
  }
  if(!result)throw lastError||new Error(t('connectionFailed'));
  const pairedBox={
   box_id:result.box_id,
   hostname:result.hostname||'MuPiBox',
   version:result.version||'',
   tts_enabled:!!result.tts_enabled,
   app_icon_custom:!!result.app_icon_custom,
   app_icon_revision:result.app_icon_revision||'',
   pairing_scope:result.pairing?.scope||'control',
   base_url:preferred,
   fallback_url:fallback&&fallback!==preferred?fallback:'',
   last_working_url:usedBase,
   token:result.token,
   remote:normalizeRemoteInfo(result.remote),
   online:true
  };
  if(isEmbeddedLocalApp()&&pendingPairReturnURL===TRUSTED_APP_ORIGIN){
   const handoff=encodePairPayload({v:1,box:pairedBox});
   pendingPairReturnURL='';location.replace(TRUSTED_APP_ORIGIN+'/#handoff='+handoff);return
  }
  pairedBox.remote=await secureRemoteInfo(pairedBox.box_id,pairedBox.remote);
  upsertBox(pairedBox);
  pendingPairFallback='';pendingPairReturnURL='';clearPairFragment();pairMessage('');showToast(t('connected'))
 }catch(error){pairMessage(await friendlyNetworkError(error))}
 finally{button.disabled=false}
}
let sharedActions=[],sharedActionsBox='',sharedActionsAt=0,sharedActionsBusy=false;
function resetSharedActions(){
 sharedActions=[];sharedActionsBox='';sharedActionsAt=0;
 $('shared-actions-card').hidden=true;$('shared-action-result').textContent='';$('shared-action-image').hidden=true;$('shared-action-image').removeAttribute('src');
}
function renderSharedActionSelection(){
 const spec=sharedActions.find(c=>c.command===$('shared-action-select').value);
 const field=$('shared-action-args');$('shared-action-args-label').hidden=!spec?.args;
 $('shared-action-args-title').textContent=spec?.args||'';field.value='';field.placeholder=spec?.example||'';
}
async function refreshSharedActions(box,force=false){
 if(!box||activeBox?.box_id!==box.box_id||(!force&&sharedActionsBox===box.box_id&&Date.now()-sharedActionsAt<60000))return;
 sharedActionsBox=box.box_id;sharedActionsAt=Date.now();
 try{
  const result=await boxJSON(box,'/api/app/actions');
  if(activeBox?.box_id!==box.box_id)return;
  if(!Array.isArray(result.commands))return;
  const previous=$('shared-action-select').value;
  sharedActions=result.commands.filter(c=>typeof c.command==='string'&&typeof c.de==='string'&&typeof c.en==='string');
  const select=$('shared-action-select');select.replaceChildren();
  sharedActions.filter(c=>c.command!=='/help').forEach(c=>{
   const option=document.createElement('option');option.value=c.command;option.textContent=currentLanguage==='de'?c.de:c.en;select.append(option)
  });
  if(sharedActions.some(c=>c.command===previous)){select.value=previous}else renderSharedActionSelection();
  $('shared-actions-card').hidden=!sharedActions.length;
 }catch(error){if(activeBox?.box_id===box.box_id&&[401,403,404].includes(error?.status))$('shared-actions-card').hidden=true}
}
async function runSharedAction(help=false){
 if(!activeBox||sharedActionsBusy)return;
 const box=activeBox,spec=sharedActions.find(c=>c.command===$('shared-action-select').value);
 if(!help&&!spec)return;
 const confirmed=!help&&spec.confirm?window.confirm(t('confirmAction')):false;
 if(!help&&spec.confirm&&!confirmed)return;
 const arg=$('shared-action-args').value.trim(),command=help?'/help':spec.command+(spec.args&&arg?' '+arg:'');
 sharedActionsBusy=true;$('shared-action-run').disabled=true;$('shared-action-help').disabled=true;
 try{
  if(!help&&spec.command==='/spotify_connect'){
   const base=box.last_working_url||box.base_url;
   if(base){window.open(base+'/admin/#providers/spotify','_blank','noopener');$('shared-action-result').textContent=currentLanguage==='de'?'Spotify-Anmeldung im lokalen Admin.':'Spotify sign-in in local Admin.'}
   return
  }
  if(!help&&spec.command==='/login'){
   $('shared-action-result').textContent=currentLanguage==='de'?'Die Eltern-App ist bereits gekoppelt.':'The parent app is already paired.';
   return
  }
  if(!help&&spec.command==='/screen'){
   $('shared-action-image').hidden=true;$('shared-action-image').removeAttribute('src');
   const start=await boxJSON(box,'/api/app/screenshot/start',{method:'POST',body:'{}'});
   if(typeof start.id!=='string'||!Number.isInteger(start.chunks)||start.chunks<1||start.chunks>20)throw new Error('Screenshot unavailable');
   let data='';
   for(let index=0;index<start.chunks;index++){
    if(activeBox?.box_id!==box.box_id)return;
    const chunk=await boxJSON(box,'/api/app/screenshot/chunk',{method:'POST',body:JSON.stringify({id:start.id,index})});
    if(typeof chunk.data!=='string'||chunk.data.length>7680)throw new Error('Invalid screenshot');
    data+=chunk.data;
   }
   if(activeBox?.box_id===box.box_id){$('shared-action-image').src='data:image/jpeg;base64,'+data;$('shared-action-image').hidden=false;$('shared-action-result').textContent=''}
   return
  }
  const result=await boxJSONOnce(box,'/api/app/actions/run',{method:'POST',body:JSON.stringify({command,language:currentLanguage,confirmed})});
  if(activeBox?.box_id===box.box_id){$('shared-action-result').textContent=result.message||'';if(!help)void refreshParentControls(true)}
 }catch(error){if(activeBox?.box_id===box.box_id)$('shared-action-result').textContent=await friendlyNetworkError(error)}
 finally{sharedActionsBusy=false;$('shared-action-run').disabled=false;$('shared-action-help').disabled=false}
}
const PROFILE_DAYS=['mon','tue','wed','thu','fri','sat','sun'];
let profileEditorGeneration=0,profileEditorBusy=false,profileEditorList=null,profileEditorDetail=null;
function profileDayLabel(day){
 const i=PROFILE_DAYS.indexOf(day);
 return i<0?day:new Intl.DateTimeFormat(currentLanguage,{weekday:'short',timeZone:'UTC'}).format(new Date(Date.UTC(2024,0,1+i)))
}
function currentProfileEditor(box,generation){
 return activeBox===box&&activeBox?.pairing_scope==='parent'&&!$('box-detail-view').hidden&&$('parent-profile-editor').open&&generation===profileEditorGeneration
}
function resetProfileEditor(){
 profileEditorGeneration++;profileEditorList=null;profileEditorDetail=null;profileEditorBusy=false;
 $('profile-choice').replaceChildren();$('profile-details').disabled=true;$('profile-details').hidden=true;$('profile-create-fields').disabled=true;
 $('profile-editor-result').textContent='';$('profile-new-id').value='';$('profile-new-name').value='';
 $('parent-profile-editor').open=false;
}
function profileEditorControls(enabled){
 $('profile-details').disabled=!enabled||!profileEditorDetail;$('profile-details').hidden=!profileEditorDetail;
 $('profile-create-fields').disabled=!enabled||!profileEditorList||profileEditorList.profiles.length>=profileEditorList.max_profiles;
 $('profile-choice').disabled=!enabled;$('profile-refresh').disabled=profileEditorBusy
}
function makeProfileOption(id,name){
 const option=document.createElement('option');option.value=id;option.textContent=name;return option
}
function profileLimits(detail,kind){
 return (kind==='listen'?detail?.listening_limits:kind==='game'?detail?.game_limits:detail?.photo_limits)||{}
}
function renderProfileDay(){
 const detail=profileEditorDetail,kind=$('profile-limit-type').value,day=$('profile-day').value;
 if(!detail)return;
 $('profile-limit-value').value=String(profileLimits(detail,kind)[day]??0);
 $('profile-photo-free').disabled=detail.photo_mode!=='on';
 $('profile-extend').disabled=kind==='photo'&&detail.photo_mode!=='on';
 const windows=(detail.quiet_windows||[]).filter(w=>w.enabled&&(w.weekdays||[]).includes(day));
 $('profile-quiet-start').value=windows[0]?.start||'20:00';$('profile-quiet-end').value=windows[0]?.end||'07:00';
}
function renderProfileDetails(detail){
 profileEditorDetail=detail;
 const isBox=detail.id==='box';
 $('profile-global-policy').hidden=!isBox||!detail.policy_revision;
 $('profile-listening-enabled').checked=!!detail.listening_enabled;
 $('profile-game-enabled').checked=!!detail.game_enabled;
 $('profile-schedule-enabled').checked=!!detail.schedule_enabled;
 $('profile-allowed-start').value=detail.allowed_start||'06:00';
 $('profile-allowed-end').value=detail.allowed_end||'21:00';
 $('profile-active-status').textContent=(detail.active?t('profileActive'):t('profileInactive'))+(detail.enabled?'':' · '+t('profileParentDisabled'));
 $('profile-name-label').hidden=isBox;$('profile-name').value=isBox?'':detail.name;$('profile-rename').hidden=isBox;$('profile-delete').hidden=isBox;
 $('profile-delete').disabled=detail.active;$('profile-activate').disabled=detail.active;
 $('profile-photo-mode').value=detail.photo_mode||'off';
 const daySelect=$('profile-day'),oldDay=daySelect.value;
 daySelect.replaceChildren(...PROFILE_DAYS.map(d=>makeProfileOption(d,profileDayLabel(d))));
 daySelect.value=PROFILE_DAYS.includes(oldDay)?oldDay:'mon';
 const table=document.createElement('table'),head=document.createElement('thead'),header=document.createElement('tr');
 for(const key of ['profileDay','profileListen','profileGames','profilePhotos']){const th=document.createElement('th');th.textContent=t(key);header.append(th)}
 head.append(header);table.append(head);
 const body=document.createElement('tbody');
 for(const day of PROFILE_DAYS){
  const row=document.createElement('tr'),label=document.createElement('th');label.scope='row';label.textContent=profileDayLabel(day);row.append(label);
  for(const kind of ['listen','game','photo']){
   const cell=document.createElement('td'),value=profileLimits(detail,kind)[day]||0;
   const enabled=kind==='listen'?detail.listening_enabled:kind==='game'?detail.game_enabled:detail.photo_mode==='on';
   cell.textContent=enabled?String(value):'—';if(!enabled)cell.title=t('profileLimitDisabled')+': '+value;
   row.append(cell)
  }body.append(row)
 }
 table.append(body);$('profile-week-table').replaceChildren(table);
 const last=(detail.history||[]).at(-1)||{},photos=detail.photo_today||{};
 $('profile-today').replaceChildren(
  parentStatusItem(t('profileListen'),parentDuration(last.listening_seconds||0)),
  parentStatusItem(t('profileGames'),parentDuration(last.game_seconds||0)),
  parentStatusItem(t('profilePhotos'),parentDuration(photos.used_seconds_today||0))
 );
 const quiet=$('profile-quiet-list');quiet.replaceChildren();
 for(const win of detail.quiet_windows||[]){
  const row=document.createElement('div'),label=document.createElement('span'),value=document.createElement('strong');
  label.textContent=win.name+' · '+(win.weekdays||[]).map(profileDayLabel).join(', ');
  value.textContent=win.start+'–'+win.end+(win.enabled?'':' · '+t('profileOff'));row.append(label,value);quiet.append(row)
 }
 if(!quiet.children.length){const p=document.createElement('p');p.textContent=t('profileNoQuiet');quiet.append(p)}
 $('profile-quiet-edit').hidden=isBox&&!detail.policy_revision;
 if(isBox&&!detail.policy_revision){const p=document.createElement('p');p.textContent=t('profileGlobalQuiet');quiet.append(p)}
 const history=$('profile-week-history');history.replaceChildren();
 for(const d of detail.history||[]){
  const row=document.createElement('div'),date=document.createElement('span'),usage=document.createElement('strong');
  date.textContent=d.date;usage.textContent=t('profileListen')+': '+parentDuration(d.listening_seconds)+' · '+t('profileGames')+': '+parentDuration(d.game_seconds);row.append(date,usage);history.append(row)
 }
 renderProfileDay();
}
async function loadProfileEditor({reloadList=true,preferred='',keepMessage=false}={}){
 const box=activeBox;if(!box||box.pairing_scope!=='parent'||!$('parent-profile-editor').open)return;
 const generation=++profileEditorGeneration;
 profileEditorBusy=true;profileEditorDetail=null;profileEditorControls(false);
 if(!keepMessage)$('profile-editor-result').textContent=t('connecting');
 try{
  if(reloadList||!profileEditorList){
   const list=await boxJSON(box,'/api/app/parent/profiles');
   if(!currentProfileEditor(box,generation))return;
   if(!Array.isArray(list.profiles)||!Number.isInteger(list.max_profiles))throw new Error(t('profileUnsupported'));
   profileEditorList=list;
   const select=$('profile-choice'),wanted=preferred||select.value||list.active||'box';
   select.replaceChildren(makeProfileOption('box',t('profileBox')+(list.active==='box'?' *':'')));
   for(const p of list.profiles)select.append(makeProfileOption(p.id,p.name+(p.id===list.active?' *':'')));
   select.value=[...select.options].some(o=>o.value===wanted)?wanted:(list.active||'box')
  }
  const id=$('profile-choice').value;
  const detail=await boxJSON(box,'/api/app/parent/profile',{method:'POST',body:JSON.stringify({id})});
  if(!currentProfileEditor(box,generation)||detail.id!==id)return;
  renderProfileDetails(detail);if(!keepMessage)$('profile-editor-result').textContent='';
 }catch(error){
  if(currentProfileEditor(box,generation)){
   profileEditorDetail=null;profileEditorList=null;$('profile-choice').replaceChildren();
   $('profile-editor-result').textContent=error?.status===404?t('profileUnsupported'):await friendlyNetworkError(error)
  }
 }finally{
  if(currentProfileEditor(box,generation)){profileEditorBusy=false;profileEditorControls(true)}
 }
}
function profileEditorInputNumber(id,min,max){
 const raw=$(id).value,n=Number(raw);return raw!==''&&Number.isInteger(n)&&n>=min&&n<=max?n:null
}
function profileEditorAction(action){
 if(profileEditorBusy||!profileEditorList)return;
 const d=profileEditorDetail,id=d?.id,isBox=id==='box',ref=isBox?'box':'id:'+id;
 const day=$('profile-day').value,kind=$('profile-limit-type').value;
 let command='',preferred=id,target=isBox?t('profileBox'):d?.name;
 if(isBox&&['listenmode','gamemode','schedule','quiet','quietoff'].includes(action)){
  if(!d.policy_revision)return;
  const patch={revision:d.policy_revision,confirmed:true};
  if(action==='listenmode'||action==='gamemode'){
   patch.action=action==='listenmode'?'listening_enabled':'game_enabled';
   patch.enabled=$(action==='listenmode'?'profile-listening-enabled':'profile-game-enabled').checked
  }else if(action==='schedule'){
   patch.action='schedule';patch.enabled=$('profile-schedule-enabled').checked;patch.start=$('profile-allowed-start').value;patch.end=$('profile-allowed-end').value;
   if(!patch.start||!patch.end||(patch.enabled&&patch.start===patch.end)){$('profile-editor-result').textContent=t('profileInvalid');return}
  }else{
   patch.action='quiet_day';patch.weekday=day;
   if(action==='quiet'){patch.start=$('profile-quiet-start').value;patch.end=$('profile-quiet-end').value;if(!patch.start||!patch.end||patch.start===patch.end){$('profile-editor-result').textContent=t('profileInvalid');return}}
  }
  if(window.confirm(t('profileConfirm')+' '+target+'?'))void runProfileEditorCommand('',id,action,patch);
  return
 }

 if(action==='create'){
  const newID=$('profile-new-id').value.trim(),name=$('profile-new-name').value.trim();
  if(!/^[a-z0-9][a-z0-9_-]{0,31}$/.test(newID)||newID==='box'||!name||/[\r\n\t]/.test(name)||[...name].length>40){$('profile-editor-result').textContent=t('profileInvalid');return}
  if(profileEditorList.profiles.some(p=>p.id===newID)){$('profile-editor-result').textContent=t('profileExists');return}
  command='/useradd '+newID+' '+name;preferred=newID;target=name
 }else if(!d)return;
 else if(action==='activate')command='/user '+ref;
 else if(action==='delete'&&!isBox&&!d.active){command='/userdelete '+id;preferred='box'}
 else if(action==='rename'&&!isBox){
  const name=$('profile-name').value.trim();if(!name||/[\r\n\t]/.test(name)||[...name].length>40){$('profile-editor-result').textContent=t('profileInvalid');return}
  command='/useradd '+id+' '+name
 }else if(action==='limit'){
  const n=profileEditorInputNumber('profile-limit-value',0,1440);
  if(n===null||!PROFILE_DAYS.includes(day)){$('profile-editor-result').textContent=t('profileInvalid');return}
  command=kind==='photo'?'/photolimit set '+day+' '+n+' '+ref:(kind==='listen'?(isBox?'/limit':'/userlimit'):(isBox?'/gamelimit':'/usergamelimit'))+' set '+day+' '+n+(isBox?'':' '+ref)
 }else if(action==='mode')command='/photomode '+$('profile-photo-mode').value+' '+ref;
 else if(action==='extend'){
  const n=profileEditorInputNumber('profile-extra',1,240);
  if(n===null){$('profile-editor-result').textContent=t('profileInvalid');return}
  command=(kind==='listen'?'/extend':kind==='game'?'/gameextend':'/photoextend')+' '+n+' '+ref
 }else if(action==='reset')command=(kind==='listen'?'/resetlisten':kind==='game'?'/resetgames':'/photoreset')+' '+ref;
 else if(action==='free'&&d.photo_mode==='on')command='/photofree '+ref;
 else if(action==='quiet'&&!isBox){
  const start=$('profile-quiet-start').value,end=$('profile-quiet-end').value;
  if(!PROFILE_DAYS.includes(day)||!/^\d{2}:\d{2}$/.test(start)||!/^\d{2}:\d{2}$/.test(end)||start===end){$('profile-editor-result').textContent=t('profileInvalid');return}
  command='/userquiet set '+day+' '+start+' '+end+' '+ref
 }else if(action==='quietoff'&&!isBox)command='/userquiet off '+day+' '+ref;
 if(!command)return;
 if(!window.confirm(t('profileConfirm')+' '+target+'?'))return;
 void runProfileEditorCommand(command,preferred,action)
}
async function runProfileEditorCommand(command,preferred,action,patch=null){
 const box=activeBox;if(!box||box.pairing_scope!=='parent'||profileEditorBusy)return;
 const generation=++profileEditorGeneration;profileEditorBusy=true;profileEditorControls(false);
 try{
  const result=await boxJSONOnce(box,patch?'/api/app/parent/policy':'/api/app/actions/run',{method:'POST',body:JSON.stringify(patch||{command,language:currentLanguage,confirmed:true})});
  if(!currentProfileEditor(box,generation))return;
  $('profile-editor-result').textContent=result.message||t('parentActionSaved');
  if(action==='create'){$('profile-new-id').value='';$('profile-new-name').value=''}
 }catch(error){
  if(!currentProfileEditor(box,generation))return;
  $('profile-editor-result').textContent=error?.status?await friendlyNetworkError(error):t('profileOutcomeUnknown');
 }finally{
  if(currentProfileEditor(box,generation)){
   profileEditorBusy=false;void loadProfileEditor({preferred,keepMessage:true});void refreshParentControls(true)
  }
 }
}
function setupProfileEditor(){
 $('parent-profile-editor').ontoggle=()=>{
  if($('parent-profile-editor').open)void loadProfileEditor();else{profileEditorGeneration++;profileEditorBusy=false;profileEditorDetail=null}
 };
 $('profile-choice').onchange=()=>loadProfileEditor({reloadList:false});
 $('profile-refresh').onclick=()=>loadProfileEditor();
 $('profile-day').onchange=renderProfileDay;$('profile-limit-type').onchange=renderProfileDay;
 for(const [id,action] of Object.entries({'profile-activate':'activate','profile-delete':'delete','profile-rename':'rename','profile-create':'create','profile-limit-save':'limit','profile-photo-save':'mode','profile-extend':'extend','profile-reset':'reset','profile-photo-free':'free','profile-quiet-save':'quiet','profile-quiet-off':'quietoff','profile-listening-mode-save':'listenmode','profile-game-mode-save':'gamemode','profile-schedule-save':'schedule'}))$(id).onclick=()=>profileEditorAction(action)
}
function parentDuration(seconds){
 seconds=Math.max(0,Number(seconds)||0);
 const minutes=Math.floor(seconds/60),hours=Math.floor(minutes/60),mins=minutes%60;
 return hours?hours+' h '+mins+' min':minutes+' min'
}
function parentReasonText(state){
 const map={outside_allowed_hours:'parentReasonSchedule',quiet_window:'parentReasonQuiet',quiet_now:'parentReasonQuietNow',daily_limit:'parentReasonLimit',sleep_timer:'parentReasonSleep'};
 let value=t(map[state?.reason]||'parentReasonNone');
 if(state?.active_quiet_window)value+=' · '+state.active_quiet_window;
 return value
}
function parentStatusItem(label,value){
 const item=document.createElement('div'),small=document.createElement('small'),strong=document.createElement('strong');
 small.textContent=label;strong.textContent=value;item.append(small,strong);return item
}
function renderParentControls(state){
 if($("parent-profile-current"))$("parent-profile-current").textContent=state?.profile_name?(currentLanguage==="de"?"Profil: ":"Profile: ")+state.profile_name:"";
 const panel=$('parent-controls');if(!panel)return;
 const isParent=activeBox?.pairing_scope==='parent';panel.hidden=!isParent;if(!isParent)return;
 const root=$('parent-status');root.replaceChildren();
 const enabled=!!state?.enabled,locked=!!state?.locked;
 const status=!enabled?t('parentOff'):locked?t('parentLocked'):t('parentOpen');
 let next='—';if(state?.next_change){const date=new Date(state.next_change);if(!Number.isNaN(date.getTime()))next=date.toLocaleString(currentLanguage==='de'?'de-DE':'en-US',{weekday:'short',hour:'2-digit',minute:'2-digit'})}
 const totalLimit=Number(state?.daily_limit_minutes||0)+Number(state?.daily_extension_minutes||0);
 root.append(
  parentStatusItem(t('parentStatus'),status),
  parentStatusItem(t('parentRule'),enabled?parentReasonText(state):'—'),
  parentStatusItem(t('parentToday'),parentDuration(state?.listening_seconds_today||0)+(totalLimit?' / '+totalLimit+' min':'')),
  parentStatusItem(t('parentRemaining'),totalLimit?parentDuration(state?.remaining_seconds_today||0):'—'),
  parentStatusItem(t('parentNext'),next),
  parentStatusItem(t('gameToday'),parentDuration(state?.game_seconds_today||0)),
  parentStatusItem(t('gameRemaining'),state?.game_limits_enabled&&state?.game_limit_minutes>0?parentDuration(state?.game_remaining_seconds_today||0):'—')
 );
 if(state?.photos){const ph=state.photos;root.append(parentStatusItem(currentLanguage==='de'?'Bildzeit heute':'Photo time today',parentDuration(ph.used_seconds_today||0)),parentStatusItem(currentLanguage==='de'?'Bildzeit übrig':'Photo time remaining',ph.limited?parentDuration(ph.remaining_seconds||0):'—'))}
 const history=$('parent-history');history.replaceChildren();
 if(Array.isArray(state?.history)&&state.history.length){
  const title=document.createElement('strong');title.textContent=t('parentHistory');history.append(title);
  state.history.forEach(day=>{
   const row=document.createElement('div'),date=document.createElement('span'),usage=document.createElement('strong');
   const parsed=new Date(day.date+'T12:00:00');
   date.textContent=Number.isNaN(parsed.getTime())?day.date:parsed.toLocaleDateString(currentLanguage==='de'?'de-DE':'en-US',{weekday:'short',day:'2-digit',month:'2-digit'});
   const limit=Number(day.limit_minutes||0)+Number(day.extension_minutes||0);
   usage.textContent=parentDuration(day.listening_seconds)+(limit?' / '+limit+' min':'');
   row.append(date,usage);history.append(row)
  })
 }
}
async function refreshParentControls(silent=true){
 if(!activeBox||activeBox.pairing_scope!=='parent'){if($('parent-controls'))$('parent-controls').hidden=true;return}
 const box=activeBox;
 try{const state=await boxJSON(box,'/api/parental-control/parent');if(activeBox===box&&!$('box-detail-view').hidden)renderParentControls(state)}
 catch(error){if(activeBox===box&&!silent)showToast(await friendlyNetworkError(error))}
}
async function parentAction(action,minutes=0){
 if(!activeBox||activeBox.pairing_scope!=='parent')return;
 try{
  const box=activeBox;
  const state=await boxJSONOnce(box,'/api/parental-control/action',{method:'POST',body:JSON.stringify({action,minutes})});
  if(activeBox===box&&!$('box-detail-view').hidden){renderParentControls(state);showToast(t('parentActionSaved'))}
 }catch(error){showToast(await friendlyNetworkError(error))}
}
// Keep compatibility with older boxes that do not expose the unified
// endpoint yet. A failed optional request must never mark a box offline.
async function optionalNowPlaying(box){
 try{return await boxJSON(box,'/api/now-playing')}
 catch{return null}
}
function renderPlayerStatus(status,now){
 const track=status.track||{};
 const state=now?.state||status.state||'stopped';
 const title=now?.title||track.name||track.title||(state==='playing'?t('playing'):t('ready'));
 const artist=now?.artist||(Array.isArray(track.artist_names)?track.artist_names.join(', '):(track.artist||track.subtitle||''));
 const album=now?.album||track.album_name||'';
 const source=now?.source||'';
 $('player-source').textContent=source==='spotify'?'Spotify':source==='local'?t('localPlayer'):'Player';
 $('track-title').textContent=title;
 $('track-subtitle').textContent=artist||album||playerStateLabel(state)||'—';
 const extra=[artist?album:'',source?playerStateLabel(state):''].filter(Boolean).join(' · ');
 $('track-context').textContent=extra;
 $('track-context').hidden=!extra;
 $('play-toggle').textContent=state==='playing'?'Ⅱ':'▶';
}
function renderAudioOutput(output){
 const name=$('audio-output-name'),icon=$('audio-output-icon');
 if(!name||!icon)return;
 const available=output?.available===true;
 name.textContent=available?output.name:t('audioOutputUnavailable');
 name.title=available?output.name:'';
 icon.textContent=available?({bluetooth:'BT',hdmi:'▣',usb:'USB',speaker:'◖'}[output.kind]||'◖'):'—';
}
async function refreshStatus(silent=false){
 clearTimeout(pollTimer);
 if(!activeBox||$('box-detail-view').hidden)return;
 const box=activeBox;
 try{
  const [status,info,now,output]=await Promise.all([boxJSON(box,'/api/status'),boxJSON(box,'/api/app/info'),optionalNowPlaying(box),boxJSON(box,'/api/audio/output').catch(()=>null)]);
  if(activeBox!==box||$('box-detail-view').hidden)return;
  renderAudioOutput(output);
  activeBox.online=true;activeBox.auth_error=false;updateBoxFromInfo(activeBox,info);
  $('online-dot').classList.add('online');$('box-state').textContent=boxStatusLabel(activeBox);
  $('poweroff-box').disabled=false;$('reboot-box').disabled=false;
  $('box-name').textContent=activeBox.hostname||'MuPiBox';$('tts-card').hidden=!activeBox.tts_enabled;
  renderStatusChips($('box-status-chips'),activeBox);
  const max=Math.max(1,Number(status.max_volume??100)),volume=Number(status.volume??0);
  currentVolumeMax=max;
  const volumePercent=normalizedVolumePercent(volume,max);
  $('volume').max='100';if(document.activeElement!==$('volume'))$('volume').value=String(volumePercent);
  $('volume-value').textContent=String(volumePercent);$('volume-max').textContent='100';
  renderPlayerStatus(status,now);
  applyBoxIcon($('box-image'),activeBox);saveBoxes();await refreshParentControls(true);void refreshSharedActions(box)
 }catch(error){
  if(activeBox!==box||$('box-detail-view').hidden)return;
  renderAudioOutput(null);
  activeBox.online=false;activeBox.auth_error=error?.status===401;
  $('online-dot').classList.remove('online');$('box-state').textContent=boxStatusLabel(activeBox);
  $('poweroff-box').disabled=true;$('reboot-box').disabled=true;
  if(!silent)showToast(await friendlyNetworkError(error))
 }finally{
  if(activeBox===box&&!$('box-detail-view').hidden)pollTimer=setTimeout(()=>refreshStatus(true),3000)
 }
}
async function sendCommand(action,value){
 if(!activeBox)return;
 try{
  const body={action};if(value!==undefined)body.value=Number(value);
  const transport={toggle:'play_pause',previous:'previous',next:'next'}[action];
  // Older NG versions only offer /api/command; preserve their local controls.
  let status;
  if(transport){
   try{status=await boxJSON(activeBox,'/api/transport',{method:'POST',body:JSON.stringify({action:transport})})}
   catch(error){
    if(error?.status!==404 && !(error?.remote && error?.status===403 && /remote operation is not allowed/i.test(error.message||'')))throw error;
    // Never send a Spotify control to an older local-only endpoint.
    if($('player-source').textContent==='Spotify')throw new Error(t('spotifyUpdateRequired'));
    status=await boxJSON(activeBox,'/api/command',{method:'POST',body:JSON.stringify(body)});
   }
  }else status=await boxJSON(activeBox,'/api/command',{method:'POST',body:JSON.stringify(body)});
  if(status&&status.volume!==undefined){
   const max=Math.max(1,Number(status.max_volume??currentVolumeMax));
   currentVolumeMax=max;
   $('volume-value').textContent=String(normalizedVolumePercent(status.volume,max))
  }
  setTimeout(()=>refreshStatus(true),180)
 }catch(error){showToast(await friendlyNetworkError(error))}
}
async function sendTTS(){
 const text=$('tts-text').value.trim();if(!text||!activeBox)return;
 const button=$('tts-send');button.disabled=true;
 try{
  await boxJSON(activeBox,'/api/speak',{method:'POST',body:JSON.stringify({text})});
  $('tts-text').value='';showToast(t('ttsSpoken'))
 }catch(error){showToast(await friendlyNetworkError(error))}
 finally{button.disabled=false}
}
async function runPowerAction(action){
 if(!activeBox)return;
 const isPoweroff=action==='poweroff';
 const question=isPoweroff
  ?t('confirmPoweroff')
  :t('confirmRestart');
 if(!window.confirm(question))return;
 const poweroff=$('poweroff-box'),reboot=$('reboot-box');
 poweroff.disabled=true;reboot.disabled=true;
 try{
  await boxJSON(activeBox,'/api/admin/system/power',{method:'POST',body:JSON.stringify({action})});
  clearTimeout(pollTimer);
  activeBox.online=false;
  $('online-dot').classList.remove('online');
  $('box-state').textContent=isPoweroff?t('poweringOff'):t('restarting');
  renderStatusChips($('box-status-chips'),activeBox);
  showToast(isPoweroff?t('toastPoweroff'):t('toastRestart'));
  if(!isPoweroff){
   pollTimer=setTimeout(()=>refreshStatus(true),8000)
  }
 }catch(error){
  showToast(await friendlyNetworkError(error));
  poweroff.disabled=false;reboot.disabled=false
 }
}
function removeActiveBox(){
 if(!activeBox)return;
 if(!confirm(t('confirmRemove')))return;
 const id=activeBox.box_id,keyID=activeBox.remote?.key_id;boxes=boxes.filter(box=>box.box_id!==id);clearIconCache(id);closeRemoteTransport(id);void deleteRemotePSK(keyID);
 activeBox=boxes[0]||null;saveBoxes();
 if(boxes.length)showBoxesHome();else{showPairView();$('pair-url').value='';$('pair-code').value=''}
}
function startAddBox(){
 clearTimeout(pollTimer);clearTimeout(listPollTimer);pendingPairFallback='';
 $('pair-url').value='';$('pair-code').value='';pairMessage('');showPairView()
}
function restoreBoxes(){
 boxes=loadStoredBoxes().map(box=>({...box,connection_mode:'',last_local_probe:0}));
 const wanted=localStorage.getItem(ACTIVE_KEY);
 activeBox=boxes.find(box=>box.box_id===wanted)||boxes[0]||null
}
async function handleHandoffFragment(){
 const handoff=decodeHandoffFragment();if(!handoff?.box)return false;
 const box=handoff.box;
 try{
  box.base_url=normalizeBoxURL(box.base_url||'');
  box.fallback_url=box.fallback_url?normalizeBoxURL(box.fallback_url):'';
  box.remote=normalizeRemoteInfo(box.remote);
  if(!box.box_id||!box.token)throw new Error('invalid handoff');
  box.remote=await secureRemoteInfo(box.box_id,box.remote);
  upsertBox(box);clearPairFragment();showToast(t('connected'));return true
 }catch{clearPairFragment();return false}
}
async function handlePairFragment(){
 const pair=decodePairFragment();if(!pair)return false;
 if(isEmbeddedLocalApp()){
  pendingPairReturnURL=pair.return_url===TRUSTED_APP_ORIGIN?TRUSTED_APP_ORIGIN:'';
  pair.url=location.origin;
  pair.fallback_url=''
 }
 let preferred='';
 try{preferred=normalizeBoxURL(pair.url||'');$('pair-url').value=preferred}catch{$('pair-url').value=pair.url||''}
 try{pendingPairFallback=pair.fallback_url?normalizeBoxURL(pair.fallback_url):''}catch{pendingPairFallback=''}
 $('pair-code').value=String(pair.code||'').replace(/(\d{3})(\d{3})/,'$1 $2');

 if(preferred){
  let info=null;
  for(const base of [...new Set([preferred,pendingPairFallback].filter(Boolean))]){
   try{info=await localJSON(base,'/api/app/info');break}catch{/* fallback */}
  }
  const existing=info?.box_id?boxes.find(box=>box.box_id===info.box_id):null;
  if(existing){
   const candidate=updateBoxFromInfo({
    ...existing,
    base_url:preferred,
    fallback_url:pendingPairFallback&&pendingPairFallback!==preferred?pendingPairFallback:''
   },info);
   try{
    await boxJSON(candidate,'/api/health');
    candidate.online=true;candidate.auth_error=false;
    const index=boxes.findIndex(box=>box.box_id===candidate.box_id);boxes[index]=candidate;activeBox=candidate;
    pendingPairFallback='';clearPairFragment();pairMessage('');saveBoxes();openBox(candidate.box_id);
    showToast(t('alreadyConnected'));return true
   }catch{/* token invalid: redeem the new code */}
  }
 }
 showPairView();
 if(String(pair.code||'').replace(/\D/g,'').length===6)await pairBox();
 return true
}
function revokeIconPreviewURL(){
 if(iconPreviewObjectURL){URL.revokeObjectURL(iconPreviewObjectURL);iconPreviewObjectURL=''}
}
async function openIconEditor(box){
 iconEditorBox=box;revokeIconPreviewURL();$('icon-file').value='';
 $('icon-editor-preview').src=await boxIconURL(box);
 renderIconPresets();
 const dialog=$('icon-editor');if(typeof dialog.showModal==='function')dialog.showModal();else dialog.setAttribute('open','')
}
function renderIconPresets(){
 const root=$('icon-presets');root.replaceChildren();root.hidden=APP_ICON_PRESETS.length===0
}
async function uploadBoxIcon(){
 if(!iconEditorBox)return;
 const file=$('icon-file').files[0];
 if(!file){showToast(t('selectImage'));return}
 if(file.size>5*1024*1024){showToast(t('maxImage'));return}
 const button=$('icon-upload');button.disabled=true;
 try{
  const form=new FormData();form.append('icon',file);
  const response=await boxFetch(iconEditorBox,'/api/app/icon',{method:'POST',body:form});
  const data=await response.json().catch(()=>({}));
  if(!response.ok){const error=new Error(data.error||('HTTP '+response.status));error.status=response.status;throw error}
  iconEditorBox.app_icon_custom=true;iconEditorBox.app_icon_revision=data.revision||String(Date.now());
  clearIconCache(iconEditorBox.box_id);saveBoxes();
  $('icon-editor-preview').src=await boxIconURL(iconEditorBox);
  renderBoxList();if(activeBox?.box_id===iconEditorBox.box_id)applyBoxIcon($('box-image'),iconEditorBox);
  showToast(t('imageSaved'))
 }catch(error){showToast(await friendlyNetworkError(error))}
 finally{button.disabled=false}
}
async function resetBoxIcon(){
 if(!iconEditorBox)return;
 const button=$('icon-reset');button.disabled=true;
 try{
  const response=await boxFetch(iconEditorBox,'/api/app/icon',{method:'DELETE'});
  const data=await response.json().catch(()=>({}));
  if(!response.ok){const error=new Error(data.error||('HTTP '+response.status));error.status=response.status;throw error}
  iconEditorBox.app_icon_custom=false;iconEditorBox.app_icon_revision='';
  clearIconCache(iconEditorBox.box_id);saveBoxes();
  $('icon-editor-preview').src=DEFAULT_ICON;renderBoxList();
  if(activeBox?.box_id===iconEditorBox.box_id)$('box-image').src=DEFAULT_ICON;
  showToast(t('defaultRestored'))
 }catch(error){showToast(await friendlyNetworkError(error))}
 finally{button.disabled=false}
}
function isStandaloneApp(){return window.matchMedia?.('(display-mode: standalone)').matches||window.navigator.standalone===true}
function showInstallHelp(text){
 const dialog=$('install-help');if(!dialog)return;
 $('install-help-text').textContent=text;dialog.showModal()
}
function setupInstall(){
 const button=$('install-button');
 if(isStandaloneApp()){button.hidden=true;return}
 if(isIOSDevice())button.hidden=false;
 window.addEventListener('beforeinstallprompt',event=>{
  event.preventDefault();installPrompt=event;button.hidden=false
 });
 button.onclick=async()=>{
  if(installPrompt){
   await installPrompt.prompt();await installPrompt.userChoice;
   installPrompt=null;button.hidden=true;return
  }
  showInstallHelp(isIOSDevice()?t('installIOS'):t('installGeneric'))
 };
 window.addEventListener('appinstalled',()=>{button.hidden=true;installPrompt=null})
}
function setupEvents(){
 setupProfileEditor();
 $('pair-button').onclick=pairBox;
 $('pair-code').addEventListener('input',event=>{
  const digits=event.target.value.replace(/\D/g,'').slice(0,6);
  event.target.value=digits.replace(/(\d{3})(?=\d)/,'$1 ')
 });
 $('add-box').onclick=startAddBox;
 $('back-to-boxes').onclick=showBoxesHome;
 $('remove-box').onclick=removeActiveBox;
 $('refresh-button').onclick=()=>refreshStatus(false);
 $('poweroff-box').onclick=()=>runPowerAction('poweroff');
 $('reboot-box').onclick=()=>runPowerAction('reboot');
 $('box-image-button').onclick=()=>activeBox&&openIconEditor(activeBox);
 $('volume').addEventListener('input',event=>$('volume-value').textContent=event.target.value);
 $('volume').addEventListener('change',event=>sendCommand('volume',rawVolumeFromPercent(event.target.value,currentVolumeMax)));
 document.querySelectorAll('[data-command]').forEach(button=>button.onclick=()=>sendCommand(button.dataset.command));
 $('tts-send').onclick=sendTTS;
 $('tts-text').addEventListener('keydown',event=>{if((event.ctrlKey||event.metaKey)&&event.key==='Enter')sendTTS()});
 $('parent-quiet-now').onclick=()=>parentAction('quiet_now');
 $('parent-resume-now').onclick=()=>parentAction('resume_now');
 $('parent-extend-15').onclick=()=>parentAction('extend_today',15);
 $('parent-extend-30').onclick=()=>parentAction('extend_today',30);
 $('parent-game-extend').onclick=()=>parentAction('extend_games_today',15);
 $('parent-game-reset').onclick=()=>{if(window.confirm(t('confirmAction')))parentAction('reset_games_today')};
 $('shared-action-select').onchange=renderSharedActionSelection;
 $('shared-action-run').onclick=()=>runSharedAction(false);
 $('shared-action-help').onclick=()=>runSharedAction(true);
 $('parent-override-30').onclick=()=>parentAction('allow_override',30);
 $('parent-sleep-start').onclick=()=>parentAction('sleep_timer',Number($('parent-sleep-minutes').value||60));
 $('parent-sleep-cancel').onclick=()=>parentAction('cancel_sleep_timer');
 $('icon-file').addEventListener('change',event=>{
  revokeIconPreviewURL();const file=event.target.files[0];if(!file)return;
  if(file.size>5*1024*1024){event.target.value="";showToast(t("maxImage"));return}
  if(!["image/png","image/jpeg"].includes(file.type)){event.target.value="";showToast(t("selectImage"));return}
  iconPreviewObjectURL=URL.createObjectURL(file);$('icon-editor-preview').src=iconPreviewObjectURL
 });
 $('icon-upload').onclick=uploadBoxIcon;
 $('icon-reset').onclick=resetBoxIcon;
 $('icon-editor').addEventListener('close',revokeIconPreviewURL)
}
async function bootstrap(){
 setupLanguage();await setupDeviceName();setupInstall();setupEvents();restoreBoxes();await migrateRemoteKeys();
 const handledHandoff=await handleHandoffFragment();
 const handledPair=handledHandoff?true:await handlePairFragment();
 if(!handledPair){if(boxes.length)showBoxesHome();else showPairView()}
 if('serviceWorker' in navigator)navigator.serviceWorker.register('sw.js').catch(()=>{})
}
bootstrap();