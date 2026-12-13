'use strict';
// Standalone browser terminal. No Admin credentials are stored in the page.
window.NG_TERMINAL_STANDALONE=true;
const $=id=>document.getElementById(id);
const t=(_key,fallback)=>fallback;
let authState={protected:false,authenticated:false};
let ngStandaloneMouseSelecting=false;
let ngStandaloneLastCopied='';
let ngStandaloneToastTimeout=null;
let ngStandaloneInteractions=null;

function adminExpertMode(){return true}
function adminCurrentRoute(){return {view:'system',subview:'terminal'}}

function ngStandaloneStatus(message,connected,busy){
 const overlay=$('ng-shell-overlay');
 if(!overlay)return;
 overlay.hidden=!!connected;
 if(!connected){
  $('ng-shell-message').textContent=message;
  $('ng-terminal-open').disabled=!!busy;
 }
 document.title=connected?'mupibox@MuPiBox – Shell':'MuPiBox NG · Shell';
}
async function ngStandaloneAuthorize(){
 const response=await fetch('/api/admin/auth',{credentials:'same-origin',cache:'no-store'});
 if(!response.ok)throw new Error('HTTP '+response.status);
 const status=await response.json();
 authState={protected:!!status.protected,authenticated:!!status.authenticated};
 if(!authState.protected||!authState.authenticated){
  throw new Error('Bitte zuerst im MuPiBox Admin-Interface anmelden.');
 }
}

function ngStandaloneHint(message){
 const hint=$('ng-shell-hint');
 if(!hint)return;
 hint.textContent=message;
 hint.hidden=false;
 clearTimeout(ngStandaloneToastTimeout);
 ngStandaloneToastTimeout=setTimeout(()=>{hint.hidden=true},2100);
}

// Synchronous clipboard fallback works in Chromium on ordinary LAN HTTP
// during a genuine user-initiated mouseup or keyboard interaction.
// The original terminal selection is preserved by xterm.js.
function ngStandaloneLegacyCopy(text){
 const area=document.createElement('textarea');
 area.value=text;
 area.setAttribute('readonly','');
 area.style.cssText='position:fixed;left:-10000px;top:0;width:1px;height:1px;opacity:0';
 document.body.append(area);
 area.focus();
 area.select();
 let copied=false;
 try{copied=!!document.execCommand('copy')}catch(_error){}
 area.remove();
 ngTerminalInstance?.focus();
 return copied;
}
function ngStandaloneCopySelection(){
 const selection=ngTerminalInstance?.getSelection();
 if(!selection)return false;
 ngStandaloneLastCopied=selection;
 // Prefer synchronous copy first, while browser's trusted mouse event is
 // still active. Async clipboard access is typically absent on plain HTTP.
 if(ngStandaloneLegacyCopy(selection)){
  ngStandaloneHint('Markierung kopiert');
  return true;
 }
 if(navigator.clipboard?.writeText){
  void navigator.clipboard.writeText(selection).then(
   ()=>ngStandaloneHint('Markierung kopiert'),
   ()=>ngStandaloneHint('Kopieren blockiert – Strg+Umschalt+C')
  );
  return true;
 }
 ngStandaloneHint('Markiert – Browser verweigert die Zwischenablage');
 return false;
}

