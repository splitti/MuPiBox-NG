package server

// A complete management view runs inside the existing authenticated Admin.
// The untrusted app page is an opaque-origin iframe and speaks only through
// a small host-owned, per-app permission-checked bridge.
import (
    "crypto/rand"
    "crypto/sha256"
    "encoding/hex"
    "errors"
    "html"
    "io"
    "mime"
    "net/http"
    "os"
    "path"
    "path/filepath"
    "strings"
    "sync"
    "time"

    "mupibox/internal/pluginapps"
)

// Sandboxed documents have opaque origins: SameSite=Strict correctly blocks
// the Admin cookie on their subresource requests. Use a bounded, expiring,
// read-only asset lease, not an Admin cookie or a reusable API credential.
type pluginAdminAssetLease struct {
    id, version, entry, sessionDigest string
    passwordFingerprint [32]byte
    expires time.Time
    manifest os.FileInfo
}

func (a *API) registerPluginAdminPageRoutes(mux *http.ServeMux, manager *pluginapps.Manager) {
    var leaseMu sync.Mutex
    leases := make(map[string]pluginAdminAssetLease)
    const maxLeases = 128
    const leaseTTL = time.Hour
    issueLease := func(r *http.Request, app pluginapps.App)(string,error){
        cookie,err:=r.Cookie(adminSessionCookie)
        if err!=nil{return "",err}
        hash,protected,err:=a.adminPasswordHash()
        if err!=nil||!protected||!a.adminAuthenticatedWithHash(r,hash){return "",errors.New("Admin session expired")}
        manifest,err:=os.Lstat(filepath.Join(manager.Root,"installed",app.ID,"manifest.json"))
        if err!=nil||!manifest.Mode().IsRegular(){return "",errors.New("App installation unavailable")}
        var random [32]byte
        if _,err=rand.Read(random[:]);err!=nil{return "",err}
        token:=hex.EncodeToString(random[:])
        now:=time.Now()
        leaseMu.Lock()
        defer leaseMu.Unlock()
        for key,lease:=range leases{if !now.Before(lease.expires){delete(leases,key)}}
        if len(leases)>=maxLeases{return "",errors.New("Too many management pages; try again later")}
        leases[token]=pluginAdminAssetLease{id:app.ID,version:app.Version,entry:app.Admin.Entry,
            sessionDigest:adminCookieDigest(hash,cookie.Value),passwordFingerprint:sha256.Sum256([]byte(hash)),expires:now.Add(leaseTTL),manifest:manifest}
        return token,nil
    }
    assetApp := func(w http.ResponseWriter,r *http.Request,id,token string)(pluginapps.App,bool){
        leaseMu.Lock()
        lease,ok:=leases[token]
        if ok && !time.Now().Before(lease.expires){delete(leases,token);ok=false}
        leaseMu.Unlock()
        if !ok || lease.id!=id || !a.communityAppsEnabled(){problem(w,403,errors.New("invalid management asset lease"));return pluginapps.App{},false}
        hash,protected,err:=a.adminPasswordHash()
        if err!=nil||!protected||lease.passwordFingerprint!=sha256.Sum256([]byte(hash)){problem(w,403,errors.New("Admin session expired"));return pluginapps.App{},false}
        active,err:=a.Store.HasAdminSession(lease.sessionDigest,time.Now())
        if err!=nil||!active{problem(w,403,errors.New("Admin session expired"));return pluginapps.App{},false}
        app,err:=manager.Lookup(id)
        manifest,statErr:=os.Lstat(filepath.Join(manager.Root,"installed",id,"manifest.json"))
        if err!=nil||!app.Enabled||app.Admin==nil||app.Version!=lease.version||app.Admin.Entry!=lease.entry||
            statErr!=nil||!os.SameFile(lease.manifest,manifest)||!lease.manifest.ModTime().Equal(manifest.ModTime())||lease.manifest.Size()!=manifest.Size(){
            problem(w,404,errors.New("app management changed"));return pluginapps.App{},false
        }
        return app,true
    }
    adminApp:=func(w http.ResponseWriter,r *http.Request,id string)(pluginapps.App,bool){
        if !a.requireAdminProtected(w,r){return pluginapps.App{},false}
        if !a.adminAuthenticated(r) || !a.communityAppsEnabled() {
            problem(w,403,errors.New("authenticated NG Admin required"))
            return pluginapps.App{},false
        }
        app,err:=manager.Lookup(id)
        if err!=nil || !app.Enabled || app.Admin==nil {
            problem(w,404,errors.New("no app management page"))
            return pluginapps.App{},false
        }
        return app,true
    }
    mux.HandleFunc("GET /plugin-apps/admin",func(w http.ResponseWriter,r *http.Request){
        id:=r.URL.Query().Get("id")
        app,ok:=adminApp(w,r,id)
        if !ok{return}
        if !pluginapps.CheckID(id){problem(w,400,errors.New("invalid ID"));return}
        token,err:=issueLease(r,app)
        if err!=nil{problem(w,503,err);return}
        w.Header().Set("Content-Type","text/html; charset=utf-8")
        w.Header().Set("Cache-Control","no-store")
        w.Header().Set("Referrer-Policy","no-referrer")
        w.Header().Set("X-Content-Type-Options","nosniff")
        w.Header().Set("Content-Security-Policy",
            "default-src 'none'; script-src 'self'; frame-src 'self'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; object-src 'none'; form-action 'none'; frame-ancestors 'none'")
        page:=strings.NewReplacer("__APP_ID__",id,"__APP_NAME__",html.EscapeString(app.Name),"__ASSET_LEASE__",token).Replace(pluginAdminPage)
        _,_=io.WriteString(w,page)
    })
    mux.HandleFunc("GET /plugin-apps/admin/runner.js",func(w http.ResponseWriter,r *http.Request){
        if !a.requireAdminProtected(w,r)||!a.adminAuthenticated(r){problem(w,403,errors.New("Admin required"));return}
        w.Header().Set("Content-Type","application/javascript; charset=utf-8")
        w.Header().Set("Cache-Control","no-store")
        _,_=io.WriteString(w,pluginAdminRunnerJS)
    })
    mux.HandleFunc("GET /plugin-apps/admin/sdk.js",func(w http.ResponseWriter,r *http.Request){
        // This SDK is unprivileged; without the authenticated runner and
        // its source-checked postMessage handler it cannot access any files.
        w.Header().Set("Content-Type","application/javascript; charset=utf-8")
        w.Header().Set("Cache-Control","no-store")
        w.Header().Set("Access-Control-Allow-Origin","*")
        _,_=io.WriteString(w,pluginAdminSDKJS)
    })
    mux.HandleFunc("POST /api/admin/plugin-apps/{id}/admin-actions",func(w http.ResponseWriter,r *http.Request){
        a.handlePluginAdminBridge(w,r,manager,r.PathValue("id"))
    })
    serveAsset:=func(w http.ResponseWriter,r *http.Request){
        id,asset:=r.PathValue("id"),r.PathValue("asset")
        var app pluginapps.App
        var ok bool
        sourcePath:="/api/admin/plugin-apps/"+id+"/admin-assets/admin/"
        if strings.HasPrefix(r.URL.Path,"/plugin-apps/admin/assets/") {
            token,rest,found:=strings.Cut(asset,"/")
            if !found || len(token)!=64{problem(w,404,os.ErrNotExist);return}
            app,ok=assetApp(w,r,id,token)
            asset=rest
            sourcePath="/plugin-apps/admin/assets/"+id+"/"+token+"/admin/"
        }else{
            app,ok=adminApp(w,r,id)
        }
        if !ok{return}
        if !strings.HasPrefix(asset,"admin/"){
            problem(w,404,os.ErrNotExist);return
        }
        // Executable app HTML is only the exact declared management entry;
        // other resources must be from the same packaged admin subtree.
        if (strings.EqualFold(path.Ext(asset),".html") || strings.EqualFold(path.Ext(asset),".htm")) && asset!=app.Admin.Entry {
            problem(w,404,os.ErrNotExist);return
        }
        file,err:=manager.File(id,asset)
        if err!=nil{problem(w,404,os.ErrNotExist);return}
        source:=r.Host+sourcePath
        sdk:=r.Host+"/plugin-apps/admin/sdk.js"
        w.Header().Set("Content-Security-Policy",
            "sandbox allow-scripts; default-src 'none'; "+
            "script-src "+source+" "+sdk+"; style-src "+source+" 'unsafe-inline'; "+
            "img-src "+source+" data: blob:; font-src "+source+"; media-src "+source+" blob:; "+
            "connect-src "+source+"; object-src 'none'; base-uri 'none'; "+
            "form-action 'none'; frame-src 'none'; frame-ancestors 'self'")
        w.Header().Set("Access-Control-Allow-Origin","*")
        w.Header().Set("Referrer-Policy","no-referrer")
        w.Header().Set("Cache-Control","no-store")
        w.Header().Set("X-Content-Type-Options","nosniff")
        if asset==app.Admin.Entry {
            data,err:=os.ReadFile(file)
            if err!=nil{problem(w,404,err);return}
            if len(data)>4<<20{problem(w,400,errors.New("HTML too large"));return}
            injection:=[]byte("<script src=\"/plugin-apps/admin/sdk.js\"></script>")
            where:=strings.Index(strings.ToLower(string(data)),"<head>")
            if where>=0{
                where+=len("<head>")
                data=append(append(append([]byte{},data[:where]...),injection...),data[where:]...)
            }else{
                data=append(injection,data...)
            }
            w.Header().Set("Content-Type","text/html; charset=utf-8")
            _,_=w.Write(data)
            return
        }
        if ct:=mime.TypeByExtension(strings.ToLower(path.Ext(asset)));ct!=""{
            w.Header().Set("Content-Type",ct)
        }
        http.ServeFile(w,r,file)
    }
    mux.HandleFunc("GET /api/admin/plugin-apps/{id}/admin-assets/{asset...}",serveAsset)
    // This GET-only route explicitly verifies the read-only lease instead
    // of passing through the generic cookie-only Admin middleware.
    mux.HandleFunc("GET /plugin-apps/admin/assets/{id}/{asset...}",serveAsset)
}

