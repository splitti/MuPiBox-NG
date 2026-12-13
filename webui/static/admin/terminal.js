'use strict';
// Embedded admin terminal controller. WTerm runs in its own same-origin
// shell-only document, so its full-screen CSS and narrowly-scoped WASM CSP
// never affect the rest of the Admin UI. This frame is only created on demand;
// leaving the expert-only route destroys it and closes the authenticated PTY.
let ngTerminalFrame=null;
let ngTerminalMaximized=false;
let ngTerminalConnection=false;

function ngTerminalVisible(){
 return adminExpertMode()&&adminCurrentRoute().view==='system'&&adminCurrentRoute().subview==='terminal';
}
function ngTerminalSecurityNotice(){
 const panel=$('ng-terminal-security');
 if(!panel)return;
 const insecure=location.protocol==='http:';
 panel.textContent=insecure
  ?t('terminal_http_risk','Diese Verbindung verwendet HTTP ohne Verschlüsselung. Zugangsdaten und Terminalbefehle könnten im Netzwerk mitgelesen werden. Nutze die Shell nur in einem vertrauenswürdigen Netz.')
  :t('terminal_https_info','Deine Verbindung zum Terminal ist per HTTPS verschlüsselt.');
 panel.className=insecure?'warning-inline':'hint';
}
function ngTerminalState(text,connected){
 ngTerminalConnection=connected;
 const status=$('ng-terminal-status');
 if(status)status.textContent=text;
 $('ng-terminal-open').disabled=connected;
 $('ng-terminal-close').disabled=!ngTerminalFrame;
 $('ng-terminal-clear').disabled=!connected;
 $('ng-terminal-maximize').disabled=!ngTerminalFrame;
}
function ngTerminalSetMaximized(on){
 ngTerminalMaximized=!!on&&!!ngTerminalFrame;
 document.documentElement.classList.toggle('ng-terminal-maximized',ngTerminalMaximized);
 const button=$('ng-terminal-maximize');
 if(button)button.textContent=ngTerminalMaximized?t('terminal_restore','Verkleinern (Esc)'):t('terminal_maximize','Maximieren');
}
function closeNGTerminal(){
 ngTerminalSetMaximized(false);
 // Removing the iframe unloads wterm and closes its authenticated socket.
 const frame=ngTerminalFrame;ngTerminalFrame=null;
 frame?.remove();
 $('ng-terminal-screen').hidden=true;
 ngTerminalState(t('terminal_ready','Bereit – Terminal öffnen'),false);
}
function updateNGTerminalRoute(view,subview){
 if(view!=='system'||subview!=='terminal'||!adminExpertMode())closeNGTerminal();
}
function ngTerminalCommand(action,extra={}){
 const target=ngTerminalFrame?.contentWindow;
 if(target)target.postMessage({type:'mupibox-terminal',action,...extra},location.origin);
}
function openNGTerminal(){
 ngTerminalSecurityNotice();
 if(!ngTerminalVisible()){
  ngTerminalState(t('terminal_expert_required','Bitte den Fortgeschrittenen Modus aktivieren.'),false);
  return;
 }
 if(!authState?.protected){
  ngTerminalState(t('terminal_password_required','Bitte zuerst ein Admin-Passwort einrichten.'),false);
  return;
 }
 if(!authState?.authenticated){
  ngTerminalState(t('terminal_login_required','Bitte zuerst im Admin-Interface anmelden.'),false);
  return;
 }
 if(ngTerminalFrame){ngTerminalCommand('reconnect');return;}
 if(!window.confirm(t('terminal_confirm','Browser-Shell als Benutzer mupibox öffnen? Shell-Befehle können die Box verändern.')))return;
 const view=$('ng-terminal-screen');
 const iframe=document.createElement('iframe');
 iframe.className='ng-terminal-wterm-frame';
 iframe.title='MuPiBox wterm Shell';
 iframe.setAttribute('aria-label','MuPiBox Shell');
 iframe.setAttribute('referrerpolicy','same-origin');
 iframe.src='/admin/terminal-wterm.html?embedded=1';
 ngTerminalFrame=iframe;
 view.hidden=false;
 view.replaceChildren(iframe);
 ngTerminalState(t('terminal_connecting','Verbinde …'),false);
}
window.addEventListener('message',event=>{
 if(event.origin!==location.origin||event.source!==ngTerminalFrame?.contentWindow)return;
 const data=event.data;
 if(!data||data.type!=='mupibox-wterm'||typeof data.text!=='string')return;
 if(!ngTerminalVisible()){closeNGTerminal();return;}
 ngTerminalState(data.text,!!data.connected);
});
$('ng-terminal-open').addEventListener('click',openNGTerminal);
$('ng-terminal-close').addEventListener('click',closeNGTerminal);
$('ng-terminal-clear').addEventListener('click',()=>ngTerminalCommand('clear'));
$('ng-terminal-maximize')?.addEventListener('click',()=>ngTerminalSetMaximized(!ngTerminalMaximized));
$('ng-terminal-popout')?.addEventListener('click',closeNGTerminal);
window.addEventListener('keydown',event=>{
 if(event.key==='Escape'&&ngTerminalMaximized){
  ngTerminalSetMaximized(false);
  event.preventDefault();
  event.stopPropagation();
 }
},true);
if(new URLSearchParams(location.search).get('terminalWindow')==='1'){
 location.replace('/admin/terminal-wterm.html');
}
window.addEventListener('pagehide',closeNGTerminal);
ngTerminalSecurityNotice();
ngTerminalState(t('terminal_ready','Bereit – Terminal öffnen'),false);