// Always paste THROUGH xterm, which handles terminal paste modes correctly.
// Do not send pasted text directly to the WebSocket.
function ngStandalonePaste(text){
 if(typeof text!=='string'||!text.length)return false;
 if(ngTerminalSocket?.readyState!==WebSocket.OPEN||!ngTerminalInstance)return false;
 ngTerminalInstance.paste(text);
 ngTerminalInstance.focus();
 return true;
}
function ngStandaloneHidePasteFallback(){
 const panel=$('ng-shell-paste-help');
 if(panel)panel.hidden=true;
}
function ngStandaloneShowPasteFallback(x,y){
 const panel=$('ng-shell-paste-help');
 const input=$('ng-shell-paste-input');
 if(!panel||!input)return;
 panel.hidden=false;
 panel.style.left=Math.max(8,Math.min(x,window.innerWidth-310))+'px';
 panel.style.top=Math.max(8,Math.min(y,window.innerHeight-175))+'px';
 input.value='';
 input.focus();
 ngStandaloneHint('Einfügen: Strg+V oder Browser-Menü auf dem Eingabefeld');
}
// Right click pastes immediately on HTTPS/localhost when the Clipboard API
// permits it. On ordinary HTTP it cannot read the system clipboard; the
// unobtrusive native-paste field supports Ctrl+V and the browser's Paste menu.
function ngStandaloneRightPaste(event){
 event.preventDefault();
 if(!ngTerminalInstance||ngTerminalSocket?.readyState!==WebSocket.OPEN)return;
 const fallback=()=>ngStandaloneShowPasteFallback(event.clientX,event.clientY);
 if(navigator.clipboard?.readText&&window.isSecureContext){
  void navigator.clipboard.readText().then(text=>{
   if(!ngStandalonePaste(text))fallback();
  }).catch(fallback);
 }else{
  fallback();
 }
}
function ngStandaloneInstallKeys(){
 const term=ngTerminalInstance;
 if(!term)return;
 ngStandaloneInteractions?.dispose?.();
 let alive=true;
 const view=$('ng-terminal-screen');
 const onMouseDown=event=>{
  if(event.button===0)ngStandaloneMouseSelecting=true;
 };
 const onMouseUp=event=>{
  if(event.button!==0||!ngStandaloneMouseSelecting)return;
  ngStandaloneMouseSelecting=false;
  // xterm has already processed its mouseup and finalized the selection.
  if(term.hasSelection())ngStandaloneCopySelection();
 };
 const onDoubleClick=()=>{
  if(term.hasSelection())ngStandaloneCopySelection();
 };
 const onContextMenu=event=>ngStandaloneRightPaste(event);
 view.addEventListener('mousedown',onMouseDown);
 window.addEventListener('mouseup',onMouseUp);
 view.addEventListener('dblclick',onDoubleClick);
 view.addEventListener('contextmenu',onContextMenu);

 const onPaste=event=>{
  const text=event.clipboardData?.getData('text/plain');
  if(!text)return;
  event.preventDefault();
  ngStandaloneHidePasteFallback();
  ngStandalonePaste(text);
 };
 const input=$('ng-shell-paste-input');
 input?.addEventListener('paste',onPaste);
 const onEscape=event=>{
  if(event.key==='Escape'&&!$('ng-shell-paste-help')?.hidden){
   ngStandaloneHidePasteFallback();
   term.focus();event.preventDefault();
  }
 };
 document.addEventListener('keydown',onEscape);

 term.attachCustomKeyEventHandler(event=>{
  if(event.type!=='keydown')return true;
  if(event.ctrlKey&&event.altKey&&event.code==='KeyY'){
   event.preventDefault();
   const build=document.querySelector('meta[name="mupibox-admin-version"]')?.content?.slice(0,8)||'unbekannt';
   const face=term.options.fontFamily;
   const loaded=document.fonts?.check(`${term.options.fontSize}px "${face}"`)?'geladen':'nicht geladen';
   ngStandaloneHint(`Shell ${build} · ${term.cols}×${term.rows} · ${term.options.fontSize}px · ${face} (${loaded})`);
   return false;
  }
  if(event.ctrlKey&&event.shiftKey&&event.code==='KeyC'){
   event.preventDefault();ngStandaloneCopySelection();return false;
  }
  if(event.ctrlKey&&event.shiftKey&&(event.code==='Equal'||event.code==='NumpadAdd'||event.code==='Minus'||event.code==='NumpadSubtract'||event.code==='Digit0')){
   event.preventDefault();
   const delta=event.code==='Digit0'?0:event.code==='Minus'||event.code==='NumpadSubtract'?-1:1;
   term.options.fontSize=delta?Math.max(10,Math.min(24,term.options.fontSize+delta)):ngTerminalBaseFontSize();
   ngTerminalFit?.fit();
   ngTerminalSendSize();
   return false;
  }
  // Ctrl+Shift+V and Shift+Insert use the browser's native paste event;
  // this path continues to work on HTTP, unlike navigator.clipboard.readText.
  return true;
 });
 ngStandaloneInteractions={dispose(){
  if(!alive)return;
  alive=false;
  view.removeEventListener('mousedown',onMouseDown);
  window.removeEventListener('mouseup',onMouseUp);
  view.removeEventListener('dblclick',onDoubleClick);
  view.removeEventListener('contextmenu',onContextMenu);
  input?.removeEventListener('paste',onPaste);
  document.removeEventListener('keydown',onEscape);
  ngStandaloneHidePasteFallback();
 }};
}
function ngStandaloneCleanup(){
 ngStandaloneInteractions?.dispose();
 ngStandaloneInteractions=null;
 ngStandaloneMouseSelecting=false;
 ngStandaloneHidePasteFallback();
}
window.addEventListener('DOMContentLoaded',async()=>{
 const overlay=$('ng-shell-overlay');
 const open=$('ng-terminal-open');
 open.disabled=true;
 $('ng-shell-paste-cancel')?.addEventListener('click',()=>{
  ngStandaloneHidePasteFallback();
  ngTerminalInstance?.focus();
 });
 $('ng-shell-paste-input')?.addEventListener('keydown',event=>{
  if(event.key==='Enter'&&!event.shiftKey){
   event.preventDefault();
   if(ngStandalonePaste(event.currentTarget.value))ngStandaloneHidePasteFallback();
  }
 });
 try{
  await ngStandaloneAuthorize();
  await openNGTerminal();
 }catch(error){
  overlay.hidden=false;
  $('ng-shell-message').textContent=error.message;
  if(!authState.authenticated)open.hidden=true;
  else open.disabled=false;
 }
});