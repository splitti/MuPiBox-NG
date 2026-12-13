import { WTerm, GhosttyCore } from './vendor/wterm/wterm.js';

// Native DOM selection with a full Ghostty VT/WASM terminal core.
// Connection, login, PTY creation and permissions remain on the existing
// MuPiBox Go backend. No new port, service or credentials in JavaScript.
const $ = id => document.getElementById(id);
let terminal = null;
let terminalCore = null;
let socket = null;
let session = 0;
let toastTimer = null;
let cellWidthObserver = null;
function stopCellWidthRepair() {
  cellWidthObserver?.disconnect();
  cellWidthObserver = null;
}

// wterm's DOM renderer assigns a CSS custom property for each text run.
// On some Windows/browser combinations the computed width can collapse to
// one cell while the run contains dozens of characters. Clip/overflow rules
// must never discard those cells. Apply explicit pixel widths from the
// measured monospace terminal cell for *newly rendered rows only*.
// MutationObserver executes before paint, so there is no flash of clipped text.
function startCellWidthRepair(term) {
  stopCellWidthRepair();
  const host = $('wterm-terminal');
  const grid = host.querySelector('.term-grid');
  if (!grid) return;
  function repairRow(row) {
    if (!row?.classList?.contains('term-row')) return;
    const cellWidth = Number.parseFloat(getComputedStyle(host).getPropertyValue('--term-cell-width'));
    if (!Number.isFinite(cellWidth) || cellWidth <= 0) return;
    for (const span of row.querySelectorAll(':scope > span, :scope > .term-link > span')) {
      const declared = Number.parseInt(span.style.getPropertyValue('--term-span-cols'), 10);
      // One-column spans carrying longer ASCII text must not lose their
      // trailing characters if the renderer's width property is absent.
      const graphemes = Array.from(span.textContent || '').length;
      const natural = span.classList.contains('term-wide') ? 2 : Math.max(1, graphemes);
      const count = Math.min(term.cols, Math.max(
        Number.isFinite(declared) && declared > 0 ? declared : 1,
        natural
      ));
      const target = (count * cellWidth) + 'px';
      if (span.style.width !== target) span.style.width = target;
    }
  }
  function repair() {
    for (const row of grid.querySelectorAll('.term-row')) repairRow(row);
  }
  repair();
  cellWidthObserver = new MutationObserver(changes => {
    const rows = new Set();
    for (const change of changes) {
      const node = change.target;
      if (node?.classList?.contains('term-row')) rows.add(node);
      else if (node instanceof Element) {
        const row = node.closest('.term-row');
        if (row) rows.add(row);
        // Renderer can replace the entire grid on a resize.
        if (node === grid) for (const row of grid.querySelectorAll('.term-row')) rows.add(row);
      }
    }
    for (const row of rows) repairRow(row);
  });
  cellWidthObserver.observe(grid, {childList:true,subtree:true});
}

function tellAdmin(text,connected){
  if(!embedded||window.parent===window)return;
  // Same-origin admin frame only. Never send secrets, commands or PTY data.
  window.parent.postMessage({type:'mupibox-wterm',text,connected},location.origin);
}
// Explicit, high-contrast ANSI colors shared by the Ghostty engine and the
// DOM. Without syncing the two, Ghostty resolves 0-15 into its own softer
// RGB palette while the stylesheet advertises different ANSI colors.
const MUPI_TERMINAL_THEME = Object.freeze({
  foreground:'#e5edf7',
  background:'#000000',
  cursor:'#d5e6ff',
  palette:Object.freeze([
    '#101720', // 0 black
    '#ff7188', // 1 red
    '#88e39b', // 2 green
    '#ffd16a', // 3 yellow
    '#78b4ff', // 4 blue
    '#d7a2ff', // 5 magenta
    '#56dce3', // 6 cyan
    '#dbe4f2', // 7 white
    '#8896ad', // 8 bright black / gray
    '#ff91a2', // 9 bright red
    '#b2f0ae', // 10 bright green
    '#ffe19a', // 11 bright yellow
    '#a2cbff', // 12 bright blue
    '#edc3ff', // 13 bright magenta
    '#8af0f0', // 14 bright cyan
    '#ffffff', // 15 bright white
  ]),
});
function applyMuPiTerminalTheme(core, host) {
  const theme=MUPI_TERMINAL_THEME;
  const rgb=hex=>Number.parseInt(hex.slice(1),16);
  core.setThemeColors({
    foreground:rgb(theme.foreground),
    background:rgb(theme.background),
    cursor:rgb(theme.cursor),
    palette:theme.palette.map(rgb),
  });
  host.style.setProperty('--term-fg',theme.foreground);
  host.style.setProperty('--term-bg',theme.background);
  host.style.setProperty('--term-cursor',theme.cursor);
  theme.palette.forEach((color,i)=>host.style.setProperty('--term-color-'+i,color));
}
const encoder = new TextEncoder();
const embedded=new URLSearchParams(location.search).get('embedded')==='1';

