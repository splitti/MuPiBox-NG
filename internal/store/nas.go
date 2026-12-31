package store

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

const nasMountsSettingsKey = "nas.mounts"

var (
	nasIDPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	nasServerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
)

// NASMount is the non-secret, persistent configuration for one SMB/CIFS media
// share. MountPath is derived from ID at runtime and deliberately not stored:
// callers can never choose an arbitrary local path.
type NASLocalCopy struct {
	Path   string `json:"path"`
	Mode   string `json:"mode"`   // once|sync
	Target string `json:"target"` // path relative to the local music root
	// Mirror extends sync: files gone from the NAS also leave the box. It is a
	// field of its own because older releases refuse unknown modes and would
	// lose every share after a return.
	Mirror bool `json:"mirror,omitempty"`
}

// ModeName is the mode as the admin shows it.
func (c NASLocalCopy) ModeName() string {
	if c.Mirror && c.Mode == "sync" {
		return "mirror"
	}
	return c.Mode
}

// SetMode takes a mode as the admin sends it: once, sync or mirror.
func (c *NASLocalCopy) SetMode(mode string) error {
	switch mode {
	case "once", "sync":
		c.Mode, c.Mirror = mode, false
	case "mirror":
		c.Mode, c.Mirror = "sync", true
	default:
		return fmt.Errorf("invalid NAS local copy mode %q", mode)
	}
	return nil
}

type NASMount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Protocol is "smb" (default, also for configs saved before WebDAV) or
	// "webdav". SMB uses Server/Share/Domain, WebDAV uses URL.
	Protocol    string   `json:"protocol,omitempty"`
	URL         string   `json:"url,omitempty"`
	InsecureTLS bool     `json:"insecure_tls,omitempty"` // WebDAV: accept self-signed NAS certificates
	Server      string   `json:"server"`
	Share       string   `json:"share"`
	AuthMode    string   `json:"auth_mode"` // password|guest
	Username    string   `json:"username,omitempty"`
	Domain      string   `json:"domain,omitempty"`
	SSID        string   `json:"ssid,omitempty"` // empty = any network, including Ethernet
	Enabled     bool     `json:"enabled"`
	MediaPaths  []string `json:"media_paths,omitempty"` // streamed directly from the mounted NAS
	// Photo albums for the gallery, independent of the music selection.
	GalleryPaths           []string       `json:"gallery_paths,omitempty"`
	MusicExcludePaths      []string       `json:"music_exclude_paths,omitempty"` // entire subtrees skipped during audio scans
	GalleryPathsConfigured bool           `json:"gallery_paths_configured,omitempty"`
	LocalCopies            []NASLocalCopy `json:"local_copies,omitempty"` // copied into the normal local music library
}

func normalizeNASPathList(values []string) []string {
	candidates := make([]string, 0, len(values))
	for _, raw := range values {
		raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
		if raw == "" || raw == "." {
			candidates = []string{""}
			break
		}
		if strings.HasPrefix(raw, "/") || raw == ".." || strings.HasPrefix(raw, "../") {
			continue
		}
		clean := strings.TrimPrefix(path.Clean("/"+raw), "/")
		if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			continue
		}
		candidates = append(candidates, clean)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		di, dj := strings.Count(candidates[i], "/"), strings.Count(candidates[j], "/")
		if di != dj {
			return di < dj
		}
		return len(candidates[i]) < len(candidates[j])
	})
	cleaned := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		redundant := false
		for _, parent := range cleaned {
			if candidate == parent || parent == "" || strings.HasPrefix(candidate, parent+"/") {
				redundant = true
				break
			}
		}
		if !redundant {
			cleaned = append(cleaned, candidate)
		}
	}
	return cleaned
}

