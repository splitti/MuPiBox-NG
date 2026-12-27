// The unofficial TIDAL service: agreement, installation,
// sign-in and tiles. Other builds have no such app permission, so the section
// stays hidden and nothing here talks to the server.
let tidalAppPage=false,tidalAppTimer=0,tidalAppRequest=0,tidalAppDownSince=0;
const tidalAppFailures={python:['tidal_app_fail_python','Python fehlt auf der Box. Bitte das System aktualisieren.'],build:['tidal_app_fail_build','Die Pakete konnten nicht geladen werden. Internetverbindung prüfen und erneut versuchen.'],files:['tidal_app_fail_files','Die Pakete konnten nicht gespeichert werden. Freien Speicher prüfen und erneut versuchen.']};
function tidalAppText(key,fallback){$('tidal-app-status').textContent=key?t(key,fallback):fallback||''}
// The MuPi overlay belongs to the setup only: a sign-in code must stay readable.
function tidalAppBusy(wait,setup){
 $('tidal-app-spinner').hidden=!wait;
 setMupiLoading('tidal-app',tidalAppPage&&setup,setup==='start'?t('tidal_app_starting','Der Dienst startet …'):t('tidal_app_installing','Bitte warten, TIDAL wird eingerichtet. Das dauert meist unter einer Minute.'),'',null,true)
}
function tidalAppInstalling(){tidalAppBusy(true,'install');tidalAppText('tidal_app_installing','Bitte warten, TIDAL wird eingerichtet. Das dauert meist unter einer Minute.')}
function showTidalApp(data){
 const service=data.service||{},installed=!!service.installed&&!!data.agreed,running=installed&&!!service.running,signed=running&&!!data.signed_in,login=running&&!signed?data.login:null;
 // The core gives up after a while, so the page must not wait for ever.
 const down=installed&&!!data.active&&!running&&!service.busy;
 tidalAppDownSince=down?tidalAppDownSince||Date.now():0;
 const stuck=down&&Date.now()-tidalAppDownSince>30000;
 $('tidal-app-retry').hidden=!stuck;
 $('tidal-app-consent-box').hidden=installed||!!service.busy||!data.active;
 $('tidal-app-install').hidden=$('tidal-app-consent-box').hidden;
 $('tidal-app-install').disabled=!$('tidal-app-consent').checked;
 $('tidal-app-login').hidden=!running||signed||!!login;
 $('tidal-app-code-box').hidden=!login;
 $('tidal-app-logout').hidden=!signed;
 $('tidal-app-add').hidden=!signed;
 if(login){
  $('tidal-app-code').textContent=login.code||'';
  const link=$('tidal-app-link'),url=/^https:\/\/([a-z0-9-]+\.)*tidal\.com(\/|$)/i.test(login.url||'')?login.url:'https://link.tidal.com/';
  link.href=url;link.textContent=url.replace(/^https:\/\//,'')
 }
 tidalAppBusy(!!service.busy||installed&&!!data.active&&(down&&!stuck||!!login),service.busy?'install':down&&!stuck&&'start');
 if(service.busy)tidalAppInstalling();
 else if(!data.active)tidalAppText('tidal_app_inactive','Die TIDAL-App ist nicht eingeschaltet. Bitte im Community-Store aktivieren.');
 else if(service.failed&&!installed){const reason=tidalAppFailures[service.reason]||['tidal_app_fail','Die Einrichtung ist fehlgeschlagen.'];tidalAppText(reason[0],reason[1])}
 else if(!installed)tidalAppText('tidal_app_not_installed','Noch nicht eingerichtet.');
 else if(stuck)tidalAppText('tidal_app_start_failed','Der Dienst startet nicht. Bitte erneut versuchen oder die Box neu starten.');
 else if(!running)tidalAppText('tidal_app_starting','Der Dienst startet …');
 else if(signed)tidalAppText('tidal_app_signed_in','Angemeldet.');
 else if(login)tidalAppText('tidal_app_waiting','Warte auf die Bestätigung bei TIDAL …');
 else if(data.last_error)tidalAppText('',data.last_error);
 else tidalAppText('tidal_app_signed_out','Nicht angemeldet.');
 return !!service.busy||down&&!stuck||!!login
}
async function loadTidalApp(){
 window.clearTimeout(tidalAppTimer);
 const request_=++tidalAppRequest;
 try{
  const data=await request('/api/admin/tidal/app');
  if(!tidalAppPage||request_!==tidalAppRequest)return;
  const signedBefore=!$('tidal-app-logout').hidden;
  if(showTidalApp(data))tidalAppTimer=window.setTimeout(loadTidalApp,3000);
  // The media wizard follows the sign-in.
  if(signedBefore!==!!data.signed_in)void refreshAdminIntegrations()
 }catch(error){
  if(!tidalAppPage||request_!==tidalAppRequest)return;
  // One failed question must not leave the page behind a running installation.
  tidalAppBusy(false,false);tidalAppText('',error.message);tidalAppTimer=window.setTimeout(loadTidalApp,6000)
 }
}
async function tidalAppOrder(button,path,body){
 button.disabled=true;
 if(path==='install'){$('tidal-app-consent-box').hidden=$('tidal-app-install').hidden=$('tidal-app-retry').hidden=true;tidalAppInstalling()}
 try{await request('/api/admin/tidal/app/'+path,{method:'POST',...(body?{body:JSON.stringify(body)}:{})});await loadTidalApp()}
 catch(error){tidalAppBusy(false,false);if(path==='install'){button.hidden=false;$('tidal-app-consent-box').hidden=button.id!=='tidal-app-install'}tidalAppText('',error.message)}
 finally{button.disabled=false}
}
function leaveTidalApp(){tidalAppPage=false;setMupiLoading('tidal-app',false);tidalAppRequest++;window.clearTimeout(tidalAppTimer)}
function enterTidalApp(){
 const block=$('tidal-app-config');
 if(!tidalAppPage||!block||block.hidden)return;
 void loadTidalApp()
}
document.addEventListener?.('mupibox-admin-route',event=>{
 const active=event.detail?.view==='providers'&&event.detail?.subview==='tidal';
 if(!active){if(tidalAppPage)leaveTidalApp();return}
 if(tidalAppPage)return;
 tidalAppPage=true;tidalAppDownSince=0;$('tidal-app-consent').checked=false;
 void refreshAdminIntegrations().then(enterTidalApp)
});
document.addEventListener?.('mupibox-admin-logout',leaveTidalApp);
$('tidal-app-consent').onchange=()=>{$('tidal-app-install').disabled=!$('tidal-app-consent').checked};
$('tidal-app-install').onclick=()=>{if($('tidal-app-consent').checked)void tidalAppOrder($('tidal-app-install'),'install',{consent:'tidal-unofficial-v2'})};
$('tidal-app-retry').onclick=()=>{tidalAppDownSince=0;void tidalAppOrder($('tidal-app-retry'),'install',{consent:'tidal-unofficial-v2'})};
$('tidal-app-login').onclick=()=>void tidalAppOrder($('tidal-app-login'),'login');
$('tidal-app-cancel').onclick=()=>void tidalAppOrder($('tidal-app-cancel'),'cancel');
$('tidal-app-logout').onclick=()=>{if(window.confirm(t('tidal_app_logout_confirm','Von TIDAL abmelden? Die Kacheln bleiben erhalten.')))void tidalAppOrder($('tidal-app-logout'),'logout')};
$('tidal-app-add').onclick=()=>void openAddMediaWizard('','tidal');
