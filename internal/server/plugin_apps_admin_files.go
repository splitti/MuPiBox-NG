package server

// Admin file operations are explicitly enabled by a reviewed package
// manifest and performed by the authenticated host, never inside a plugin.
// All paths remain beneath the pinned app-specific SMB root.
import (
    "time"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "io/fs"
    "net/http"
    "os"
    "path"
    "strings"
    "sync"
    "unicode/utf8"

    "golang.org/x/sys/unix"
    "mupibox/internal/pluginapps"
)

const (
    maxAdminFileWrite = 8 << 20
    maxAdminAppBytes = 128 << 20
    maxAdminAppFiles = 2000
)
var errAdminConflict=errors.New("file revision conflict")
var errAdminQuota=errors.New("app file quota exceeded")
var pluginAdminFilesMu sync.Mutex

func adminFileHash(data []byte) string {
    hash:=sha256.Sum256(data)
    return hex.EncodeToString(hash[:])
}

func adminFileAllowed(name string, dirs []string) bool {
    if _,err:=cleanPluginSharedPath(name,false);err!=nil{return false}
    ext:=strings.ToLower(path.Ext(name))
    switch ext {
    case ".json",".txt",".jpg",".jpeg",".png",".webp",".gif",".mp3",".ogg",".wav",".webm",".pdf":
    default:return false
    }
    return pluginSharedPathAllowed(name,dirs,false)
}

func adminValidateFileData(name string, data []byte) error {
    if len(data)==0 || len(data)>maxAdminFileWrite {return errors.New("file size must be 1..8 MiB")}
    ext:=strings.ToLower(path.Ext(name))
    valid:=false
    switch ext {
    case ".json":
        valid=json.Valid(data) && len(data)<=256<<10
    case ".txt":
        valid=utf8.Valid(data) && len(data)<=256<<10
    case ".png":
        valid=len(data)>8 && string(data[:8])=="\x89PNG\r\n\x1a\n"
    case ".jpg",".jpeg":
        valid=len(data)>4 && data[0]==0xff && data[1]==0xd8 && data[2]==0xff
    case ".gif":
        valid=len(data)>6 && (string(data[:6])=="GIF89a"||string(data[:6])=="GIF87a")
    case ".webp":
        valid=len(data)>12 && string(data[:4])=="RIFF" && string(data[8:12])=="WEBP"
    case ".mp3":
        valid=len(data)>3 && (string(data[:3])=="ID3"||(data[0]==0xff && data[1]&0xe0==0xe0))
    case ".ogg":
        valid=len(data)>4 && string(data[:4])=="OggS"
    case ".webm":
        valid=len(data)>4 && string(data[:4])=="\x1a\x45\xdf\xa3"
    case ".wav":
        valid=len(data)>12 && string(data[:4])=="RIFF" && string(data[8:12])=="WAVE"
    case ".pdf":
        valid=len(data)>5 && string(data[:5])=="%PDF-"
    }
    if !valid{return errors.New("file content does not match allowed media type")}
    return nil
}

// Counting is bounded to avoid CPU/memory exhaustion from a malicious share.
// os.Root.FS and WalkDir do not follow symbolic links. Trash is counted too.
func adminAppUsage(root *os.Root) (int64,int,error) {
    var bytes int64
    count:=0
    err:=fs.WalkDir(root.FS(),".",func(name string, d fs.DirEntry,err error) error {
        if err!=nil{return err}
        if d.Type()&os.ModeSymlink!=0{return os.ErrPermission}
        if d.IsDir(){return nil}
        info,e:=d.Info()
        if e!=nil{return e}
        if !info.Mode().IsRegular(){return os.ErrPermission}
        bytes+=info.Size()
        count++
        if bytes>maxAdminAppBytes || count>maxAdminAppFiles {return errAdminQuota}
        return nil
    })
    return bytes,count,err
}

func adminFileRead(root *os.Root,name string) ([]byte,string,error) {
    if err:=checkPluginSharedComponents(root,name);err!=nil{return nil,"",err}
    f,err:=root.Open(name)
    if err!=nil{return nil,"",err}
    defer f.Close()
    info,err:=f.Stat()
    if err!=nil{return nil,"",err}
    if !info.Mode().IsRegular() || info.Size()>maxAdminFileWrite{return nil,"",os.ErrPermission}
    data,err:=io.ReadAll(io.LimitReader(f,maxAdminFileWrite+1))
    if err!=nil{return nil,"",err}
    if len(data)>maxAdminFileWrite{return nil,"",os.ErrPermission}
    return data,adminFileHash(data),nil
}

