package pluginapps

import "testing"

func TestAppPermissionGrantsPersistAndRejectUnknown(t *testing.T) {
    app:=validSample()
    app.Permissions=[]string{"storage","audio"}
    m:= &Manager{Root:t.TempDir()}
    archive:=sampleArchive(t,app,nil)
    if _,err:=m.Install(archive,app.Permissions);err!=nil{t.Fatal(err)}
    initial,err:=m.AppPermissionGrantsGet(app.ID)
    if err!=nil || !initial["audio"] || !initial["storage"] {
        t.Fatalf("initial permissions: %#v %v",initial,err)
    }
    grants,err:=m.AppPermissionGrantsSet(app.ID,"audio",false)
    if err!=nil || grants["audio"]{t.Fatalf("revoke: %#v %v",grants,err)}
    effective,err:=m.EffectivePermissions(app.ID)
    if err!=nil || len(effective)!=1 || effective[0]!="storage"{
        t.Fatalf("effective permissions: %v %v",effective,err)
    }
    if _,err:=m.AppPermissionGrantsSet(app.ID,"root",true);err==nil{t.Fatal("undeclared permission granted")}
    // Existing owner-controlled decision is not overwritten by app updates.
    if _,err:=m.Install(archive,app.Permissions);err!=nil{t.Fatal(err)}
    after,err:=m.AppPermissionGrantsGet(app.ID)
    if err!=nil || after["audio"]{t.Fatalf("update regranted audio: %#v %v",after,err)}
    if _,err:=m.AppPermissionGrantsSet(app.ID,"audio",true);err!=nil{t.Fatal(err)}
    after,err=m.AppPermissionGrantsGet(app.ID)
    if err!=nil || !after["audio"]{t.Fatalf("regrant failed: %#v %v",after,err)}
    if err=m.SetEnabled(app.ID,false);err!=nil{t.Fatal(err)}
    if _,err=m.EffectivePermissions(app.ID);err==nil{
        t.Fatal("disabled app has effective permissions")
    }
    if _,err=m.AppPermissionGrantsSet(app.ID,"audio",false);err!=nil{
        t.Fatalf("owner cannot revoke a disabled app permission: %v",err)
    }
    if err=m.SetEnabled(app.ID,true);err!=nil{t.Fatal(err)}
    final,err:=m.AppPermissionGrantsGet(app.ID)
    if err!=nil || final["audio"]{
        t.Fatalf("revoked permission resurrected after re-enabling: %#v %v",final,err)
    }
}


func TestAdminOnlyCapabilityCanBeRevokedIndependently(t *testing.T) {
    app:=validSample()
    app.Permissions=[]string{"storage","shared-assets"}
    app.SharedDirectories=[]string{"books"}
    app.Admin=&AdminSurface{Entry:"admin/index.html",
        Capabilities:[]string{"settings.read","files.list","files.write"},
        Directories:[]string{"books"}}
    // sampleArchive includes app's declared Admin page as an extra asset.
    m:= &Manager{Root:t.TempDir()}
    archive:=sampleArchive(t,app,map[string]string{
        "admin/index.html":"<!doctype html><title>Manage</title>",
    })
    if _,err:=m.Install(archive,app.Permissions);err!=nil{t.Fatal(err)}
    initial,err:=m.AppPermissionGrantsGet(app.ID)
    if err!=nil || !initial["admin.files.write"]{t.Fatalf("missing admin grant: %#v %v",initial,err)}
    if _,err:=m.AppPermissionGrantsSet(app.ID,"admin.files.write",false);err!=nil{t.Fatal(err)}
    granted,err:=m.EffectiveAdminCapabilityGranted(app.ID,"files.write")
    if err!=nil || granted {t.Fatalf("admin write was not revoked: %v %v",granted,err)}
    effective,err:=m.EffectivePermissions(app.ID)
    if err!=nil || len(effective)!=2 {t.Fatalf("ordinary permissions changed: %v %v",effective,err)}
    if _,err:=m.AppPermissionGrantsSet(app.ID,"audio",true);err==nil {
        t.Fatal("undeclared child permission allowed")
    }
    if _,err:=m.AppPermissionGrantsSet(app.ID,"admin.files.delete",true);err==nil {
        t.Fatal("undeclared admin capability allowed")
    }
    if _,err:=m.AppPermissionGrantsSet(app.ID,"shared-assets",false);err!=nil{t.Fatal(err)}
    grants,err:=m.AppPermissionGrantsGet(app.ID)
    if err!=nil || grants["admin.files.write"] || grants["shared-assets"] {
        t.Fatalf("grant state lost or re-enabled: %#v %v",grants,err)
    }
}
