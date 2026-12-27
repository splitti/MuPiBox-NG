package server

import (
    "archive/zip"
    "bytes"
    "encoding/json"
    "encoding/base64"
    "net/http"
    "net/http/httptest"
    "os"
    "regexp"
    "os/exec"
    "context"
    "sync/atomic"
    "time"
    "syscall"
    "strings"
    "testing"

    "mupibox/internal/pluginapps"
    "mupibox/internal/library"
    "path/filepath"
    "mupibox/internal/store"
)

func pluginAdminPagePackage(t *testing.T) []byte {
    t.Helper()
    manifest:=map[string]any{
      "apiVersion":"1","id":"community.admin-browser-test",
      "name":"Admin Browser Test","version":"0.1.0","runtime":"web",
      "entry":"index.html","permissions":[]string{"storage","shared-assets"},
      "sharedDirectories":[]string{"books"},
      "permissionReasons":map[string]string{"shared-assets":"Own book files","admin.audio.record":"Record narrated books","admin.library.read":"Assign indexed audiobooks"},
      "admin":map[string]any{"entry":"admin/index.html",
        "capabilities":[]string{"settings.read","settings.write","files.list","files.read","files.write","files.trash","audio.record","library.read"},
        "directories":[]string{"books"}},
    }
    blob,err:=json.Marshal(manifest)
    if err!=nil{t.Fatal(err)}
    var buf bytes.Buffer
    writer:=zip.NewWriter(&buf)
    for name,body:=range map[string][]byte{
        "manifest.json":blob,
        "index.html":[]byte("<!doctype html><title>Test</title>"),
        "admin/index.html":[]byte("<!doctype html><head></head><title>Admin Page</title>"),
    } {
        f,e:=writer.Create(name)
        if e!=nil{t.Fatal(e)}
        if _,e=f.Write(body);e!=nil{t.Fatal(e)}
    }
    if err=writer.Close();err!=nil{t.Fatal(err)}
    return buf.Bytes()
}