func randomAdminName() string {
    var b [12]byte
    if _,err:=rand.Read(b[:]);err!=nil{return ""}
    return hex.EncodeToString(b[:])
}


// Open a directory beneath an already pinned os.Root using *relative*
// openat descriptors. Go.mod targets Go 1.24 (os.Root.MkdirAll/Rename/Link
// arrived only in 1.25), so use Linux dirfd operations with O_NOFOLLOW.
func adminOpenDir(root *os.Root, directory string, create bool) (*os.File,error) {
    current,err:=root.Open(".")
    if err!=nil{return nil,err}
    if directory=="."{return current,nil}
    if directory!=".admin-trash" {
        if _,err=cleanPluginSharedPath(directory,false);err!=nil{
            current.Close()
            return nil,err
        }
    }
    for _,part:=range strings.Split(directory,"/"){
        if create{
            err=unix.Mkdirat(int(current.Fd()),part,0770)
            if err!=nil && !errors.Is(err,unix.EEXIST){current.Close();return nil,err}
        }
        fd,e:=unix.Openat(int(current.Fd()),part,
            unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC,0)
        current.Close()
        if e!=nil{return nil,e}
        current=os.NewFile(uintptr(fd),"mupi-admin-directory")
    }
    return current,nil
}

func adminWriteAtomic(root *os.Root, parent, base string, contents []byte, exists bool) error {
    directory,err:=adminOpenDir(root,parent,true)
    if err!=nil{return err}
    defer directory.Close()
    temp:=".mupi-upload-"+randomAdminName()
    if temp==".mupi-upload-"{return errors.New("random generator unavailable")}
    fd,err:=unix.Openat(int(directory.Fd()),temp,
        unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC,0600)
    if err!=nil{return err}
    defer unix.Unlinkat(int(directory.Fd()),temp,0)
    file:=os.NewFile(uintptr(fd),"mupi-admin-temp")
    if _,err=file.Write(contents);err!=nil{file.Close();return err}
    if err=file.Sync();err!=nil{file.Close();return err}
    if err=file.Close();err!=nil{return err}
    // Each operation is relative to the already-open directory, not
    // a replaceable absolute or user-controlled filesystem path.
    if exists {
        err=unix.Renameat(int(directory.Fd()),temp,int(directory.Fd()),base)
    } else {
        // Hard-link creates atomically and fails EEXIST rather than
        // overwriting a file another process created in the meantime.
        err=unix.Linkat(int(directory.Fd()),temp,int(directory.Fd()),base,0)
        if errors.Is(err,unix.EEXIST){return errAdminConflict}
    }
    if err!=nil{return err}
    if err=unix.Fsync(int(directory.Fd()));err!=nil{return err}
    return nil
}

func adminFileWrite(root *os.Root,name string,contents []byte,expected string) (string,error) {
    if _,err:=cleanPluginSharedPath(name,false);err!=nil{return "",err}
    if err:=adminValidateFileData(name,contents);err!=nil{return "",err}
    if expected!="" && (len(expected)!=64 || !allAdminHex(expected)){
        return "",errors.New("invalid revision")
    }
    pluginAdminFilesMu.Lock()
    defer pluginAdminFilesMu.Unlock()
    parent:=path.Dir(name)
    parentFD,err:=adminOpenDir(root,parent,true)
    if err!=nil{return "",err}
    parentFD.Close()
    previous,revision,err:=adminFileRead(root,name)
    exists:=err==nil
    if err!=nil && !errors.Is(err,os.ErrNotExist){return "",err}
    if (exists && revision!=expected) || (!exists && expected!=""){
        return "",errAdminConflict
    }
    size,files,err:=adminAppUsage(root)
    if err!=nil{return "",err}
    oldSize:=0
    if exists{oldSize=len(previous)}
    if size-int64(oldSize)+int64(len(contents))>maxAdminAppBytes ||
        files+boolToInt(!exists)>maxAdminAppFiles {
        return "",errAdminQuota
    }
    // Recheck immediately before replacement to detect cooperative
    // concurrency and most external SMB edits. Fully race-free external
    // updates require a separate cross-process transactional protocol.
    _,latest,readErr:=adminFileRead(root,name)
    if exists {
        if readErr!=nil || latest!=expected { return "",errAdminConflict }
    } else if readErr==nil {
        return "",errAdminConflict
    } else if !errors.Is(readErr,os.ErrNotExist) {
        return "",readErr
    }
    if err=adminWriteAtomic(root,parent,path.Base(name),contents,exists);err!=nil{
        return "",err
    }
    return adminFileHash(contents),nil
}
func boolToInt(b bool) int {if b{return 1};return 0}
func allAdminHex(s string) bool {
    for _,c:=range s {if !strings.ContainsRune("0123456789abcdef",c){return false}}
    return true
}

