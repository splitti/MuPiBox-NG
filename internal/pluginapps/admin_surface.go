package pluginapps

import (
    "errors"
    "fmt"
    "path"
    "strings"
    "unicode/utf8"
)

// AdminSurface is an OPTIONAL, isolated app-owned management page. It is
// rendered in an opaque-origin iframe under the existing NG Admin session.
// It never grants ambient host, account or network privileges.
type AdminSurface struct {
    Entry        string   `json:"entry"`
    Capabilities []string `json:"capabilities"`
    Directories  []string `json:"directories,omitempty"`
}

func (s *AdminSurface) UnmarshalJSON(data []byte) error {
    type plain AdminSurface
    var v plain
    if err := decodeAdminSchemaObject(data, &v); err != nil { return err }
    *s = AdminSurface(v)
    return nil
}

var supportedAdminCaps = map[string]bool{
    "settings.read":true, "settings.write":true,
    "files.list":true, "files.read":true,
    "files.write":true, "files.trash":true,
    "audio.record":true, "library.read":true,
}

func ValidateAdminSurface(surface *AdminSurface, a Manifest, assets map[string]bool) error {
    if surface == nil { return nil }
    if !strings.HasPrefix(surface.Entry, "admin/") ||
        !validPath(surface.Entry) || path.Ext(surface.Entry) != ".html" ||
        !assets[surface.Entry] {
        return errors.New("admin.entry must refer to an installed admin/*.html file")
    }
    if len(surface.Capabilities) == 0 || len(surface.Capabilities) > len(supportedAdminCaps) {
        return errors.New("admin.capabilities missing or too large")
    }
    seen := map[string]bool{}
    fileRequested := false
    for _, c := range surface.Capabilities {
        if !supportedAdminCaps[c] || seen[c] {
            return fmt.Errorf("admin: unknown or duplicate capability %q", c)
        }
        seen[c] = true
        if strings.HasPrefix(c, "files.") || c=="audio.record" { fileRequested = true }
    }
    if seen["audio.record"] && strings.TrimSpace(a.PermissionReasons["admin.audio.record"])=="" { return errors.New("admin.audio.record requires a permission reason") }
    if seen["library.read"] && strings.TrimSpace(a.PermissionReasons["admin.library.read"])=="" { return errors.New("admin.library.read requires a permission reason") }
    if len(surface.Directories) > 8 { return errors.New("admin: too many directories") }
    if fileRequested && len(surface.Directories) == 0 {
        return errors.New("admin: files.* requires declared directories")
    }
    if len(surface.Directories) > 0 && !fileRequested {
        return errors.New("admin: directories require files.* capabilities")
    }
    if fileRequested && !hasPermission(a.Permissions, "shared-assets") {
        return errors.New("admin: files.* requires shared-assets permission")
    }
    allowed := map[string]bool{}
    for _, directory := range a.SharedDirectories { allowed[directory] = true }
    seenDirs := map[string]bool{}
    for _, dir := range surface.Directories {
        if !ValidSharedDirectory(dir) || !allowed[dir] || seenDirs[dir] {
            return fmt.Errorf("admin: directory %q must be unique and already in sharedDirectories", dir)
        }
        seenDirs[dir] = true
    }
    return nil
}

func ValidatePermissionReasons(reasons map[string]string, permissions []string) error {
    installed := map[string]bool{}
    for _, p := range permissions { installed[p] = true }
    for key, message := range reasons {
        if !installed[key] || len(message) == 0 || len(message) > 300 ||
            !utf8.ValidString(message) || strings.TrimSpace(message) == "" {
            return fmt.Errorf("invalid permission reason for %q", key)
        }
    }
    return nil
}