func TestAppManagementPageAuthAndBrowserBridge(t *testing.T) {
    t.Setenv("MUPIBOX_PLUGIN_APPS_DIR",t.TempDir())
    t.Setenv("MUPIBOX_PLUGIN_SHARED_ROOT",t.TempDir())
    db,err:=store.Open(":memory:")
    if err!=nil{t.Fatal(err)}
    defer db.Close()
    settings:=store.NormalizeBoxSettings(store.BoxSettings{
       Language:"de",AdminLanguage:"de",Audio:store.AudioSettings{StartupVolume:30,MaxVolume:60},
       Display:store.DisplaySettings{Brightness:90},Theme:"modern-dark",
       Services:store.ServiceSettings{CommunityApps:&store.CommunityAppsServiceSettings{Enabled:true}},
    })
    if _,err=db.EnsureBoxSettings(settings);err!=nil{t.Fatal(err)}
    local,folderID:=localTestAPI(t)
    nasRoot:=t.TempDir()
    if err:=os.Mkdir(filepath.Join(nasRoot,"NAS Books"),0700);err!=nil{t.Fatal(err)}
    if err:=os.WriteFile(filepath.Join(nasRoot,"NAS Books","01.wav"),nil,0600);err!=nil{t.Fatal(err)}
    lib,err:=library.ScanWithSources(local.Library.Root,[]library.SourceRoot{{ID:"nas-test",Root:nasRoot,Provider:"nas"}})
    if err!=nil{t.Fatal(err)}
    var nasFolderID string
    for _,f:=range lib.Folders{if f.Source=="nas-test"{nasFolderID=f.ID}}
    if nasFolderID==""{t.Fatal("NAS fixture missing")}
    api:= &API{Store:db,Library:lib,Player:local.Player}
    manager:=pluginAppManager()
    packageData:=pluginAdminPagePackage(t)
    manifest,err:=pluginapps.Inspect(packageData)
    if err!=nil{t.Fatal(err)}
    if _,err=manager.Install(packageData,manifest.Permissions);err!=nil{t.Fatal(err)}
    if err=preparePluginSharedDirectories(manager,manifest.ID);err!=nil{t.Fatal(err)}
    handler:=api.Handler()
    req:=func(method,url,body,origin string,cookie *http.Cookie)*httptest.ResponseRecorder {
        request:=httptest.NewRequest(method,url,strings.NewReader(body))
        if method!=http.MethodGet{request.Header.Set("Content-Type","application/json")}
        if origin!=""{request.Header.Set("Origin",origin);request.Header.Set("Sec-Fetch-Site","same-origin")}
        if cookie!=nil{request.AddCookie(cookie)}
        out:=httptest.NewRecorder()
        handler.ServeHTTP(out,request)
        return out
    }
    const id="community.admin-browser-test"
    url:="/plugin-apps/admin?id="+id
    if response:=req("GET",url,"","",nil);response.Code==200{
        t.Fatal("management page accessible without Admin session")
    }
    pw:=req("PUT","/api/admin/password",`{"current_password":"","new_password":"secure-admin123"}`,"",nil)
    if pw.Code!=200{t.Fatalf("password setup: %d %s",pw.Code,pw.Body.String())}
    login:=req("POST","/api/admin/login",`{"password":"secure-admin123"}`,"",nil)
    var cookie *http.Cookie
    for _,v:=range login.Result().Cookies(){if v.Name==adminSessionCookie{cookie=v;break}}
    if cookie==nil{t.Fatalf("missing session cookie: %s",login.Body.String())}
    response:=req("GET",url,"","",cookie)
    if response.Code!=200 || !strings.Contains(response.Body.String(),"sandbox=\"allow-scripts\""){
        t.Fatalf("management iframe: %d %s",response.Code,response.Body.String())
    }
    asset:="/api/admin/plugin-apps/"+id+"/admin-assets/admin/index.html"
    assetResponse:=req("GET",asset,"","",cookie)
    if assetResponse.Code!=200 || !strings.Contains(assetResponse.Header().Get("Content-Security-Policy"),"sandbox allow-scripts"){
        t.Fatalf("isolated child CSP: %d",assetResponse.Code)
    }
    if req("GET",asset,"","",nil).Code==200{t.Fatal("app asset readable without Admin session")}
    if req("GET","/api/plugin-apps/assets/"+id+"/admin/index.html","","",cookie).Code==200{t.Fatal("admin HTML leaked through player route")}
    // Native scenes use the same authenticated browser management path.
    const nativeID="community.native-admin-test"
    var native bytes.Buffer
    nativeZip:=zip.NewWriter(&native)
    for name,body:=range map[string]string{
        "manifest.json":`{"apiVersion":"1","id":"community.native-admin-test","name":"Native Admin","version":"1.0.0","runtime":"qtquick-scene","entry":"scene.json","permissions":["storage"],"permissionReasons":{"admin.library.read":"Assign indexed audiobooks"},"admin":{"entry":"admin/index.html","capabilities":["settings.read","settings.write","library.read"]}}`,
        "scene.json":`{"sceneVersion":1,"background":"#102539","elements":[{"type":"button","x":30,"y":30,"width":150,"height":70,"text":"Collect","action":"increment"}]}`,
        "admin/index.html":"<!doctype html><head></head><script src='settings.js'></script>",
        "admin/settings.js":`(async()=>{const sdk=MuPiBoxAdminSDK;if(typeof sdk.library.play!=="undefined")throw Error("Admin playback exposed");try{await sdk.library.tracks("../invalid");throw Error("invalid library ID accepted")}catch(e){if(e.status!==400)throw e}const {folders}=await sdk.library.folders("books",0,50);const folder=folders.find(f=>f.provider==="local-library");const {tracks}=await sdk.library.tracks(folder.id,0,50);const t=tracks[0];if(!t.track_id||!t.revision)throw Error("Missing indexed reference");const r=await sdk.settings.get();await sdk.settings.set({difficulty:7,reference:{folder_id:folder.id,index:t.index,track_id:t.track_id,revision:t.revision,title:t.title}},{expectedRevision:r.revision})})().catch(e=>console.error(e));`,
    } {
        f,e:=nativeZip.Create(name);if e!=nil{t.Fatal(e)}
        if _,e=f.Write([]byte(body));e!=nil{t.Fatal(e)}
    }
    if err:=nativeZip.Close();err!=nil{t.Fatal(err)}
    if _,err:=manager.Install(native.Bytes(),[]string{"storage"});err!=nil{t.Fatal(err)}
    nativePage:="/plugin-apps/admin?id="+nativeID
    nativeAssets:="/api/admin/plugin-apps/"+nativeID+"/admin-assets/admin/"
    nativeActions:="/api/admin/plugin-apps/"+nativeID+"/admin-actions"
    if response:=req("GET",nativePage,"","",cookie);response.Code!=200 || !strings.Contains(response.Body.String(),"sandbox=\"allow-scripts\""){t.Fatalf("native admin page: %d",response.Code)}
    pageResponse:=req("GET",nativePage,"","",cookie)
    lease:=regexp.MustCompile(`data-asset-lease="([a-f0-9]{64})"`).FindStringSubmatch(pageResponse.Body.String())
    if len(lease)!=2{t.Fatal("missing read-only asset lease")}
    leasedAssets:="/plugin-apps/admin/assets/"+nativeID+"/"+lease[1]+"/admin/"
    for _,asset:=range []string{"index.html","settings.js"} {
        if r:=req("GET",leasedAssets+asset,"","",nil);r.Code!=200{t.Fatalf("sandboxed cookie-less asset: %d %s",r.Code,r.Body.String())}
        if r:=req("GET","/plugin-apps/admin/assets/"+id+"/"+lease[1]+"/admin/index.html","","",nil);r.Code==200{t.Fatal("lease crossed app boundary")}
        if r:=req("GET",strings.Replace(leasedAssets,lease[1],strings.Repeat("0",64),1)+asset,"","",nil);r.Code==200{t.Fatal("invalid lease accepted")}
    }
    for _,asset:=range []string{"index.html","settings.js"} {
        if r:=req("GET",nativeAssets+asset,"","",cookie);r.Code!=200{t.Fatalf("native admin asset: %d %s",r.Code,r.Body.String())}
        if r:=req("GET",nativeAssets+asset,"","",nil);r.Code==200{t.Fatal("anonymous admin asset")}
        if r:=req("GET","/api/plugin-apps/assets/"+nativeID+"/admin/"+asset,"","",cookie);r.Code==200{t.Fatal("native admin asset leaked")}
    }
    nativeRead:=req("POST",nativeActions,`{"method":"settings.read","payload":{}}`,"http://example.com",cookie)
    var initial struct{Revision string `json:"revision"`}
    if nativeRead.Code!=200 || json.Unmarshal(nativeRead.Body.Bytes(),&initial)!=nil{t.Fatalf("native settings read: %d %s",nativeRead.Code,nativeRead.Body.String())}
    nativeWrite,_:=json.Marshal(map[string]any{"method":"settings.write","payload":map[string]any{"value":map[string]any{"difficulty":2},"expectedRevision":initial.Revision}})
    if r:=req("POST",nativeActions,string(nativeWrite),"http://example.com",cookie);r.Code!=200{t.Fatalf("native settings write: %d %s",r.Code,r.Body.String())}
    if r:=req("POST",nativeActions,string(nativeWrite),"https://evil.invalid",cookie);r.Code!=403{t.Fatal("native cross-origin write allowed")}
    value,_,err:=manager.AppAdminSettingsGet(nativeID)
    if err!=nil || !strings.Contains(string(value),`"difficulty":2`){t.Fatalf("native persisted settings: %s %v",value,err)}
    if r:=req("POST",nativeActions,`{"method":"library.folders","payload":{}}`,"http://example.com",cookie);r.Code!=403{t.Fatal("native library access defaulted to approved")}
    if r:=req("PUT","/api/admin/plugin-apps/"+nativeID+"/permissions",`{"permission":"admin.library.read","enabled":true}`,"http://example.com",cookie);r.Code!=200{t.Fatalf("native library approval: %d %s",r.Code,r.Body.String())}
    if os.Getenv("MUPIBOX_ADMIN_CHROMIUM_TEST")=="1" {
        chromium,err:=exec.LookPath("chromium")
        if err!=nil{t.Fatal(err)}
        var browserWrite atomic.Int32
        srv:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
            if r.URL.Path=="/__browser-test"{
                http.SetCookie(w,cookie)
                http.Redirect(w,r,nativePage,http.StatusFound);return
            }
            recorder:=httptest.NewRecorder()
            handler.ServeHTTP(recorder,r)
            if r.Method=="POST"&&r.URL.Path==nativeActions&&recorder.Code==200{
                browserWrite.Add(1)
            }
            for key,values:=range recorder.Header(){for _,v:=range values{w.Header().Add(key,v)}}
            w.WriteHeader(recorder.Code)
            _,_=w.Write(recorder.Body.Bytes())
        }))
        defer srv.Close()
        ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second)
        defer cancel()
        profile,err:=os.MkdirTemp("","mupibox-admin-browser-")
        if err!=nil{t.Fatal(err)}
        defer os.RemoveAll(profile)
        command:=exec.CommandContext(ctx,chromium,"--headless","--no-sandbox","--disable-gpu","--disable-background-networking","--no-first-run","--user-data-dir="+profile,"--remote-debugging-port=0",srv.URL+"/__browser-test")
        command.SysProcAttr=&syscall.SysProcAttr{Setpgid:true}
        if err:=command.Start();err!=nil{t.Fatal(err)}
        defer func(){_ = syscall.Kill(-command.Process.Pid,syscall.SIGKILL);cancel();_ = command.Wait()}()
        deadline:=time.Now().Add(12*time.Second)
        for time.Now().Before(deadline){
            value,_,err=manager.AppAdminSettingsGet(nativeID)
            if err==nil && strings.Contains(string(value),`"difficulty":7`) && browserWrite.Load()>=4 && strings.Contains(string(value),folderID){break}
            time.Sleep(100*time.Millisecond)
        }
        if err!=nil||!strings.Contains(string(value),`"difficulty":7`)||(browserWrite.Load()<4 || !strings.Contains(string(value),folderID)){t.Fatalf("real sandboxed browser library/settings round trip failed: %s %v, bridge calls=%d",value,err,browserWrite.Load())}
    }
    if err:=manager.SetEnabled(nativeID,false);err!=nil{t.Fatal(err)}
    if r:=req("GET",nativePage,"","",cookie);r.Code==200{t.Fatal("disabled native admin page allowed")}
    if r:=req("GET",leasedAssets+"settings.js","","",nil);r.Code==200{t.Fatal("disabled app lease remained valid")}

    endpoint:="/api/admin/plugin-apps/"+id+"/admin-actions"
    folders:=`{"method":"library.folders","payload":{"query":"books","limit":1}}`
    tracks:=`{"method":"library.tracks","payload":{"folder_id":"`+folderID+`","limit":1}}`
    if r:=req("POST",endpoint,`{"method":"app.status","payload":{}}`,"http://example.com",cookie);r.Code!=200||!strings.Contains(r.Body.String(),`"running":false`){t.Fatalf("admin app status: %d %s",r.Code,r.Body.String())}
    if r:=req("POST",endpoint,folders,"http://example.com",cookie);r.Code!=403{t.Fatalf("library grant default: %d",r.Code)}
    libraryGrantURL:="/api/admin/plugin-apps/"+id+"/permissions"
    if r:=req("PUT",libraryGrantURL,`{"permission":"admin.library.read","enabled":true}`,"http://example.com",cookie);r.Code!=200{t.Fatalf("library grant: %d %s",r.Code,r.Body.String())}
    nasTracks:=`{"method":"library.tracks","payload":{"folder_id":"`+nasFolderID+`","limit":1}}`
    for _,action:=range []string{folders,tracks,nasTracks}{
        if r:=req("POST",endpoint,action,"http://example.com",cookie);r.Code!=200 || (strings.Contains(r.Body.String(),local.Library.Root)||strings.Contains(r.Body.String(),nasRoot)){t.Fatalf("library result: %d %s",r.Code,r.Body.String())}
        if r:=req("POST",endpoint,action,"https://evil.invalid",cookie);r.Code!=403{t.Fatal("cross-origin library access")}
        if r:=req("POST",endpoint,action,"http://example.com",nil);r.Code==200{t.Fatal("unauthenticated library access")}
    }
    for _,action:=range []string{`{"method":"library.play","payload":{"folder_id":"`+folderID+`","index":0}}`,`{"method":"library.read","payload":{}}`}{
        if r:=req("POST",endpoint,action,"http://example.com",cookie);r.Code!=403{t.Fatalf("unexpected admin method: %d",r.Code)}
    }
    for _,action:=range []string{`{"method":"library.tracks","payload":{"folder_id":"../../etc/passwd"}}`,`{"method":"library.folders","payload":{"limit":101}}`,`{"method":"library.folders","payload":{"path":"/etc"}}`}{
        if r:=req("POST",endpoint,action,"http://example.com",cookie);r.Code!=400{t.Fatalf("unsafe library request: %d",r.Code)}
    }
    // Persist an actual returned opaque selection through existing app-owned settings.
    selected:=req("POST",endpoint,tracks,"http://example.com",cookie)
    var selectedPage struct{Tracks []struct{Index int; Title string; TrackID string `json:"track_id"`; Revision string}}
    if err:=json.Unmarshal(selected.Body.Bytes(),&selectedPage);err!=nil || len(selectedPage.Tracks)!=1 || selectedPage.Tracks[0].TrackID=="" || selectedPage.Tracks[0].Revision==""{t.Fatalf("selection: %s %v",selected.Body.String(),err)}
    choice:=selectedPage.Tracks[0]
    getSettings:=req("POST",endpoint,`{"method":"settings.read","payload":{}}`,"http://example.com",cookie)
    var current struct{Revision string}
    if err:=json.Unmarshal(getSettings.Body.Bytes(),&current);err!=nil{t.Fatal(err)}
    ref:=map[string]any{"folder_id":folderID,"index":choice.Index,"track_id":choice.TrackID,"revision":choice.Revision,"title":choice.Title}
    saveRef,err:=json.Marshal(map[string]any{"method":"settings.write","payload":map[string]any{"value":map[string]any{"bookPage":ref,"adventDoor":ref},"expectedRevision":current.Revision}})
    if err!=nil{t.Fatal(err)}
    if r:=req("POST",endpoint,string(saveRef),"http://example.com",cookie);r.Code!=200{t.Fatalf("persist library choice: %d %s",r.Code,r.Body.String())}
    if r:=req("GET",url,"","",cookie);r.Code!=200{t.Fatal("reopen admin failed")}
    if r:=req("POST",endpoint,`{"method":"settings.read","payload":{}}`,"http://example.com",cookie);r.Code!=200 || !strings.Contains(r.Body.String(),choice.TrackID) || !strings.Contains(r.Body.String(),"adventDoor"){t.Fatal("stored reference not restored")}
    blocked,_,err:=db.LoadBoxSettings()
    if err!=nil{t.Fatal(err)}
    blocked.ParentalControl.Enabled=true
    blocked.ParentalControl.BlockedProviders=[]string{"local-library"}
    if err=db.SaveBoxSettings(blocked);err!=nil{t.Fatal(err)}
    if r:=req("POST",endpoint,folders,"http://example.com",cookie);r.Code!=200 || strings.Contains(r.Body.String(),folderID){t.Fatal("blocked provider leaked")}
    if r:=req("POST",endpoint,tracks,"http://example.com",cookie);r.Code!=404{t.Fatal("blocked folder tracks leaked")}
    blocked.ParentalControl.BlockedProviders=[]string{"nas-library"}
    if err=db.SaveBoxSettings(blocked);err!=nil{t.Fatal(err)}
    if r:=req("POST",endpoint,nasTracks,"http://example.com",cookie);r.Code!=404{t.Fatal("blocked NAS tracks leaked")}
    if r:=req("POST",endpoint,tracks,"http://example.com",cookie);r.Code!=200{t.Fatal("NAS restriction incorrectly blocked local media")}
    if err=db.SaveBoxSettings(settings);err!=nil{t.Fatal(err)}
    if r:=req("PUT",libraryGrantURL,`{"permission":"admin.library.read","enabled":false}`,"http://example.com",cookie);r.Code!=200{t.Fatal("library revoke failed")}
    if r:=req("POST",endpoint,tracks,"http://example.com",cookie);r.Code!=403{t.Fatal("revoked library grant still works")}
    recordCheck:=`{"method":"audio.record","payload":{"action":"check","path":"books/test.ogg"}}`
    if r:=req("POST",endpoint,recordCheck,"http://example.com",cookie);r.Code!=403{t.Fatalf("recording allowed by default: %d",r.Code)}
    grantURL:="/api/admin/plugin-apps/"+id+"/permissions"
    if r:=req("PUT",grantURL,`{"permission":"admin.audio.record","enabled":true}`,"http://example.com",cookie);r.Code!=200{t.Fatalf("grant: %d %s",r.Code,r.Body.String())}
    if r:=req("POST",endpoint,recordCheck,"http://example.com",cookie);r.Code!=200{t.Fatalf("recording denied: %d %s",r.Code,r.Body.String())}
    if r:=req("POST",endpoint,`{"method":"audio.record","payload":{"action":"check","path":"../outside.ogg"}}`,"http://example.com",cookie);r.Code!=403{t.Fatal("recording escaped app root")}
    if r:=req("POST",endpoint,`{"method":"audio.record","payload":{"action":"local.start","path":"books/test.ogg","device":"arbitrary-command"}}`,"http://example.com",cookie);r.Code!=400{t.Fatal("arbitrary capture device accepted")}
    if r:=req("POST",endpoint,`{"method":"audio.record","payload":{"action":"save","path":"books/test.ogg","data":"T2dnUwECAwQ="}}`,"http://example.com",cookie);r.Code!=200{t.Fatalf("scoped audio save: %d %s",r.Code,r.Body.String())}
    if r:=req("POST",endpoint,`{"method":"audio.record","payload":{"action":"save","path":"books/test.ogg","data":"T2dnUwECAwQ="}}`,"http://example.com",cookie);r.Code!=409{t.Fatal("unconfirmed recording overwrite")}
    if r:=req("PUT",grantURL,`{"permission":"admin.audio.record","enabled":false}`,"http://example.com",cookie);r.Code!=200{t.Fatal("record grant could not be revoked")}
    if r:=req("POST",endpoint,recordCheck,"http://example.com",cookie);r.Code!=403{t.Fatal("revoked recording permission still works")}
    action:=`{"method":"files.list","payload":{"path":"books"}}`
    if req("POST",endpoint,action,"",cookie).Code!=403 {t.Fatal("missing origin accepted")}
    if req("POST",endpoint,action,"https://evil.invalid",cookie).Code!=403 {
        t.Fatal("cross-site origin accepted")
    }
    if req("POST",endpoint,action,"http://example.com",nil).Code==200 {
        t.Fatal("unauthenticated file listing")
    }
    list:=req("POST",endpoint,action,"http://example.com",cookie)
    if list.Code!=200 {t.Fatalf("valid list: %d %s",list.Code,list.Body.String())}
    // Full Admin SDK file round-trip, not just a mocked UI button.
    mediaData:=[]byte(`{"title":"Beispiel"}`)
    writePayload,err:=json.Marshal(map[string]any{
        "method":"files.write","payload":map[string]any{
            "path":"books/testbuch/book.json","data":base64.StdEncoding.EncodeToString(mediaData),
        },
    })
    if err!=nil{t.Fatal(err)}
    disabledAdminWrite:=req("PUT","/api/admin/plugin-apps/"+id+"/permissions",
        `{"permission":"admin.files.write","enabled":false}`,
        "http://example.com",cookie)
    if disabledAdminWrite.Code!=200{
        t.Fatalf("cannot revoke Admin-only file write: %d %s",disabledAdminWrite.Code,disabledAdminWrite.Body.String())
    }
    denied:=req("POST",endpoint,string(writePayload),"http://example.com",cookie)
    if denied.Code!=403{
        t.Fatalf("revoked Admin write was still allowed: %d %s",denied.Code,denied.Body.String())
    }
    reenable:=req("PUT","/api/admin/plugin-apps/"+id+"/permissions",
        `{"permission":"admin.files.write","enabled":true}`,
        "http://example.com",cookie)
    if reenable.Code!=200{
        t.Fatalf("cannot re-enable Admin-only file write: %d %s",reenable.Code,reenable.Body.String())
    }
    written:=req("POST",endpoint,string(writePayload),"http://example.com",cookie)
    if written.Code!=200{t.Fatalf("admin write failed: %d %s",written.Code,written.Body.String())}
    if again:=req("POST",endpoint,string(writePayload),"http://example.com",cookie);again.Code!=409{
        t.Fatalf("duplicate without revision was not rejected: %d %s",again.Code,again.Body.String())
    }
    fetched:=req("POST",endpoint,
        `{"method":"files.read","payload":{"path":"books/testbuch/book.json"}}`,
        "http://example.com",cookie)
    if fetched.Code!=200{t.Fatalf("Admin file read failed: %d %s",fetched.Code,fetched.Body.String())}
    var fileResult struct{Data string `json:"data"`;Revision string `json:"revision"`}
    if err=json.Unmarshal(fetched.Body.Bytes(),&fileResult);err!=nil{t.Fatal(err)}
    decoded,err:=base64.StdEncoding.DecodeString(fileResult.Data)
    if err!=nil || string(decoded)!=string(mediaData) || len(fileResult.Revision)!=64{
        t.Fatalf("invalid readback: %s %s %v",decoded,fileResult.Revision,err)
    }
    trashPayload,err:=json.Marshal(map[string]any{
        "method":"files.trash","payload":map[string]any{
            "path":"books/testbuch","confirmName":"testbuch",
        },
    })
    if err!=nil{t.Fatal(err)}
    deleted:=req("POST",endpoint,string(trashPayload),"http://example.com",cookie)
    if deleted.Code!=200{t.Fatalf("Admin book trash failed: %d %s",deleted.Code,deleted.Body.String())}
    if after:=req("POST",endpoint,
        `{"method":"files.read","payload":{"path":"books/testbuch/book.json"}}`,
        "http://example.com",cookie);after.Code==200{
        t.Fatal("trashed file still readable")
    }
    protectedRoot:=req("POST",endpoint,
      `{"method":"files.trash","payload":{"path":"books","confirmName":"books"}}`,
      "http://example.com",cookie)
    if protectedRoot.Code!=403{
        t.Fatalf("declared directory was trashable: %d %s",protectedRoot.Code,protectedRoot.Body.String())
    }
    forbidden:=req("POST",endpoint,`{"method":"files.list","payload":{"path":"../"}}`,"http://example.com",cookie)
    if forbidden.Code==200{t.Fatal("path traversal accepted")}
    controls:=req("GET","/api/admin/plugin-apps/"+id+"/permissions","","",cookie)
    if controls.Code!=200{t.Fatalf("permission controls: %d",controls.Code)}
    deny:=req("PUT","/api/admin/plugin-apps/"+id+"/permissions",
      `{"permission":"shared-assets","enabled":false}`,"http://example.com",cookie)
    if deny.Code!=200{t.Fatalf("deny: %d %s",deny.Code,deny.Body.String())}
    bridge:=req("POST","/api/admin/plugin-apps/"+id+"/bridge",
      `{"method":"host.capabilities","payload":{}}`,"http://example.com",cookie)
    if bridge.Code!=200 || strings.Contains(bridge.Body.String(),`"method":"shared.list","granted":true`) {
        t.Fatalf("revoked capability still advertised: %d %s",bridge.Code,bridge.Body.String())
    }
    // The management file cap is separately declared and Admin-only; it is
    // not the child-facing shared-assets capability. Its scope remains books/.
    page:=req("GET",url,"","",cookie)
    webLease:=regexp.MustCompile(`data-asset-lease="([a-f0-9]{64})"`).FindStringSubmatch(page.Body.String())
    if len(webLease)!=2{t.Fatal("missing web management lease")}
    webAsset:="/plugin-apps/admin/assets/"+id+"/"+webLease[1]+"/admin/index.html"
    if r:=req("GET",webAsset,"","",nil);r.Code!=200{t.Fatal("web asset lease denied")}
    if r:=req("POST","/api/admin/logout","","http://example.com",cookie);r.Code!=200{t.Fatalf("logout: %d",r.Code)}
    if r:=req("GET",webAsset,"","",nil);r.Code==200{t.Fatal("lease remained valid after logout")}
    _=os.ErrPermission
}