const pluginAdminPage = `<!doctype html>
<html lang="de"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>MuPiBox · App-Verwaltung</title>
<style>
html,body{height:100%;margin:0;background:#101d2e;color:#f0f5ff;font-family:system-ui,sans-serif}
header{display:flex;align-items:center;gap:18px;min-height:68px;padding:8px 22px;background:#1c2d46;box-sizing:border-box}
header a{color:#eaf4ff;padding:13px 20px;background:#32496b;border-radius:12px;text-decoration:none}
header h1{font-size:21px;margin:0;flex:1}
#status{padding:12px 22px;min-height:20px}
@media(max-width:640px){header{flex-wrap:wrap;padding:10px 14px;gap:10px}
header h1{font-size:18px;flex-basis:100%}header a{padding:8px 12px}
#status{padding:8px 14px}iframe{height:calc(100vh - 145px)}}
iframe{display:block;width:100%;height:calc(100vh - 110px);border:0;background:#f5f6f9}
</style></head><body data-app-id="__APP_ID__" data-asset-lease="__ASSET_LEASE__">
<header><a href="/admin/#providers/plugins">← Community-Apps</a><h1>__APP_NAME__ · Verwaltung</h1></header>
<div id="status" role="status" aria-live="polite"></div>
<iframe id="admin-app" title="App-Verwaltung" sandbox="allow-scripts" allow="microphone 'none'; camera 'none'" referrerpolicy="no-referrer"></iframe>
<script src="/plugin-apps/admin/runner.js" defer></script>
</body></html>`

