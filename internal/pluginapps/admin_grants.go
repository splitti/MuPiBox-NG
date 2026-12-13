package pluginapps

import (
    "encoding/json"
    "errors"
    "os"
    "path/filepath"
)

// Permission grants are owner-owned policy, separate from the developer's
// requested permissions. A denied permission can never be re-enabled by
// application JavaScript. Updates preserve revocations.
// Both ordinary SDK permissions and Admin-only management actions can be
// independently revoked. Prefix Admin capabilities so they cannot be
// mistaken for a child-application permission.
func requestedAppGrants(app App) []string {
    requested:=append([]string{},app.Permissions...)
    if app.Admin!=nil {
        for _,cap:=range app.Admin.Capabilities {
            requested=append(requested,"admin."+cap)
        }
    }
    return requested
}

func (m *Manager) appPermissionFile(id string) string {
    return filepath.Join(m.dataDir(),id,".admin","permission-grants.json")
}

func (m *Manager) readAppGrants(id string, requested []string)(map[string]bool,error) {
    enabled:=make(map[string]bool,len(requested))
    for _,name:=range requested{enabled[name]=name!="admin.audio.record" && name!="admin.library.read"}
    raw,err:=os.ReadFile(m.appPermissionFile(id))
    if errors.Is(err,os.ErrNotExist){return enabled,nil}
    if err!=nil{return nil,err}
    if len(raw)>4096{return nil,os.ErrPermission}
    var denied struct {
        Revoked []string `json:"revoked"`
        ApprovedRecording bool `json:"approvedRecording,omitempty"`
        ApprovedLibrary bool `json:"approvedLibrary,omitempty"`
    }
    if json.Unmarshal(raw,&denied)!=nil{return nil,os.ErrPermission}
    if _,ok:=enabled["admin.audio.record"];ok {enabled["admin.audio.record"]=denied.ApprovedRecording}
    if _,ok:=enabled["admin.library.read"];ok {enabled["admin.library.read"]=denied.ApprovedLibrary}
    for _,name:=range denied.Revoked {
        // A previously revoked capability may disappear from an updated
        // manifest. Never resurrect it, and never block unrelated valid
        // permissions solely because the old name is no longer requested.
        if _,exists:=enabled[name];exists { enabled[name]=false }
    }
    return enabled,nil
}

func (m *Manager) AppPermissionGrantsGet(id string)(map[string]bool,error){
    if !CheckID(id){return nil,os.ErrPermission}
    app,err:=m.Lookup(id)
    if err!=nil{return nil,err}
    // Revoked/approved grants are owner policy, independent of running
    // state; the Admin can review them while an app is disabled.
    return m.readAppGrants(id,requestedAppGrants(app))
}

func (m *Manager) EffectivePermissions(id string) ([]string,error){
    app,err:=m.Lookup(id)
    if err!=nil{return nil,err}
    // Runtime permissions MUST fail closed for disabled apps, regardless
    // of owner-selected grant settings.
    if !app.Enabled{return nil,os.ErrPermission}
    grants,err:=m.readAppGrants(id,requestedAppGrants(app))
    if err!=nil{return nil,err}
    result:=make([]string,0,len(app.Permissions))
    for _,p:=range app.Permissions{if grants[p]{result=append(result,p)}}
    return result,nil
}

func (m *Manager) EffectiveAdminCapabilityGranted(id, cap string) (bool,error) {
    app,err:=m.Lookup(id)
    if err!=nil{return false,err}
    if !app.Enabled || app.Admin==nil { return false,os.ErrPermission }
    declared:=false
    for _,requested:=range app.Admin.Capabilities {
        if requested==cap { declared=true;break }
    }
    if !declared { return false,os.ErrPermission }
    grants,err:=m.readAppGrants(id,requestedAppGrants(app))
    if err!=nil{return false,err}
    return grants["admin."+cap],nil
}

func (m *Manager) AppPermissionGrantsSet(id,permission string,enabled bool)(map[string]bool,error){
    if !CheckID(id){return nil,os.ErrPermission}
    m.mu.Lock()
    defer m.mu.Unlock()
    app,err:=m.Lookup(id)
    if err!=nil{return nil,err}
    // The owner may change grants without activating the app. Launch and
    // guest access still require app.Enabled in EffectivePermissions.
    grants,err:=m.readAppGrants(id,requestedAppGrants(app))
    if err!=nil{return nil,err}
    if _,ok:=grants[permission];!ok{return nil,os.ErrPermission}
    grants[permission]=enabled
    revoked:=[]string{}
    for _,p:=range requestedAppGrants(app){if !grants[p]{revoked=append(revoked,p)}}
    value,err:=json.Marshal(struct{Revoked []string `json:"revoked"`; ApprovedRecording bool `json:"approvedRecording,omitempty"`; ApprovedLibrary bool `json:"approvedLibrary,omitempty"`}{revoked,grants["admin.audio.record"],grants["admin.library.read"]})
    if err!=nil{return nil,err}
    dir:=filepath.Dir(m.appPermissionFile(id))
    if err=os.MkdirAll(dir,0700);err!=nil{return nil,err}
    tmp,err:=os.CreateTemp(dir,".permissions-")
    if err!=nil{return nil,err}
    defer os.Remove(tmp.Name())
    if err=tmp.Chmod(0600);err!=nil{tmp.Close();return nil,err}
    if _,err=tmp.Write(value);err!=nil{tmp.Close();return nil,err}
    if err=tmp.Sync();err!=nil{tmp.Close();return nil,err}
    if err=tmp.Close();err!=nil{return nil,err}
    if err=os.Rename(tmp.Name(),m.appPermissionFile(id));err!=nil{return nil,err}
    if d,e:=os.Open(dir);e==nil{_ = d.Sync();_ = d.Close()}
    return grants,nil
}