function notice(text, ok = false) {
  $('wterm-overlay').hidden = ok;
  if (!ok) $('wterm-message').textContent = text;
  $('wterm-reconnect').disabled = ok;
  tellAdmin(ok?'Verbunden als mupibox':text,ok);
}
function hint(text) {
  const el = $('wterm-hint');
  el.textContent = text;
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.hidden = true; }, 1800);
}
function emit(data) {
  if (socket?.readyState === WebSocket.OPEN) socket.send(data);
}
function resize(cols, rows) {
  if (socket?.readyState === WebSocket.OPEN && cols > 0 && rows > 0) {
    socket.send(JSON.stringify({type:'resize',cols,rows}));
  }
}
function shellPaste(text) {
  if (typeof text !== 'string' || !text || !terminal || socket?.readyState !== WebSocket.OPEN) return false;
  // Send to the PTY as terminal input. WTerm handles local key bindings,
  // while Bash receives the exact UTF-8 characters via the binary socket.
  emit(encoder.encode(text));
  terminal.focus();
  return true;
}
function releaseTerminal() {
  stopCellWidthRepair();
  terminal?.destroy();
  terminal = null;
  terminalCore?.dispose();
  terminalCore = null;
}
function stop() {
  session++;
  const ws = socket; socket = null;
  if (ws) try { ws.close(1000,'Terminal closed'); } catch (_) {}
  releaseTerminal();
  $('wterm-terminal').replaceChildren();
}
function installMouse() {
  const host=$('wterm-terminal');
  host.addEventListener('mouseup',event=>{
    if (event.button !== 0) return;
    const selected=terminal?.getSelectionText() || window.getSelection()?.toString();
    if (!selected) return;
    // Copy the existing native DOM selection in-place, preserving its
    // highlight. A clipboard textarea would clear this visual selection.
    let copied=false;
    try { copied=document.execCommand('copy'); } catch (_) {}
    if (copied) hint('Markierung kopiert');
    else hint('Markiert – zum Kopieren Strg+C verwenden');
  });
  host.addEventListener('contextmenu',event=>{
    event.preventDefault();
    if(socket?.readyState !== WebSocket.OPEN)return;
    const fallback=()=>{
      const panel=$('wterm-paste');
      panel.hidden=false;
      $('wterm-paste-input').value='';
      $('wterm-paste-input').focus();
    };
    if(window.isSecureContext&&navigator.clipboard?.readText){
      void navigator.clipboard.readText().then(value=>{if(!shellPaste(value))fallback()}).catch(fallback);
    }else fallback();
  });
  $('wterm-paste-input').addEventListener('paste',event=>{
    const value=event.clipboardData?.getData('text/plain');
    if(value){event.preventDefault();$('wterm-paste').hidden=true;shellPaste(value);}
  });
  $('wterm-paste-input').addEventListener('keydown',event=>{
    if(event.key==='Enter'&&!event.shiftKey){
      event.preventDefault();
      if(shellPaste(event.currentTarget.value))$('wterm-paste').hidden=true;
    }
  });
  $('wterm-paste-cancel').addEventListener('click',()=>{
    $('wterm-paste').hidden=true;terminal?.focus();
  });
}
async function authenticate() {
  const response=await fetch('/api/admin/auth',{credentials:'same-origin',cache:'no-store'});
  if (!response.ok) throw new Error('Admin-Anmeldung nicht erreichbar (HTTP '+response.status+')');
  const auth=await response.json();
  if (!auth.protected || !auth.authenticated) throw new Error('Bitte zuerst im Admin-Interface anmelden.');
  const check=await fetch('/api/admin/system/terminal/check?expert=1',{credentials:'same-origin',cache:'no-store'});
  if(!check.ok){
    const body=await check.json().catch(()=>({}));
    throw new Error('Terminal-Zugriff verweigert: '+(body.error||'HTTP '+check.status));
  }
  const state=await check.json();
  if(!state.ready)throw new Error('Terminal ist momentan nicht bereit.');
}
async function connect() {
  if(socket || terminal)return;
  const current=++session;
  notice('Prüfe Admin-Anmeldung …');
  $('wterm-reconnect').disabled=true;
  try{
    await authenticate();
    if(current!==session)return;
    notice('Lade wterm …');
    await document.fonts.load('400 14px "MuPi Terminal Classic"','MuPiBox 012345');
    if(current!==session)return;
    const hash=document.querySelector('meta[name="mupibox-admin-version"]')?.content||'';
    terminalCore=await GhosttyCore.load({
      wasmPath:'/admin/vendor/wterm/ghostty-vt.wasm'+(hash?'?v='+hash:''),
      foregroundColor:'#dedede',
      backgroundColor:'#000000',
      imageStorageLimit:0,
    });
    if(current!==session){terminalCore.dispose();terminalCore=null;return;}
    applyMuPiTerminalTheme(terminalCore,$('wterm-terminal'));
    terminal=new WTerm($('wterm-terminal'),{
      core:terminalCore,
      autoResize:true,
      onData:data=>emit(encoder.encode(data)),
      onBinary:data=>emit(data),
      onResize:(cols,rows)=>resize(cols,rows),
    });
    await terminal.init();
    if(current!==session)return;
    startCellWidthRepair(terminal);
    // wterm 0.5.5 exposes the active Ghostty core on .bridge. Applications
    // such as htop request DECSET 1000/1006 and would otherwise intercept
    // left-drag. PuTTY-style terminals instead reserve the mouse for native
    // browser text selection. Keep all other VT modes (including alt screen).
    // Pinned @wterm/dom and @wterm/core versions are tested in Chromium.
    if(typeof terminal.bridge?.mouseTracking !== 'function') {
      throw new Error('wterm Mausauswahl-Schnittstelle nicht verfügbar');
    }
    terminal.bridge.mouseTracking = () => 0;
    const protocol=location.protocol==='https:'?'wss:':'ws:';
    const ws=new WebSocket(protocol+'//'+location.host+'/api/admin/system/terminal?expert=1&cols='+terminal.cols+'&rows='+terminal.rows);
    socket=ws;
    ws.binaryType='arraybuffer';
    ws.onopen=()=>{
      if(current!==session)return;
      notice('',true);
      resize(terminal.cols,terminal.rows);
      terminal.focus();
    };
    ws.onmessage=event=>{
      if(current!==session)return;
      if(event.data instanceof ArrayBuffer)terminal.write(new Uint8Array(event.data));
      else if(typeof event.data==='string')terminal.write(event.data);
    };
    ws.onclose=event=>{
      if(current!==session)return;
      socket=null;
      releaseTerminal();
      notice('Verbindung beendet (Code '+event.code+'). Erneut verbinden.');
    };
    ws.onerror=()=>{if(current===session)notice('WebSocket-Verbindung fehlgeschlagen.');};
  }catch(error){
    if(current!==session)return;
    releaseTerminal();
    notice('wterm konnte nicht starten: '+(error?.message||String(error)));
  }finally{
    if(current===session&&!socket)$('wterm-reconnect').disabled=false;
  }
}
if(embedded){
  window.addEventListener('message',event=>{
    if(event.origin!==location.origin||event.source!==window.parent)return;
    const command=event.data;
    if(command?.type!=='mupibox-terminal')return;
    if(command.action==='reconnect'){
      stop();void connect();
    }else if(command.action==='clear'){
      // Clear only the rendered terminal buffer; do not inject shell commands.
      terminal?.write('\x1b[2J\x1b[H');
      terminal?.focus();
    }else if(command.action==='font'){
      const family=command.value==='modern'?'MuPi Terminal':'MuPi Terminal Classic';
      const host=$('wterm-terminal');
      const spec='400 14px "'+family+'"';
      void document.fonts.load(spec,'MuPiBox 012345').then(()=>{
        host.style.setProperty('--term-font-family','"'+family+'",monospace');
        terminal?.fit();
        if(terminal)startCellWidthRepair(terminal);
      }).catch(()=>{});
    }
  });
}
installMouse();
$('wterm-reconnect').addEventListener('click',()=>{stop();void connect();});
window.addEventListener('pagehide',stop);
void connect();