// NormalizeNASMount applies the stored form (defaults, trimmed fields) in place.
// New imports are generated below NAS/. Older valid relative targets must
// remain usable. Reject the library root, NAS root, absolute paths and
// non-canonical or hidden segments. File operations additionally use
// directory handles and verify a matching receipt before explicit deletion.
func ValidNASLocalCopyTarget(target string) bool {
	if len(target) > 4096 || target == "" || target == "NAS" || path.IsAbs(target) || path.Clean(target) != target || strings.ContainsAny(target, "\\\x00") {
		return false
	}
	for _, part := range strings.Split(target, "/") {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

func NormalizeNASMount(v *NASMount) { normalizeNASMount(v) }

func normalizeNASMount(v *NASMount) {
	v.ID = strings.TrimSpace(v.ID)
	v.Name = strings.TrimSpace(v.Name)
	v.Protocol = strings.ToLower(strings.TrimSpace(v.Protocol))
	if v.Protocol == "" {
		v.Protocol = NASProtocolSMB
	}
	v.URL = strings.TrimSpace(v.URL)
	if v.Protocol == NASProtocolWebDAV {
		// The URL is the whole location; SMB-only fields do not apply.
		v.URL = strings.TrimRight(v.URL, "/")
		v.Server, v.Share, v.Domain = "", "", ""
	} else {
		v.URL, v.InsecureTLS = "", false
	}
	v.Server = strings.TrimSpace(v.Server)
	v.Share = strings.TrimSpace(v.Share)
	v.AuthMode = strings.ToLower(strings.TrimSpace(v.AuthMode))
	v.Username = strings.TrimSpace(v.Username)
	v.Domain = strings.TrimSpace(v.Domain)
	v.SSID = strings.TrimSpace(v.SSID)
	if v.AuthMode == "" {
		v.AuthMode = "password"
	}
	// Parent selections cover every descendant for NAS media indexing.
	v.MediaPaths = normalizeNASPathList(v.MediaPaths)
	v.MusicExcludePaths = normalizeNASPathList(v.MusicExcludePaths)
	// Keep nested gallery selections distinct: each directory is one album.
	seenGallery := make(map[string]bool, len(v.GalleryPaths))
	gallery := make([]string, 0, len(v.GalleryPaths))
	for _, raw := range v.GalleryPaths {
		galleryPath := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
		if !seenGallery[galleryPath] {
			seenGallery[galleryPath] = true
			gallery = append(gallery, galleryPath)
		}
	}
	sort.Strings(gallery)
	v.GalleryPaths = gallery
	seenCopies := map[string]bool{}
	copies := make([]NASLocalCopy, 0, len(v.LocalCopies))
	for _, copy := range v.LocalCopies {
		paths := normalizeNASPathList([]string{copy.Path})
		if len(paths) != 1 || seenCopies[paths[0]] {
			continue
		}
		copy.Path = paths[0]
		copy.Mode = strings.ToLower(strings.TrimSpace(copy.Mode))
		copy.Target = strings.Trim(strings.ReplaceAll(copy.Target, "\\", "/"), "/")
		seenCopies[copy.Path] = true
		copies = append(copies, copy)
	}
	sort.SliceStable(copies, func(i, j int) bool { return copies[i].Path < copies[j].Path })
	v.LocalCopies = copies
}

const (
	NASProtocolSMB    = "smb"
	NASProtocolWebDAV = "webdav"
)

// ValidateWebDAVURL accepts an absolute http(s) URL without embedded
// credentials, query or fragment (credentials are stored separately).
func ValidateWebDAVURL(raw string) error {
	if len(raw) > 512 || strings.ContainsAny(raw, " \r\n\t\x00") {
		return errors.New("invalid WebDAV URL")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Opaque != "" {
		return errors.New("WebDAV URL must start with http:// or https:// and name a server")
	}
	if u.User != nil {
		return errors.New("WebDAV URL must not contain a user name or password")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("WebDAV URL must not contain a query or fragment")
	}
	return nil
}

func ValidateNASMount(v NASMount) error {
	// Validate BEFORE path normalization. filepath.Clean would otherwise
	// silently turn dangerous input such as ../private or /etc into an
	// innocent-looking relative directory name.
	for _, relative := range v.MusicExcludePaths {
		if relative == "" || relative == "." || len(relative) > 512 ||
			strings.HasPrefix(relative, "/") || strings.Contains(relative, "\\") ||
			strings.ContainsRune(relative, 0) {
			return errors.New("invalid NAS music scan exclusion")
		}
		for _, part := range strings.Split(relative, "/") {
			if part == "." || part == ".." || part == "" || strings.HasPrefix(part, ".") {
				return errors.New("unsafe NAS music scan exclusion segment")
			}
		}
	}
	normalizeNASMount(&v)
	if !nasIDPattern.MatchString(v.ID) {
		return fmt.Errorf("invalid NAS id %q", v.ID)
	}
	if v.Name == "" || len([]rune(v.Name)) > 80 {
		return errors.New("NAS name must contain 1-80 characters")
	}
	switch v.Protocol {
	case NASProtocolSMB:
		if !nasServerPattern.MatchString(v.Server) || strings.Contains(v.Server, "..") {
			return errors.New("invalid NAS server name or IPv4 address")
		}
		if v.Share == "" || len([]rune(v.Share)) > 80 || strings.ContainsAny(v.Share, "/\\\r\n\x00") {
			return errors.New("invalid SMB share name")
		}
	case NASProtocolWebDAV:
		if err := ValidateWebDAVURL(v.URL); err != nil {
			return err
		}
	default:
		return errors.New("NAS protocol must be smb or webdav")
	}
	switch v.AuthMode {
	case "guest":
		v.Username = ""
	case "password":
		if v.Username == "" || len([]rune(v.Username)) > 128 || strings.ContainsAny(v.Username, "\r\n\x00") {
			return errors.New("NAS username is required and must not contain line breaks")
		}
	default:
		return errors.New("NAS auth_mode must be password or guest")
	}
	if len([]rune(v.Domain)) > 128 || strings.ContainsAny(v.Domain, "\r\n\x00") {
		return errors.New("invalid SMB domain")
	}
	if len([]rune(v.SSID)) > 128 || strings.ContainsAny(v.SSID, "\r\n\x00") {
		return errors.New("invalid Wi-Fi SSID")
	}
	if len(v.MusicExcludePaths) > 150 {
		return errors.New("NAS music scan allows up to 150 exclusions")
	}
	for _, relative := range v.MusicExcludePaths {
		if relative == "" || len(relative) > 512 || strings.ContainsRune(relative, 0) ||
			strings.HasPrefix(relative, "/") || relative == "." || relative == ".." {
			return errors.New("invalid NAS music scan exclusion")
		}
		for _, part := range strings.Split(relative, "/") {
			if part == "." || part == ".." || part == "" || strings.HasPrefix(part, ".") {
				return errors.New("unsafe NAS music scan exclusion segment")
			}
		}
	}
	if len(v.GalleryPaths) > 150 {
		return errors.New("NAS gallery allows up to 150 selected folders")
	}
	for _, relative := range v.GalleryPaths {
		if len(relative) > 512 || strings.ContainsRune(relative, 0) ||
			strings.HasPrefix(relative, "/") || relative == "." || relative == ".." {
			return errors.New("invalid NAS gallery directory path")
		}
		for _, part := range strings.Split(relative, "/") {
			if part == "." || part == ".." || strings.HasPrefix(part, ".") || part == "" {
				return errors.New("unsafe NAS gallery directory segment")
			}
		}
	}
	for _, copy := range v.LocalCopies {
		if copy.Mode != "once" && copy.Mode != "sync" {
			return fmt.Errorf("invalid NAS local copy mode %q", copy.Mode)
		}
		if !ValidNASLocalCopyTarget(copy.Target) {
			return errors.New("invalid NAS local copy target")
		}
	}
	return nil
}

func (s *Store) LoadNASMounts() ([]NASMount, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, nasMountsSettingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []NASMount{}, nil
	}
	if err != nil {
		return nil, err
	}
	var mounts []NASMount
	if err := json.Unmarshal([]byte(raw), &mounts); err != nil {
		return nil, fmt.Errorf("decode NAS mounts: %w", err)
	}
	if mounts == nil {
		mounts = []NASMount{}
	}
	for i := range mounts {
		normalizeNASMount(&mounts[i])
		s.dropUnsafeNASCopies(&mounts[i])
		if err := ValidateNASMount(mounts[i]); err != nil {
			return nil, fmt.Errorf("stored NAS mount %d: %w", i, err)
		}
	}
	return mounts, nil
}

// dropUnsafeNASCopies leaves out stored local copies whose target the current
// rules refuse. Releases before 1.1.2-test.1 accepted more targets, for
// example a folder name starting with a dot. One such copy must not make every
// share unavailable. The target is never used, the copied files stay where
// they are, and the share itself keeps working. New input is still refused by
// ValidateNASMount.
func (s *Store) dropUnsafeNASCopies(v *NASMount) {
	kept := make([]NASLocalCopy, 0, len(v.LocalCopies))
	for _, copy := range v.LocalCopies {
		if ValidNASLocalCopyTarget(copy.Target) {
			kept = append(kept, copy)
		}
	}
	if dropped := len(v.LocalCopies) - len(kept); dropped > 0 {
		v.LocalCopies = kept
		if _, warned := s.nasCopyWarned.LoadOrStore(v.ID, true); !warned {
			log.Printf("NAS: ignoring %d stored local copies of share %s with an unsupported target; the share stays available", dropped, v.ID)
		}
	}
}

func (s *Store) SaveNASMounts(mounts []NASMount) error {
	seen := map[string]bool{}
	for i := range mounts {
		if err := ValidateNASMount(mounts[i]); err != nil {
			return err
		}
		normalizeNASMount(&mounts[i])
		if seen[mounts[i].ID] {
			return fmt.Errorf("duplicate NAS id %q", mounts[i].ID)
		}
		seen[mounts[i].ID] = true
	}
	return s.saveStructSetting(nasMountsSettingsKey, mounts)
}

func NASSourceRef(id, relative string) (string, error) {
	id = strings.TrimSpace(id)
	if !nasIDPattern.MatchString(id) {
		return "", fmt.Errorf("invalid NAS id %q", id)
	}
	relative = strings.TrimSpace(strings.ReplaceAll(relative, "\\", "/"))
	if relative == "." {
		relative = ""
	}
	if relative != "" {
		relative = strings.TrimPrefix(path.Clean("/"+relative), "/")
		if relative == ".." || strings.HasPrefix(relative, "../") {
			return "", errors.New("invalid NAS media path")
		}
	}
	return "nas:" + id + ":" + base64.RawURLEncoding.EncodeToString([]byte(relative)), nil
}

func ParseNASSourceRef(ref string) (id, relative string, err error) {
	parts := strings.SplitN(strings.TrimSpace(ref), ":", 3)
	if len(parts) != 3 || parts[0] != "nas" || !nasIDPattern.MatchString(parts[1]) {
		return "", "", errors.New("invalid NAS source reference")
	}
	raw, decodeErr := base64.RawURLEncoding.DecodeString(parts[2])
	if decodeErr != nil {
		return "", "", errors.New("invalid NAS source reference")
	}
	relative = string(raw)
	check, buildErr := NASSourceRef(parts[1], relative)
	if buildErr != nil || check != ref {
		return "", "", errors.New("invalid NAS source reference")
	}
	return parts[1], relative, nil
}

func nasPasswordKey(id string) (string, error) {
	id = strings.TrimSpace(id)
	if !nasIDPattern.MatchString(id) {
		return "", fmt.Errorf("invalid NAS id %q", id)
	}
	return "nas.password." + id, nil
}

func (s *Store) LoadNASPassword(id string) (string, bool, error) {
	key, err := nasPasswordKey(id)
	if err != nil {
		return "", false, err
	}
	var value string
	err = s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, value != "", nil
}

func (s *Store) SaveNASPassword(id, password string) error {
	key, err := nasPasswordKey(id)
	if err != nil {
		return err
	}
	if strings.ContainsAny(password, "\r\n\x00") {
		return errors.New("NAS password must not contain line breaks")
	}
	if len(password) > 1024 {
		return errors.New("NAS password is too long")
	}
	if password == "" {
		_, err = s.db.Exec(`DELETE FROM settings WHERE key=?`, key)
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`,
		key, password, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) DeleteNASPassword(id string) error {
	return s.SaveNASPassword(id, "")
}
