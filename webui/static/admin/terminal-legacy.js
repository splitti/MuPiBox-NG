'use strict';
// Expert-only, opt-in PTY. Credentials are the existing HttpOnly Admin cookie,
// never copied into JS, query params, logs, localStorage or shell history.
let ngTerminalSocket=null;
let ngTerminalInstance=null;
let ngTerminalFit=null;
let ngTerminalTermInput=null;
let ngTerminalResizeObserver=null;
let ngTerminalWindowResize=null;
let ngTerminalEmbeddedMouseCleanup=null;
let ngTerminalMaximized=false;
let ngTerminalSession=0;
function ngTerminalSecurityNotice(){
 const panel=$('ng-terminal-security');if(!panel)return;
 const insecure=location.protocol==='http:';
 panel.textContent=insecure
   ?t('terminal_http_risk','Diese Verbindung verwendet HTTP ohne Verschlüsselung. Zugangsdaten und Terminalbefehle könnten im Netzwerk mitgelesen werden. Nutze die Shell nur in einem vertrauenswürdigen Netz.')
   :t('terminal_https_info','Deine Verbindung zum Terminal ist per HTTPS verschlüsselt.');
 panel.className=insecure?'warning-inline':'hint';
}
function ngTerminalVisible(){
 return adminExpertMode()&&adminCurrentRoute().view==='system'&&adminCurrentRoute().subview==='terminal';
}
function ngTerminalState(text,connected){
 const el=document.getElementById('ng-terminal-status');
 if(el)el.textContent=text;
 $('ng-terminal-open').disabled=connected;
 $('ng-terminal-close').disabled=!connected;
 $('ng-terminal-clear').disabled=!connected;
 const maximize=$('ng-terminal-maximize');if(maximize)maximize.disabled=!ngTerminalInstance;
 if(window.NG_TERMINAL_STANDALONE&&typeof ngStandaloneStatus==='function'){
  ngStandaloneStatus(text,connected&&ngTerminalSocket?.readyState===WebSocket.OPEN,connected);
 }
}
function closeNGTerminal(){
 if(window.NG_TERMINAL_STANDALONE)ngStandaloneCleanup?.();
 ngTerminalEmbeddedMouseCleanup?.();ngTerminalEmbeddedMouseCleanup=null;
 ngTerminalSetMaximized(false);
 ngTerminalSession++;
 const ws=ngTerminalSocket;ngTerminalSocket=null;
 if(ws){try{ws.close(1000,'Terminal closed')}catch(_){}}
 ngTerminalResizeObserver?.disconnect();ngTerminalResizeObserver=null;
 if(ngTerminalWindowResize){window.removeEventListener('resize',ngTerminalWindowResize);window.visualViewport?.removeEventListener('resize',ngTerminalWindowResize);ngTerminalWindowResize=null;}
 ngTerminalTermInput?.dispose();ngTerminalTermInput=null;
 ngTerminalFit?.dispose();ngTerminalFit=null;
 ngTerminalInstance?.dispose();ngTerminalInstance=null;
 const view=$('ng-terminal-screen');if(view){view.hidden=true;view.replaceChildren()}
 ngTerminalState(t('terminal_ready','Bereit – Terminal öffnen'),false);
}
function updateNGTerminalRoute(view,subview){
 if(view!=='system'||subview!=='terminal'||!adminExpertMode())closeNGTerminal();
}
// Retry only transport failures. HTTP 401/403/409/503 are meaningful and
// must reach the user directly, never be hidden by automatic retries.
async function ngTerminalPreflight(){
 const url='/api/admin/system/terminal/check?expert=1';
 let lastError=null;
 for(let attempt=0;attempt<3;attempt++){
  try{
   // Use plain fetch for the terminal readiness request: normal Admin API
   // error handling must not rewrite the terminal status or switch to login.
   const response=await fetch(url,{method:'GET',cache:'no-store',credentials:'same-origin'});
   let data={};
   try{data=await response.json()}catch(_err){}
   if(!response.ok){
    const error=new Error(data.error||('HTTP '+response.status));
    error.status=response.status;
    throw error;
   }
   if(!data.ready)throw new Error(t('terminal_not_ready','Die Terminal-Prüfung hat keine Bereitschaft bestätigt.'));
   return data;
  }catch(error){
   lastError=error;
   if(error?.status||attempt===2)break;
   await new Promise(resolve=>setTimeout(resolve,350*(attempt+1)));
  }
 }
 if(lastError?.status)throw lastError;
 // A failed fetch is not proof that the device is offline. In particular the
 // backend might have restarted or a browser security feature might block it.
 throw new Error(t('terminal_request_failed',
  'Der Browser konnte die Terminal-API nicht erreichen. Die Admin-Seite bleibt geöffnet. Bitte Browser-Netzwerkprotokoll oder Box-Protokolle prüfen.'));
}
const ngTerminalFonts={
 classic:"MuPi Terminal Classic",
 modern:"MuPi Terminal"
};
let ngTerminalAppliedFont="classic";
function ngTerminalBaseFontSize(){return window.NG_TERMINAL_STANDALONE?13:14;}
async function ngTerminalLoadFont(){
 const choice=$("ng-terminal-font")?.value||"classic";
 const family=ngTerminalFonts[choice]||ngTerminalFonts.classic;
 if(!document.fonts?.load)throw new Error(t("terminal_font_load_failed","Die Terminal-Schrift konnte nicht geladen werden."));
 const spec=`400 ${ngTerminalBaseFontSize()}px "${family}"`;
 const faces=await document.fonts.load(spec,"MuPiBox 0123456789");
 if(!faces.length||faces.some(face=>face.status!=="loaded")||!document.fonts.check(spec)){
  throw new Error(t("terminal_font_load_failed","Die Terminal-Schrift konnte nicht geladen werden."));
 }
 return {choice,family};
}
function ngTerminalSendSize(){
 if(!ngTerminalInstance||!ngTerminalSocket||ngTerminalSocket.readyState!==WebSocket.OPEN)return;
 ngTerminalFit?.fit();
 ngTerminalSocket.send(JSON.stringify({type:'resize',cols:ngTerminalInstance.cols,rows:ngTerminalInstance.rows}));
}
// In the embedded Admin view selection and paste require the same PuTTY
// behavior as the independent tab. Keep mouse handlers bound to each xterm
// instance; this avoids duplicate listeners when opening a second session.
function ngTerminalEmbeddedCopy(term){
 const value=term?.getSelection();
 if(!value)return false;
 const input=document.createElement('textarea');
 input.value=value;input.readOnly=true;
 input.style.cssText='position:fixed;left:-10000px;top:0;opacity:0;width:1px;height:1px';
 document.body.append(input);
 input.focus();input.select();
 let copied=false;
 try{copied=!!document.execCommand('copy')}catch(_error){}
 input.remove();term.focus();
 const note=$('ng-terminal-copy-hint');
 if(note){
  note.textContent=copied?'Markierung kopiert':'Markiert – Zwischenablage durch Browser blockiert';
  note.hidden=false;
 }
 return copied;
}
function ngTerminalEmbeddedMouse(term){
 if(window.NG_TERMINAL_STANDALONE)return;
 const screen=$('ng-terminal-screen'),panel=$('ng-terminal-paste-help'),input=$('ng-terminal-paste-input');
 const hint=$('ng-terminal-copy-hint');
 let selecting=false;
 const down=event=>{if(event.button===0){selecting=true;if(hint)hint.hidden=true}};
 const up=event=>{if(event.button!==0||!selecting)return;selecting=false;if(term.hasSelection())ngTerminalEmbeddedCopy(term)};
 const dbl=()=>{if(term.hasSelection())ngTerminalEmbeddedCopy(term)};
 function paste(value){
  if(typeof value!=='string'||!value||ngTerminalSocket?.readyState!==WebSocket.OPEN)return false;
  term.paste(value);term.focus();if(panel)panel.hidden=true;return true;
 }
 const onPaste=event=>{
  const value=event.clipboardData?.getData('text/plain');
  if(!value)return;
  event.preventDefault();paste(value);
 };
 const context=event=>{
  event.preventDefault();
  if(ngTerminalSocket?.readyState!==WebSocket.OPEN)return;
  const fallback=()=>{
   if(!panel||!input)return;
   panel.hidden=false;input.value='';input.focus();
  };
  if(navigator.clipboard?.readText&&window.isSecureContext){
   void navigator.clipboard.readText().then(value=>{if(!paste(value))fallback()}).catch(fallback);
  }else fallback();
 };
 const cancel=()=>{if(panel)panel.hidden=true;term.focus()};
 const enter=event=>{if(event.key==='Enter'&&!event.shiftKey){event.preventDefault();paste(input.value)}};
 screen.addEventListener('mousedown',down);
 window.addEventListener('mouseup',up);
 screen.addEventListener('dblclick',dbl);
 screen.addEventListener('contextmenu',context);
 input?.addEventListener('paste',onPaste);
 input?.addEventListener('keydown',enter);
 $('ng-terminal-paste-cancel')?.addEventListener('click',cancel);
 const onKey=event=>{if(event.type==='keydown'&&event.ctrlKey&&event.shiftKey&&event.code==='KeyC'){event.preventDefault();ngTerminalEmbeddedCopy(term);return false}return true};
 term.attachCustomKeyEventHandler(onKey);
 ngTerminalEmbeddedMouseCleanup=()=>{
  screen.removeEventListener('mousedown',down);
  window.removeEventListener('mouseup',up);
  screen.removeEventListener('dblclick',dbl);
  screen.removeEventListener('contextmenu',context);
  input?.removeEventListener('paste',onPaste);
  input?.removeEventListener('keydown',enter);
  $('ng-terminal-paste-cancel')?.removeEventListener('click',cancel);
  if(panel)panel.hidden=true;
  if(hint)hint.hidden=true;
 };
}
// htop, vim and tmux frequently request DECSET mouse-tracking modes.
// xterm would then send drags to the program, making mouse selection
// impossible. A PuTTY-like shell prioritizes text selection; programs still
// receive all keyboard keys. Do not intercept unrelated DEC private modes
// (alternate screen, cursor visibility, bracketed paste, etc.).
function ngTerminalPreferTextSelection(term){
 const mouseModes=new Set([1000,1002,1003,1006,1015]);
 for(const final of ['h','l']){
  term.parser.registerCsiHandler({prefix:'?',final},params=>{
   const values=Array.from(params);
   return values.length>0&&values.every(value=>mouseModes.has(value));
  });
 }
}
function ngTerminalSetMaximized(on){
 if(window.NG_TERMINAL_STANDALONE)return;
 ngTerminalMaximized=!!on;
 document.documentElement.classList.toggle('ng-terminal-maximized',ngTerminalMaximized);
 const button=$('ng-terminal-maximize');
 if(button)button.textContent=ngTerminalMaximized?t('terminal_restore','Verkleinern (Esc)'):t('terminal_maximize','Maximieren');
 if(ngTerminalInstance)requestAnimationFrame(()=>ngTerminalSendSize());
}
async function openNGTerminal(){
 ngTerminalSecurityNotice();
 if(!ngTerminalVisible()){
  ngTerminalState(t('terminal_expert_required','Bitte den Fortgeschrittenen Modus aktivieren.'),false);return
 }
 if(ngTerminalSocket)return;
 if(ngTerminalInstance)closeNGTerminal();
 if(!authState?.protected){
  ngTerminalState(t('terminal_password_required','Bitte zuerst ein Admin-Passwort unter Einstellungen > Familie & Schutz einrichten.'),false);return
 }
 if(!authState?.authenticated){
  ngTerminalState(t('terminal_login_required','Bitte zuerst im Admin-Interface anmelden.'),false);return
 }
 ngTerminalState(t('terminal_checking','Terminal wird geprüft …'),true);
 try{
  await ngTerminalPreflight();
 }catch(error){
  ngTerminalState(error?.status===401
   ?t('terminal_login_required','Deine Admin-Sitzung ist abgelaufen. Bitte einmal erneut anmelden.')
   :t('terminal_preflight_failed','Terminal kann nicht gestartet werden: {reason}').replace('{reason}',error.message),false);
  return
 }
 if(!ngTerminalVisible()){ngTerminalState(t('terminal_disconnected','Nicht verbunden'),false);return}
 if(!window.Terminal||!window.FitAddon?.FitAddon){
  ngTerminalState(t('terminal_missing','Terminaldarstellung konnte nicht geladen werden.'),false);return;
 }
 if(!window.NG_TERMINAL_STANDALONE&&!window.confirm(t('terminal_confirm','Browser-Shell als Benutzer mupibox öffnen? Shell-Befehle können die Box verändern.'))){
  ngTerminalState(t('terminal_disconnected','Nicht verbunden'),false);return
 }
 try{
 // Ensure the chosen bundled font has loaded before xterm measures its cells.
 const selectedFont=await ngTerminalLoadFont();
 const view=$('ng-terminal-screen');view.hidden=false;
 ngTerminalInstance=new window.Terminal({
  // PTY output already has terminal control sequences and CR/LF semantics.
  // convertEol would rewrite bare LF and can disturb ncurses apps (htop/vim).
  cursorBlink:true,cursorStyle:'block',convertEol:false,scrollback:window.NG_TERMINAL_STANDALONE?4000:800,
  fontFamily:selectedFont.family,fontWeight:'400',
  fontSize:ngTerminalBaseFontSize(),lineHeight:1.16,
  theme:window.NG_TERMINAL_STANDALONE
   ?{background:'#000000',foreground:'#dedede',cursor:'#dddddd',cursorAccent:'#000000',selectionBackground:'#2f70d6',selectionInactiveBackground:'#2f70d6',selectionForeground:'#ffffff',black:'#000000',red:'#cd3131',green:'#0dbc79',yellow:'#e5e510',blue:'#2472c8',magenta:'#bc3fbc',cyan:'#11a8cd',white:'#e5e5e5'}
   :{background:'#090e17',foreground:'#e4eaf3',cursor:'#76c5f8',selectionBackground:'#2f70d6',selectionInactiveBackground:'#2f70d6',selectionForeground:'#ffffff',black:'#090e17',red:'#f07070',green:'#79d79c',yellow:'#e6cc77',blue:'#82aaff',magenta:'#c792ea',cyan:'#7bd8e3',white:'#e4eaf3'},
  allowProposedApi:false
 });
 ngTerminalPreferTextSelection(ngTerminalInstance);
 ngTerminalFit=new window.FitAddon.FitAddon();
 ngTerminalInstance.loadAddon(ngTerminalFit);
 ngTerminalInstance.open(view);
 if(window.NG_TERMINAL_STANDALONE&&typeof ngStandaloneInstallKeys==='function')ngStandaloneInstallKeys();
 else ngTerminalEmbeddedMouse(ngTerminalInstance);
 ngTerminalAppliedFont=selectedFont.choice;
 ngTerminalFit.fit();
 }catch(error){
  closeNGTerminal();
  ngTerminalState(t('terminal_frontend_failed','Terminalanzeige konnte nicht gestartet werden: {reason}').replace('{reason}',error.message),false);
  return
 }
 const protocol=location.protocol==='https:'?'wss:':'ws:';
 const ws=new WebSocket(protocol+'//'+location.host+'/api/admin/system/terminal?expert=1');
 ws.binaryType='arraybuffer';
 ngTerminalSocket=ws;
 const session=++ngTerminalSession;
 let websocketOpened=false;
 ngTerminalState(t('terminal_connecting','Verbinde …'),true);
 ws.onopen=()=>{
  if(session!==ngTerminalSession)return;
  websocketOpened=true;
  ngTerminalState(t('terminal_connected','Verbunden als mupibox'),true);
  ngTerminalSendSize();
  ngTerminalInstance.focus();
 };
 ws.onmessage=event=>{
  if(session!==ngTerminalSession)return;
  const data=event.data;
  if(data instanceof ArrayBuffer)ngTerminalInstance.write(new Uint8Array(data));
  else if(typeof data==='string')ngTerminalInstance.write(data);
 };
 ws.onclose=event=>{
  if(session!==ngTerminalSession)return;
  ngTerminalSocket=null;
  const reason=event.reason||(
    event.code===1006&&!websocketOpened?t('terminal_handshake_failed','Die WebSocket-Verbindung wurde vor dem Öffnen unterbrochen. Prüfe die Browser-Konsole auf einen blockierten Verbindungsaufbau.'):
    event.code===1006?t('terminal_abnormal_close','Die geöffnete WebSocket-Verbindung wurde unerwartet getrennt.') :
    t('terminal_closed','Terminalverbindung beendet.'));
  ngTerminalState(t('terminal_closed_details','Terminal getrennt (Code {code}): {reason}')
    .replace('{code}',event.code).replace('{reason}',reason),false);
  ngTerminalTermInput?.dispose();ngTerminalTermInput=null;
  ngTerminalResizeObserver?.disconnect();ngTerminalResizeObserver=null;
  if(ngTerminalWindowResize){window.removeEventListener('resize',ngTerminalWindowResize);window.visualViewport?.removeEventListener('resize',ngTerminalWindowResize);ngTerminalWindowResize=null;}
 };
 ws.onerror=()=>{
  if(session!==ngTerminalSession)return;
  ngTerminalState(t('terminal_error','WebSocket-Verbindung fehlgeschlagen. Bitte Anmeldung und Verbindung zur Box prüfen.'),false);
 };
 ngTerminalTermInput=ngTerminalInstance.onData(data=>{
  if(ws.readyState===WebSocket.OPEN)ws.send(new TextEncoder().encode(data));
 });
 if(window.ResizeObserver){
  ngTerminalResizeObserver=new ResizeObserver(()=>ngTerminalSendSize());
  ngTerminalResizeObserver.observe(view);
 }
 // Browser chrome, DPI and fullscreen can alter the viewport without
 // changing the root container's observed CSS box immediately. Keep the
 // PTY in sync with the *measured* xterm cells for full-screen apps.
 ngTerminalWindowResize=()=>{
  if(session===ngTerminalSession)ngTerminalSendSize();
 };
 window.addEventListener('resize',ngTerminalWindowResize);
 window.visualViewport?.addEventListener('resize',ngTerminalWindowResize);
 // Final layout settles one paint after opening a new browser tab.
 window.requestAnimationFrame?.(()=>{
  if(session===ngTerminalSession)ngTerminalSendSize();
 });
}
$('ng-terminal-open').addEventListener('click',openNGTerminal);
$('ng-terminal-close').addEventListener('click',closeNGTerminal);
$('ng-terminal-clear').addEventListener('click',()=>ngTerminalInstance?.clear());
$('ng-terminal-maximize')?.addEventListener('click',()=>ngTerminalSetMaximized(!ngTerminalMaximized));
window.addEventListener('keydown',event=>{
 if(event.key==='Escape'&&ngTerminalMaximized){
  ngTerminalSetMaximized(false);event.preventDefault();event.stopPropagation();
 }
},true);
$('ng-terminal-font')?.addEventListener('change',async()=>{
 const select=$('ng-terminal-font');
 try{
  const chosen=await ngTerminalLoadFont();
  if(ngTerminalInstance){
   ngTerminalInstance.options.fontFamily=chosen.family;
   ngTerminalFit?.fit();
   ngTerminalSendSize();
  }
  ngTerminalAppliedFont=chosen.choice;
 }catch(error){
  select.value=ngTerminalAppliedFont;
  ngTerminalState(error.message,!!ngTerminalSocket);
 }
});
$('ng-terminal-popout')?.addEventListener('click',()=>closeNGTerminal());
// Old pop-out bookmarks should lead to the new shell-only document.
if(new URLSearchParams(location.search).get('terminalWindow')==='1'){
 location.replace('/admin/terminal-standalone.html');
}
window.addEventListener('pagehide',closeNGTerminal);
ngTerminalSecurityNotice();
ngTerminalState(t('terminal_ready','Bereit – Terminal öffnen'),false);