func adminFileTrash(root *os.Root,name,revision,confirm string)(string,error) {
    if _,err:=cleanPluginSharedPath(name,false);err!=nil{return "",err}
    pluginAdminFilesMu.Lock()
    defer pluginAdminFilesMu.Unlock()
    if confirm!=path.Base(name){return "",errors.New("confirmation name mismatch")}
    if err:=checkPluginSharedComponents(root,name);err!=nil{return "",err}
    info,err:=root.Lstat(name)
    if err!=nil{return "",err}
    if info.Mode()&os.ModeSymlink!=0{return "",os.ErrPermission}
    if info.Mode().IsRegular() {
        _,existing,e:=adminFileRead(root,name)
        if e!=nil{return "",e}
        if existing!=revision{return "",errAdminConflict}
    }else if !info.IsDir(){return "",os.ErrPermission}
    parent,err:=adminOpenDir(root,path.Dir(name),false)
    if err!=nil{return "",err}
    defer parent.Close()
    trash,err:=adminOpenDir(root,".admin-trash",true)
    if err!=nil{return "",err}
    defer trash.Close()
    token:=randomAdminName()
    if token==""{return "",errors.New("random generator unavailable")}
    destination:=token+"-"+path.Base(name)
    // RENAME_NOREPLACE avoids clobbering an existing trash entry even
    // after an extremely unlikely random-name collision.
    if err=unix.Renameat2(int(parent.Fd()),path.Base(name),
        int(trash.Fd()),destination,unix.RENAME_NOREPLACE);err!=nil{return "",err}
    if err=unix.Fsync(int(parent.Fd()));err!=nil{return "",err}
    if err=unix.Fsync(int(trash.Fd()));err!=nil{return "",err}
    return token,nil
}