const pluginAdminRunnerJS = `(function(){
"use strict";
const id=document.body.dataset.appId;
const frame=document.getElementById("admin-app");
const status=document.getElementById("status");
let inFlight=0;
let recording=null;
const recordPanel=document.createElement("div");
recordPanel.hidden=true;
recordPanel.setAttribute("role","status");
recordPanel.style.cssText="padding:12px 22px;background:#913b27;color:#fff;position:relative;z-index:1";
status.after(recordPanel);
const note=document.createElement("span");
const controls=document.createElement("span");
recordPanel.append(note,controls);
function button(label,fn){const b=document.createElement("button");b.type="button";b.textContent=label;b.addEventListener("click",fn);controls.append(b);return b}
async function recordCall(payload){
 const response=await fetch("/api/admin/plugin-apps/"+encodeURIComponent(id)+"/admin-actions",{
  method:"POST",credentials:"same-origin",cache:"no-store",headers:{"Content-Type":"application/json"},
  signal:AbortSignal.timeout(payload.action==="local.stop"?10000:4000),body:JSON.stringify({method:"audio.record",payload})
 });
 const data=await response.json();if(!response.ok)throw Error(data.error||data.message||"Recording denied");return data;
}
function cleanup(rec){
 clearInterval(rec.poll);clearTimeout(rec.limit);
 if(rec.stream)rec.stream.getTracks().forEach(t=>t.stop());
 if(recording===rec){recording=null;recordPanel.hidden=true;controls.replaceChildren()}
}
async function finish(rec,save){
 if(recording!==rec||rec.finishing)return;
 rec.finishing=true;clearInterval(rec.poll);clearTimeout(rec.limit);
 try{
  let result={cancelled:true};
  if(rec.token){result=await recordCall({action:save?"local.stop":"local.cancel",token:rec.token})}
  else if(rec.recorder){
   if(rec.recorder.state!=="inactive"){rec.recorder.stop();await rec.ended}
   if(rec.stream)rec.stream.getTracks().forEach(t=>t.stop());
   if(save){
    const blob=new Blob(rec.parts,{type:rec.mime});
    if(!blob.size||rec.size>8*1024*1024||blob.size>8*1024*1024)throw Error("Invalid recording size");
    const bytes=new Uint8Array(await blob.arrayBuffer());let binary="";
    for(let i=0;i<bytes.length;i+=16384)binary+=String.fromCharCode.apply(null,bytes.subarray(i,i+16384));
    result=await recordCall({action:"save",path:rec.path,data:btoa(binary),expectedRevision:rec.revision});
   }
  }else if(save){throw Error("Recording not started")}
  rec.resolve(result);return result;
 }catch(error){rec.reject(error);return {error:String(error.message||error)}}
 finally{cleanup(rec)}
}
async function recordingAction(method,payload){
 if(method==="recording.list"){
  const local=await recordCall({action:"list"});
  let browser=[];
  if(navigator.mediaDevices){try{browser=(await navigator.mediaDevices.enumerateDevices()).filter(x=>x.kind==="audioinput").map(x=>({id:x.deviceId,label:x.label||"Browser microphone"}))}catch(_){/* Box microphones remain available independently. */}}
  return {box:local.devices,browser,secureContext:window.isSecureContext};
 }
 if(method==="recording.start"){
  if(recording)throw Error("Another recording is active");
  if(!payload||typeof payload.path!=="string"||payload.path.length>240||!["browser","box"].includes(payload.source))throw Error("Invalid recording options");
  await recordCall({action:"check",path:payload.path});
  if(recording)throw Error("Another recording is active");
  const rec={path:payload.path,revision:payload.expectedRevision||"",source:payload.source,device:payload.deviceId||"",parts:[],size:0,started:0};
  recording=rec;recordPanel.hidden=false;controls.replaceChildren();
  note.textContent="Aufnahme bestätigen · "+rec.path+" · "+(rec.source==="box"?"MuPiBox":"Browser");
  const result=new Promise((resolve,reject)=>{rec.resolve=resolve;rec.reject=reject});
  rec.limit=setTimeout(()=>finish(rec,false),30000);
  button("Aufnahme starten",async()=>{
   if(rec.starting||rec.finishing)return;
   rec.starting=true;controls.replaceChildren();button("Abbrechen",()=>finish(rec,false));
   try{
    await recordCall({action:"check"});
    if(recording!==rec||rec.finishing)return;
    if(rec.source==="box"){
     const local=await recordCall({action:"local.start",path:rec.path,device:rec.device,expectedRevision:rec.revision});
     rec.token=local.token;
     if(recording!==rec||rec.finishing){await recordCall({action:"local.cancel",token:rec.token});return}
    }else{
     if(!window.isSecureContext||!navigator.mediaDevices||!window.MediaRecorder)throw Error("HTTPS and MediaRecorder required");
     rec.mime=rec.path.toLowerCase().endsWith(".ogg")?"audio/ogg;codecs=opus":rec.path.toLowerCase().endsWith(".webm")?"audio/webm;codecs=opus":"";
     if(!rec.mime||!MediaRecorder.isTypeSupported(rec.mime))throw Error("Unsupported format: use .webm or .ogg with Opus");
     const stream=await navigator.mediaDevices.getUserMedia({audio:rec.device?{deviceId:{exact:rec.device},channelCount:1}: {channelCount:1},video:false});
     if(recording!==rec||rec.finishing){stream.getTracks().forEach(t=>t.stop());return}
     rec.stream=stream;rec.recorder=new MediaRecorder(stream,{mimeType:rec.mime,audioBitsPerSecond:32000});
     rec.ended=new Promise(resolve=>rec.recorder.addEventListener("stop",resolve,{once:true}));
     rec.recorder.ondataavailable=e=>{rec.size+=e.data.size;if(rec.size>8*1024*1024){finish(rec,false);return}if(e.data.size)rec.parts.push(e.data)};
     rec.recorder.onerror=()=>finish(rec,false);
     stream.getTracks().forEach(t=>t.addEventListener("ended",()=>finish(rec,false)));
     rec.recorder.start(250);
    }
    rec.started=Date.now();clearTimeout(rec.limit);rec.limit=setTimeout(()=>finish(rec,true),120000);
    note.textContent="Mikrofon aktiv · "+rec.path;
    controls.replaceChildren();button("Stoppen & speichern",()=>finish(rec,true));button("Abbrechen",()=>finish(rec,false));
    if(rec.recorder){button("Pause / Weiter",()=>{if(rec.recorder.state==="recording")rec.recorder.pause();else if(rec.recorder.state==="paused")rec.recorder.resume()})}
    rec.poll=setInterval(async()=>{
     if(rec.checking||rec.finishing)return;rec.checking=true;
     try{
      const state=await recordCall(rec.token?{action:"local.status",token:rec.token}:{action:"check"});
      if(state.done)await finish(rec,true);
     }catch(_){await finish(rec,false)}finally{rec.checking=false}
    },1000);
   }catch(error){rec.reject(error);cleanup(rec)}
  });
  button("Abbrechen",()=>finish(rec,false));
  return result;
 }
 const rec=recording;
 if(method==="recording.status")return {state:!rec?"idle":rec.finishing?"stopping":!rec.started?"pending":rec.recorder?.state||"recording",durationMs:rec?.started?Date.now()-rec.started:0};
 if(!rec)throw Error("No active recording");
 if(method==="recording.cancel"){await finish(rec,false);return {cancelled:true}}
 if(!rec.started)throw Error("Recording not started");
 if(method==="recording.stop"){const result=await finish(rec,true);if(!result||result.error)throw Error(result?.error||"Recording is already stopping");return result}
 if(method==="recording.pause"||method==="recording.resume"){
  if(!rec.recorder)throw Error("Pause is currently only supported for browser recordings");
  if(method==="recording.pause"&&rec.recorder.state==="recording")rec.recorder.pause();
  if(method==="recording.resume"&&rec.recorder.state==="paused")rec.recorder.resume();
  return {state:rec.recorder.state};
 }
 throw Error("Unsupported recording action");
}
window.addEventListener("pagehide",()=>{if(recording)finish(recording,false)});
document.addEventListener("visibilitychange",()=>{if(document.hidden&&recording)finish(recording,false)});

window.addEventListener("message",async function(e){
 if(e.source!==frame.contentWindow || !e.data || e.data.kind!=="mupi.admin.call")return;
 const {seq,method,payload}=e.data;
 if(!Number.isSafeInteger(seq)||seq<0||seq>2147483647)return;
 const reply=data=>frame.contentWindow.postMessage({kind:"mupi.admin.reply",seq,...data},"*");
 if(["recording.list","recording.start","recording.status","recording.stop","recording.cancel","recording.pause","recording.resume"].includes(method)){
  if(inFlight>=8){reply({error:"Too many requests"});return}
  inFlight++;
  try{reply({data:await recordingAction(method,payload)})}catch(error){reply({error:String(error.message||error)})}finally{inFlight--}
  return;
 }
 if(!["settings.read","settings.write","files.list","files.read","files.write","files.trash","library.folders","library.tracks"].includes(method)){
  reply({error:"Unsupported management method"});return;
 }
 if(inFlight>=8){reply({error:"Too many requests"});return}
 inFlight++;
 try{
  const response=await fetch("/api/admin/plugin-apps/"+encodeURIComponent(id)+"/admin-actions",{
   method:"POST",credentials:"same-origin",cache:"no-store",
   headers:{"Content-Type":"application/json"},
   body:JSON.stringify({method,payload})
  });
  const data=await response.json();
  if(!response.ok){const error=Error(data.error||data.message||"HTTP "+response.status);if(method.startsWith("library."))error.status=response.status;throw error}
  reply({data});
 }catch(error){reply({error:String(error.message||error),status:error.status})}
 finally{inFlight--}
});
const lease=document.body.dataset.assetLease;
fetch("/api/admin/plugin-apps",{credentials:"same-origin",cache:"no-store"}).then(async response=>{
 if(!response.ok)throw Error("Admin-Sitzung abgelaufen");
 const data=await response.json();
 const app=(data.apps||[]).find(x=>x.id===id);
 if(!app || !app.enabled || !app.admin || typeof app.admin.entry!=="string")
  throw Error("App-Verwaltung nicht verfügbar");
 frame.src="/plugin-apps/admin/assets/"+encodeURIComponent(id)+"/"+encodeURIComponent(lease)+"/"+
  app.admin.entry.split("/").map(encodeURIComponent).join("/");
 status.textContent="";
}).catch(err=>{status.textContent=err.message});
window.addEventListener("pagehide",()=>{frame.src="about:blank"});
})();`

const pluginAdminSDKJS = `(function(global){
"use strict";
let seq=0;
const pending=new Map();
function invoke(method,payload){
 return new Promise((resolve,reject)=>{
  if(pending.size>=8)return reject(Error("Too many management requests"));
  const id=++seq;
  const timer=setTimeout(()=>{pending.delete(id);reject(Error("Request timeout"))},method==="recording.start"?180000:30000);
  pending.set(id,{resolve,reject,timer});
  global.parent.postMessage({kind:"mupi.admin.call",seq:id,method,payload},"*");
 });
}
global.addEventListener("message",event=>{
 if(event.source!==global.parent || !event.data || event.data.kind!=="mupi.admin.reply")return;
 const p=pending.get(event.data.seq);
 if(!p)return;
 clearTimeout(p.timer);pending.delete(event.data.seq);
 if(event.data.error){const error=Error(event.data.error);if(Number.isInteger(event.data.status))error.status=event.data.status;p.reject(error)}else p.resolve(event.data.data);
});
function encode(buffer) {
 const bytes=new Uint8Array(buffer);
 const step=0x4000;
 let binary="";
 for(let i=0;i<bytes.length;i+=step){
  binary+=String.fromCharCode.apply(null,bytes.subarray(i,i+step));
 }
 return btoa(binary);
}
function decode(data){
 const text=atob(data);
 const bytes=new Uint8Array(text.length);
 for(let i=0;i<text.length;i++)bytes[i]=text.charCodeAt(i);
 return bytes;
}
global.MuPiBoxAdminSDK=Object.freeze({
 library:Object.freeze({
  folders:(query="",offset=0,limit=50)=>invoke("library.folders",{query,offset,limit}),
  tracks:(folderID,offset=0,limit=50)=>invoke("library.tracks",{folder_id:folderID,offset,limit})
 }),
 audio:Object.freeze({
  listInputDevices:()=>invoke("recording.list",{}),
  startRecording:options=>invoke("recording.start",options),
  stopRecording:()=>invoke("recording.stop",{}),
  cancelRecording:()=>invoke("recording.cancel",{}),
  pauseRecording:()=>invoke("recording.pause",{}),
  resumeRecording:()=>invoke("recording.resume",{}),
  getRecordingStatus:()=>invoke("recording.status",{}),
  playRecording:async name=>{
   if(typeof name!=="string"||!/\.(ogg|webm)$/i.test(name))throw TypeError("Recording path required");
   const result=await invoke("files.read",{path:name});
   const type=name.toLowerCase().endsWith(".ogg")?"audio/ogg":"audio/webm";
   const url=URL.createObjectURL(new Blob([decode(result.data)],{type}));
   const player=new Audio(url);
   const release=()=>URL.revokeObjectURL(url);
   player.addEventListener("ended",release,{once:true});player.addEventListener("error",release,{once:true});
   try{await player.play();return {player,release}}catch(e){release();throw e}
  },
  deleteRecording:(name,options)=>{if(typeof name!=="string"||!/\.(ogg|webm)$/i.test(name))throw TypeError("Recording path required");return invoke("files.trash",{path:name,expectedRevision:options&&options.expectedRevision||"",confirmName:options&&options.confirmName||""})}
 }),
 settings:Object.freeze({
  get:()=>invoke("settings.read",{}),
  set:(value,options)=>invoke("settings.write",{value,expectedRevision:options&&options.expectedRevision})
 }),
 files:Object.freeze({
  list:(directory="")=>invoke("files.list",{path:directory}),
  read:async name=>{
   const data=await invoke("files.read",{path:name});
   return {blob:new Blob([decode(data.data)]),revision:data.revision,path:data.path,size:data.size};
  },
  write:async(name,blob,options)=>{
   if(!(blob instanceof Blob)||blob.size>8*1024*1024||blob.size===0)
    throw TypeError("A non-empty Blob up to 8 MiB is required");
   const data=encode(await blob.arrayBuffer());
   return invoke("files.write",{path:name,data,expectedRevision:options&&options.expectedRevision||""});
  },
  trash:(name,options)=>invoke("files.trash",{
   path:name,expectedRevision:options&&options.expectedRevision||"",
   confirmName:options&&options.confirmName||""
  })
 })
});
})(window);`