type adminBridgeInput struct {
    Method string          `json:"method"`
    Payload json.RawMessage `json:"payload"`
}
type adminFilesPayload struct {
    Path string `json:"path"`
    Data string `json:"data,omitempty"`
    ExpectedRevision string `json:"expectedRevision,omitempty"`
    ConfirmName string `json:"confirmName,omitempty"`
}
func adminBridgeProblem(w http.ResponseWriter,err error) {
    status:=http.StatusBadRequest
    switch {
    case errors.Is(err,errAdminConflict):status=http.StatusConflict
    case errors.Is(err,errAdminQuota):status=http.StatusRequestEntityTooLarge
    case errors.Is(err,os.ErrNotExist):status=http.StatusNotFound
    case errors.Is(err,os.ErrPermission):status=http.StatusForbidden
    }
    // Do not expose host paths or internal server details.
    if errors.Is(err,os.ErrPermission){err=errors.New("file access denied")}
    problem(w,status,err)
}
func (a *API) handlePluginAdminBridge(w http.ResponseWriter,r *http.Request,manager *pluginapps.Manager,id string) {
    if !a.requireAdminProtected(w,r) {return}
    if !a.adminAuthenticated(r) || !a.communityAppsEnabled(){
        problem(w,403,errors.New("authenticated NG Admin required"));return
    }
    if !sameOriginBrowserTerminal(r) {
        problem(w,403,errors.New("same-origin Admin request required"));return
    }
    app,err:=manager.Lookup(id)
    if err!=nil || !app.Enabled || app.Admin==nil {
        problem(w,403,errors.New("app management not enabled"));return
    }
    w.Header().Set("Cache-Control","no-store")
    r.Body=http.MaxBytesReader(w,r.Body,11<<20)
    decoder:=json.NewDecoder(r.Body)
    decoder.DisallowUnknownFields()
    var input adminBridgeInput
    if err:=decoder.Decode(&input);err!=nil{problem(w,400,err);return}
    if decoder.Decode(new(any))!=io.EOF{problem(w,400,errors.New("trailing input"));return}
    if input.Method=="app.status" {
        jsonResponse(w,200,map[string]any{"running":a.communityAppRunning(id,time.Now())});return
    }
    capability:=input.Method
    switch input.Method {
    case "library.folders", "library.tracks": capability="library.read"
    case "library.read", "library.play": problem(w,403,errors.New("unsupported administration method"));return
    }
    allowed, grantErr:=manager.EffectiveAdminCapabilityGranted(id,capability)
    if grantErr!=nil || !allowed {
        problem(w,403,errors.New("administration capability not approved"))
        return
    }
    if input.Method=="library.folders" || input.Method=="library.tracks" {
        a.handlePluginSDKLibrary(w,r,input.Method,input.Payload);return
    }
    var payload adminFilesPayload
    if len(input.Payload)!=0 && string(input.Payload)!="null" {
        if err=json.Unmarshal(input.Payload,&payload);err!=nil{problem(w,400,errors.New("invalid payload"));return}
    }
    if input.Method=="audio.record" {a.handleAdminAudioRecord(w,r,manager,app,input.Payload);return}
    switch input.Method {
    case "settings.read":
        value,rev,err:=manager.AppAdminSettingsGet(id)
        if err!=nil{adminBridgeProblem(w,err);return}
        jsonResponse(w,200,map[string]any{"value":value,"revision":rev})
    case "settings.write":
        var v struct{
            Value json.RawMessage `json:"value"`
            ExpectedRevision string `json:"expectedRevision"`
        }
        dec:=json.NewDecoder(strings.NewReader(string(input.Payload)))
        dec.DisallowUnknownFields()
        if err=dec.Decode(&v);err!=nil{problem(w,400,err);return}
        rev,err:=manager.AppAdminSettingsSet(id,v.Value,v.ExpectedRevision)
        if err!=nil{
            if errors.Is(err,pluginapps.ErrAppAdminSettingsRevision){problem(w,409,err);return}
            adminBridgeProblem(w,err);return
        }
        jsonResponse(w,200,map[string]any{"revision":rev})
    case "files.list":
        if !pluginSharedPathAllowed(payload.Path,app.Admin.Directories,true) && payload.Path!="" {
            problem(w,403,errors.New("directory not allowed"));return
        }
        list,rev,trunc,err:=pluginSharedList(id,payload.Path,app.Admin.Directories)
        if err!=nil{adminBridgeProblem(w,err);return}
        jsonResponse(w,200,map[string]any{"entries":list,"revision":rev,"truncated":trunc})
    case "files.read","files.write","files.trash":
        if input.Method!="files.trash" && !adminFileAllowed(payload.Path,app.Admin.Directories) {
            problem(w,403,errors.New("file not allowed"));return
        }
        if input.Method=="files.trash" {
            relative,e:=cleanPluginSharedPath(payload.Path,false)
            if e!=nil || !pluginSharedPathAllowed(relative,app.Admin.Directories,false) {
                problem(w,403,errors.New("file not allowed"));return
            }
            // A directory declared as an app root is never removable.
            // Only its children may be moved to the managed trash.
            for _,directory:=range app.Admin.Directories {
                if relative==directory {
                    problem(w,403,errors.New("declared application directory cannot be trashed"))
                    return
                }
            }
        }
        root,e:=openPluginSharedRoot(id)
        if e!=nil{adminBridgeProblem(w,e);return}
        defer root.Close()
        if input.Method=="files.read" {
            data,revision,e:=adminFileRead(root,payload.Path)
            if e!=nil{adminBridgeProblem(w,e);return}
            jsonResponse(w,200,map[string]any{
                "path":payload.Path,"data":base64.StdEncoding.EncodeToString(data),
                "revision":revision,"size":len(data),
            })
        }else if input.Method=="files.write"{
            if len(payload.Data)>((maxAdminFileWrite+2)/3)*4{
                problem(w,413,errors.New("file too large"));return
            }
            data,e:=base64.StdEncoding.Strict().DecodeString(payload.Data)
            if e!=nil{problem(w,400,errors.New("invalid base64 content"));return}
            revision,e:=adminFileWrite(root,payload.Path,data,payload.ExpectedRevision)
            if e!=nil{adminBridgeProblem(w,e);return}
            jsonResponse(w,200,map[string]any{"revision":revision})
        }else{
            token,e:=adminFileTrash(root,payload.Path,payload.ExpectedRevision,payload.ConfirmName)
            if e!=nil{adminBridgeProblem(w,e);return}
            jsonResponse(w,200,map[string]any{"trashed":true,"trashId":token})
        }
    default:
        problem(w,403,errors.New("unsupported admin action"))
    }
}
