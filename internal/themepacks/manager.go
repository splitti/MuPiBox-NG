package themepacks

// Package themepacks implements a data-only, versioned theme format. A theme
// cannot supply executable JavaScript, QML or CSS; the trusted Qt renderer owns
// the UI and reads validated appearance tokens from the package.
import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const MaxArchiveBytes int64 = 24 << 20
const maxAssetBytes uint64 = 16 << 20
const maxTotalBytes uint64 = 40 << 20
const maxFiles = 128

var themeID = regexp.MustCompile(`^[a-z][a-z0-9-]*(?:\.[a-z0-9-]+)+$`)
var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$`)
var packagePath = regexp.MustCompile(`^[a-zA-Z0-9_-]+(?:/[a-zA-Z0-9_.-]+)*\.[a-zA-Z0-9]+$`)
var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
var builtins = map[string]bool{}

func init() {
	for _, s := range strings.Fields("modern-dark pulse arcade-8bit block-world mupi-kids ark-storybook space magic dino neon-arcade neon-grid neon-grid-red lcars dreamy-pastel kawaii-pop fairy-garden moonwalk web-hero night-guardian classic football ocean vinyl rainbow") {
		builtins[s] = true
	}
}

// IsBuiltin identifies host-provided themes, including the user-defined custom palette.
func IsBuiltin(id string) bool { return builtins[id] || id == "custom" }

type Manifest struct {
	APIVersion  string `json:"apiVersion"`
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Author      string `json:"author,omitempty"`
	Description string `json:"description,omitempty"`
	License     string `json:"license,omitempty"`
	Extends     string `json:"extends"`
	Theme       string `json:"theme"`
	Preview     string `json:"preview,omitempty"`
}

// ThemeImages are passive raster assets shared by both home layouts.
type ThemeImages struct {
	Background       string `json:"background,omitempty"`
	CoverPlaceholder string `json:"coverPlaceholder,omitempty"`
	MascotAwake      string `json:"mascotAwake,omitempty"`
	MascotSleeping   string `json:"mascotSleeping,omitempty"`
}

type NightVariant struct {
	From            string         `json:"from"`
	Until           string         `json:"until"`
	DuringQuietTime bool           `json:"duringQuietTime,omitempty"`
	Tokens          map[string]any `json:"tokens,omitempty"`
	Assets          ThemeImages    `json:"assets,omitempty"`
}

func imagePaths(day ThemeImages, night *NightVariant) []string {
	images := []ThemeImages{day}
	if night != nil {
		images = append(images, night.Assets)
	}
	var paths []string
	for _, set := range images {
		for _, name := range []string{set.Background, set.CoverPlaceholder, set.MascotAwake, set.MascotSleeping} {
			if name != "" {
				paths = append(paths, name)
			}
		}
	}
	return paths
}

var minuteOfDay = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

type Assets struct {
	ThemeImages
	Font   string `json:"font,omitempty"`
	Splash string `json:"splash,omitempty"`
}

// Decoration is a lightweight, declarative background layer. Geometry
// uses the native 800x480 logical canvas. No scripts or custom shaders.
type Decoration struct {
	Type         string   `json:"type"`
	X            float64  `json:"x"`
	Y            float64  `json:"y"`
	Width        float64  `json:"width"`
	Height       float64  `json:"height"`
	Color        string   `json:"color,omitempty"`
	ColorOpacity *float64 `json:"colorOpacity,omitempty"`
	Opacity      *float64 `json:"opacity,omitempty"`
	Rotation     float64  `json:"rotation,omitempty"`
	Asset        string   `json:"asset,omitempty"`
}

type Theme struct {
	Night       *NightVariant             `json:"night,omitempty"`
	Tokens      map[string]any            `json:"tokens"`
	Components  map[string]map[string]any `json:"components,omitempty"`
	Assets      Assets                    `json:"assets,omitempty"`
	Decorations []Decoration              `json:"decorations,omitempty"`
	Icons       map[string]string         `json:"icons,omitempty"`
	Visuals     map[string]ElementStyle   `json:"visuals,omitempty"`
	ColorAlphas map[string]float64        `json:"colorAlphas,omitempty"`
}
type Pack struct {
	Night *NightVariant `json:"night,omitempty"`
	Manifest
	Tokens      map[string]any          `json:"tokens"`
	Assets      Assets                  `json:"assets"`
	Decorations []Decoration            `json:"decorations,omitempty"`
	Icons       map[string]string       `json:"icons,omitempty"`
	Visuals     map[string]ElementStyle `json:"visuals,omitempty"`
	ColorAlphas map[string]float64      `json:"colorAlphas,omitempty"`
}
type Manager struct {
	Root string
	mu   sync.Mutex
}

var tokenTypes = map[string]string{
	"bg": "color", "status": "color", "panel": "color", "card": "color", "text": "color", "muted": "color", "accent": "color", "accentPressed": "color", "accentText": "color", "accent2": "color", "line": "color", "focus": "color", "success": "color", "warning": "color", "error": "color", "heading": "color", "player": "color", "playerEdge": "color", "statusEdge": "color", "statusAccent": "color", "statusText": "color", "statusMuted": "color", "control": "color", "controlPressed": "color", "controlText": "color", "playAccent": "color", "playAccentPressed": "color", "playAccentText": "color", "progressTrack": "color", "progressFill": "color", "progressThumb": "color", "queueCard": "color", "queueActive": "color", "queueActiveText": "color",
	"radius": "radius", "statusAlpha": "alpha", "cardBorder": "border", "statusBorderWidth": "border", "light": "boolean", "pixel": "boolean", "stripe": "boolean",
	"font": "font", "fallback": "font", "statusShape": "shape", "statusShadow": "shadow", "cardBorderStyle": "borderStyle", "chromeStyle": "chrome",
	"homeHeadingSize": "headingSize", "homeHeadingGap": "headingGap", "homeCardSpacing": "cardSpacing",
	"homeCardCoverInset": "coverInset", "homeCardCoverFit": "coverFit", "homeCardCoverClip": "boolean",
	"playerCoverRadius":    "radius",
	"coverflowTiltDegrees": "tilt", "coverflowOverlap": "overlap", "coverflowSideScale": "sideScale",
	"coverflowSideOpacity": "sideOpacity", "coverflowSnapMs": "snapMs", "coverflowCardRatio": "cardRatio",
	"navigationBarGap": "navigationBarGap", "navigationTitleSize": "navigationTitleSize",
	"navigationBackRadius": "radius", "mediaListSpacing": "mediaListSpacing", "mediaListRowHeight": "mediaListRowHeight",
	"mediaListTitleSize": "mediaListTitleSize",
}

// Each documented component property resolves to an existing Qt theme token.
// Adding a property here means it becomes a host API commitment.
var componentTokens = map[string]map[string]string{
	"status.bar":       {"background": "status", "border": "statusEdge", "text": "statusText", "muted": "statusMuted", "accent": "statusAccent", "opacity": "statusAlpha", "borderWidth": "statusBorderWidth", "shape": "statusShape", "shadow": "statusShadow"},
	"media.card":       {"background": "card", "borderWidth": "cardBorder", "borderStyle": "cardBorderStyle"},
	"player.surface":   {"background": "player", "border": "playerEdge", "heading": "heading"},
	"player.progress":  {"track": "progressTrack", "fill": "progressFill", "thumb": "progressThumb"},
	"player.transport": {"background": "control", "pressed": "controlPressed", "text": "controlText", "primary": "playAccent", "primaryPressed": "playAccentPressed", "primaryText": "playAccentText"},
	"player.queue":     {"background": "queueCard", "active": "queueActive", "activeText": "queueActiveText"},
	"navigation.bar":   {"gap": "navigationBarGap", "titleSize": "navigationTitleSize"},
	"navigation.back":  {"radius": "navigationBackRadius"},
	"media.list":       {"spacing": "mediaListSpacing", "rowHeight": "mediaListRowHeight", "titleSize": "mediaListTitleSize"},

	"player.cover":    {"radius": "playerCoverRadius"},
	"home.heading":    {"size": "homeHeadingSize", "gap": "homeHeadingGap"},
	"home.card":       {"spacing": "homeCardSpacing", "coverInset": "homeCardCoverInset", "coverFit": "homeCardCoverFit", "clipCover": "homeCardCoverClip"},
	"media.coverflow": {"tiltDegrees": "coverflowTiltDegrees", "overlap": "coverflowOverlap", "sideScale": "coverflowSideScale", "sideOpacity": "coverflowSideOpacity", "snapMs": "coverflowSnapMs", "cardRatio": "coverflowCardRatio"},
}

// Icon slots are action glyphs only. System-state icons such as WLAN,
// Bluetooth and battery must stay host controlled for accessibility.
var allowedIconSlots = map[string]bool{
	"navigation.back": true,
	"player.play":     true, "player.pause": true, "player.previous": true,
	"player.next": true, "player.volume": true, "player.microphone": true,
}

func IconSlots() map[string]bool { return allowedIconSlots }

func ComponentTokens() map[string]map[string]string { return componentTokens }
func checkToken(k string, v any) error {
	t, ok := tokenTypes[k]
	if !ok {
		return fmt.Errorf("unknown theme token %q", k)
	}
	bad := fmt.Errorf("invalid value for theme token %q", k)
	switch t {
	case "color":
		s, ok := v.(string)
		if !ok || !colorPattern.MatchString(s) {
			return bad
		}
	case "radius", "alpha", "border":
		n, ok := v.(float64)
		if !ok {
			return bad
		}
		max := 2.0
		if t == "alpha" {
			max = 1
		}
		if t == "border" {
			max = 4
		}
		if n < 0 || n > max {
			return bad
		}
	case "tilt", "overlap", "sideScale", "sideOpacity", "snapMs", "cardRatio", "headingSize", "headingGap", "cardSpacing", "coverInset",
		"navigationBarGap", "navigationTitleSize", "mediaListSpacing", "mediaListRowHeight", "mediaListTitleSize":
		n, ok := v.(float64)
		if !ok {
			return bad
		}
		bounds := map[string][2]float64{
			"tilt": {0, 70}, "overlap": {0, 0.65}, "sideScale": {0.7, 1},
			"sideOpacity": {0.55, 1}, "snapMs": {50, 450}, "cardRatio": {0.65, 1},
			"headingSize": {16, 30}, "headingGap": {4, 20}, "cardSpacing": {8, 32},
			"coverInset":       {0, 16},
			"navigationBarGap": {4, 18}, "navigationTitleSize": {14, 29},
			"mediaListSpacing": {4, 24}, "mediaListRowHeight": {78, 125},
			"mediaListTitleSize": {12, 26},
		}
		rng := bounds[t]
		if n < rng[0] || n > rng[1] {
			return bad
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return bad
		}
	case "coverFit":
		if v != "crop" && v != "contain" {
			return bad
		}
	case "font":
		s, ok := v.(string)
		if !ok || len(s) > 80 || len(s) == 0 || strings.ContainsAny(s, "<>\\\n\r") {
			return bad
		}
	case "shape":
		if v != "edge" && v != "floating" && v != "icons" {
			return bad
		}
	case "shadow":
		if v != "none" && v != "soft" && v != "deep" && v != "glow" {
			return bad
		}
	case "borderStyle":
		if v != "line" && v != "alternating" {
			return bad
		}
	case "chrome":
		if v != "glass" && v != "lcars" && v != "storybook" && v != "default" {
			return bad
		}
	}
	return nil
}
func validAsset(s string, extensions ...string) bool {
	if s == "" {
		return true
	}
	if len(s) > 200 || !strings.HasPrefix(s, "assets/") || !packagePath.MatchString(s) || path.Clean(s) != s {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if strings.HasPrefix(part, ".") || part == ".." {
			return false
		}
	}
	for _, ext := range extensions {
		if strings.EqualFold(path.Ext(s), ext) {
			return true
		}
	}
	return false
}
func decodeStrict(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("trailing JSON or duplicate JSON root")
	}
	return nil
}
func validate(m Manifest, t Theme, files map[string]*zip.File) (Pack, error) {
	fail := func(s string) (Pack, error) { return Pack{}, errors.New(s) }
	if m.APIVersion != "1" || m.Kind != "theme" || !themeID.MatchString(m.ID) || len(m.ID) > 100 || builtins[m.ID] {
		return fail("invalid theme manifest version, kind or ID")
	}
	if len(m.Name) == 0 || len(m.Name) > 100 || !versionPattern.MatchString(m.Version) || len(m.Author) > 100 || len(m.Description) > 500 || len(m.License) > 100 {
		return fail("invalid theme metadata")
	}
	if !builtins[m.Extends] {
		return fail("theme extends must identify a bundled theme")
	}
	if m.Theme != "theme.json" {
		return fail("theme must point to theme.json")
	}
	if !validAsset(m.Preview, ".png", ".jpg", ".jpeg", ".webp") {
		return fail("invalid preview image path")
	}
	if m.Preview != "" && files[m.Preview] == nil {
		return fail("missing preview image")
	}
	if n := t.Night; n != nil {
		if !minuteOfDay.MatchString(n.From) || !minuteOfDay.MatchString(n.Until) || n.From == n.Until {
			return fail("night requires distinct HH:MM start and end times")
		}
		for k, v := range n.Tokens {
			if tokenTypes[k] != "color" && k != "light" {
				return fail("unsupported night palette token: " + k)
			}
			if err := checkToken(k, v); err != nil {
				return Pack{}, err
			}
		}
	}
	for _, name := range imagePaths(t.Assets.ThemeImages, t.Night) {
		if !validAsset(name, ".png", ".jpg", ".jpeg", ".webp") || files[name] == nil {
			return fail("invalid or missing theme image: " + name)
		}
	}
	for _, s := range []struct {
		v   string
		ext []string
	}{{t.Assets.Splash, []string{".png", ".jpg", ".jpeg", ".webp"}}, {t.Assets.Font, []string{".ttf", ".otf"}}} {
		if !validAsset(s.v, s.ext...) {
			return fail("invalid theme asset path")
		}
		if s.v != "" && files[s.v] == nil {
			return fail("missing referenced theme asset")
		}
	}
	tokens := make(map[string]any, len(t.Tokens)+16)
	for k, v := range t.Tokens {
		if err := checkToken(k, v); err != nil {
			return Pack{}, err
		}
		tokens[k] = v
	}
	for name, properties := range t.Components {
		allowed, ok := componentTokens[name]
		if !ok {
			return fail("unknown theme component " + name)
		}
		for key, v := range properties {
			token, ok := allowed[key]
			if !ok {
				return fail("unknown property " + name + "." + key)
			}
			if err := checkToken(token, v); err != nil {
				return Pack{}, err
			}
			if _, present := tokens[token]; present {
				return fail("duplicate token defined in components: " + token)
			}
			tokens[token] = v
		}
	}
	if len(t.Icons) > len(allowedIconSlots) {
		return fail("too many theme icons")
	}
	for slot, file := range t.Icons {
		if !allowedIconSlots[slot] {
			return fail("unsupported icon slot " + slot)
		}
		if !validAsset(file, ".png", ".webp") || file == "" || files[file] == nil {
			return fail("invalid icon image for " + slot)
		}
		if files[file].UncompressedSize64 > 512<<10 {
			return fail("icon asset too large (512 KiB)")
		}
	}
	if len(t.ColorAlphas) > len(tokenTypes) {
		return fail("too many color alpha overrides")
	}
	for key, alpha := range t.ColorAlphas {
		if tokenTypes[key] != "color" || math.IsNaN(alpha) || math.IsInf(alpha, 0) || alpha < 0 || alpha > 1 {
			return fail("unsupported color token alpha " + key)
		}
	}
	if err := ValidateVisualStyles(t.Visuals); err != nil {
		return fail(err.Error())
	}
	if len(t.Decorations) > 32 {
		return fail("too many theme decorations (maximum 32)")
	}
	imageCount := 0
	for i := range t.Decorations {
		d := &t.Decorations[i]
		if d.Type != "rect" && d.Type != "ellipse" && d.Type != "image" {
			return fail("unsupported decoration type")
		}
		if d.X < -200 || d.X > 800 || d.Y < -200 || d.Y > 480 ||
			d.Width < 4 || d.Width > 800 || d.Height < 4 || d.Height > 480 ||
			d.Rotation < -180 || d.Rotation > 180 {
			return fail("decoration geometry exceeds safe 800x480 canvas bounds")
		}
		if d.Opacity == nil {
			standard := 0.25
			d.Opacity = &standard
		}
		if *d.Opacity < 0 || *d.Opacity > 1 {
			return fail("decoration opacity must be 0..1")
		}
		if d.ColorOpacity != nil && (math.IsNaN(*d.ColorOpacity) || math.IsInf(*d.ColorOpacity, 0) || *d.ColorOpacity < 0 || *d.ColorOpacity > 1) {
			return fail("decoration colorOpacity must be 0..1")
		}
		if d.Type == "image" {
			if d.ColorOpacity != nil {
				return fail("image decoration cannot have a fill color opacity")
			}
			imageCount++
			if imageCount > 6 {
				return fail("too many decoration images (maximum 6)")
			}
			if d.Color != "" || !validAsset(d.Asset, ".png", ".jpg", ".jpeg", ".webp") ||
				d.Asset == "" || files[d.Asset] == nil {
				return fail("decoration image must refer to a packaged raster image")
			}
			if files[d.Asset].UncompressedSize64 > 3<<20 {
				return fail("decoration image exceeds 3 MiB")
			}
		} else if !colorPattern.MatchString(d.Color) || d.Asset != "" {
			return fail("geometric decorations require a hex color and no image path")
		}
	}
	return Pack{Manifest: m, Night: t.Night, Tokens: tokens, Assets: t.Assets, Decorations: t.Decorations, Icons: t.Icons, Visuals: t.Visuals, ColorAlphas: t.ColorAlphas}, nil
}
func Inspect(blob []byte) (Pack, error) {
	if len(blob) == 0 || int64(len(blob)) > MaxArchiveBytes {
		return Pack{}, errors.New("theme archive exceeds size limit")
	}
	zr, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil {
		return Pack{}, err
	}
	if len(zr.File) > maxFiles {
		return Pack{}, errors.New("too many theme files")
	}
	files := map[string]*zip.File{}
	collision := map[string]bool{}
	var total uint64
	for _, f := range zr.File {
		name := f.Name
		if !packagePath.MatchString(name) || path.Clean(name) != name || strings.Contains(name, "..") || !f.Mode().IsRegular() || f.Flags&1 != 0 {
			return Pack{}, fmt.Errorf("unsafe theme archive entry %q", name)
		}
		switch strings.ToLower(path.Ext(name)) {
		case ".json", ".png", ".jpg", ".jpeg", ".webp", ".ttf", ".otf", ".txt", ".md":
		default:
			return Pack{}, fmt.Errorf("unsupported theme file %q", name)
		}
		key := strings.ToLower(name)
		if collision[key] {
			return Pack{}, errors.New("duplicate theme archive path")
		}
		collision[key] = true
		if f.UncompressedSize64 > maxAssetBytes || total > maxTotalBytes-f.UncompressedSize64 {
			return Pack{}, errors.New("theme assets exceed size limits")
		}
		total += f.UncompressedSize64
		if f.CompressedSize64 > 0 && f.UncompressedSize64/f.CompressedSize64 > 200 {
			return Pack{}, errors.New("suspicious archive compression ratio")
		}
		files[name] = f
	}
	get := func(name string) ([]byte, error) {
		f := files[name]
		if f == nil {
			return nil, fmt.Errorf("missing %s", name)
		}
		if f.UncompressedSize64 > 1<<20 {
			return nil, errors.New("theme metadata too large")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(io.LimitReader(rc, 1<<20+1))
	}
	manifestBytes, err := get("manifest.json")
	if err != nil {
		return Pack{}, err
	}
	themeBytes, err := get("theme.json")
	if err != nil {
		return Pack{}, err
	}
	var m Manifest
	var t Theme
	if err := decodeStrict(manifestBytes, &m); err != nil {
		return Pack{}, fmt.Errorf("manifest: %w", err)
	}
	if err := decodeStrict(themeBytes, &t); err != nil {
		return Pack{}, fmt.Errorf("theme: %w", err)
	}
	return validate(m, t, files)
}

// A root handle confines all theme operations to the configured storage,
// including rename and removal. Reject symbolic links even within that root.
func openThemeChild(parent *os.Root, name string) (*os.Root, error) {
	before, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return nil, os.ErrPermission
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	after, err := child.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		child.Close()
		return nil, os.ErrPermission
	}
	return child, nil
}
func (m *Manager) openTheme(id string) (*os.Root, error) {
	if !themeID.MatchString(id) || len(id) > 100 || builtins[id] {
		return nil, os.ErrNotExist
	}
	base, err := os.OpenRoot(m.Root)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	return openThemeChild(base, id)
}
func openThemeRegular(root *os.Root, name string, limit int64) (*os.File, os.FileInfo, error) {
	if len(name) > 200 || !packagePath.MatchString(name) || path.Clean(name) != name || strings.Contains(name, "..") {
		return nil, nil, os.ErrPermission
	}
	parts := strings.Split(name, "/")
	dir, err := root.OpenRoot(".")
	if err != nil {
		return nil, nil, err
	}
	defer func() { dir.Close() }()
	for _, part := range parts[:len(parts)-1] {
		next, e := openThemeChild(dir, part)
		if e != nil {
			return nil, nil, e
		}
		dir.Close()
		dir = next
	}
	leaf := parts[len(parts)-1]
	before, err := dir.Lstat(leaf)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() || before.Size() > limit {
		return nil, nil, os.ErrPermission
	}
	f, err := dir.Open(leaf)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) || info.Size() > limit {
		f.Close()
		return nil, nil, os.ErrPermission
	}
	return f, info, nil
}
func readThemeMetadata(root *os.Root, name string) ([]byte, error) {
	f, _, err := openThemeRegular(root, name, 1<<20)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 1<<20 {
		return nil, errors.New("theme metadata too large")
	}
	return raw, nil
}
func (m *Manager) Install(blob []byte) (Pack, error) {
	p, err := Inspect(blob)
	if err != nil {
		return Pack{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.MkdirAll(m.Root, 0750); err != nil {
		return Pack{}, err
	}
	base, err := os.OpenRoot(m.Root)
	if err != nil {
		return Pack{}, err
	}
	defer base.Close()
	if st, e := base.Lstat(p.ID); e == nil && !st.IsDir() {
		return Pack{}, errors.New("theme install target is not a directory")
	} else if e != nil && !os.IsNotExist(e) {
		return Pack{}, e
	}
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Pack{}, err
	}
	suffix := hex.EncodeToString(random[:])
	stage := ".stage-" + suffix
	if err := base.Mkdir(stage, 0700); err != nil {
		return Pack{}, err
	}
	defer base.RemoveAll(stage)
	root, err := openThemeChild(base, stage)
	if err != nil {
		return Pack{}, err
	}
	defer root.Close()
	zr, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil {
		return Pack{}, err
	}
	for _, f := range zr.File {
		target, err := filepath.Localize(f.Name)
		if err != nil {
			return Pack{}, err
		}
		if err := root.MkdirAll(filepath.Dir(target), 0750); err != nil {
			return Pack{}, err
		}
		rc, err := f.Open()
		if err != nil {
			return Pack{}, err
		}
		out, err := root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0640)
		if err != nil {
			rc.Close()
			return Pack{}, err
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, int64(f.UncompressedSize64)+1))
		closeErr := out.Close()
		rcErr := rc.Close()
		if copyErr != nil {
			return Pack{}, copyErr
		}
		if closeErr != nil {
			return Pack{}, closeErr
		}
		if rcErr != nil {
			return Pack{}, rcErr
		}
		if n != int64(f.UncompressedSize64) {
			return Pack{}, errors.New("theme archive size mismatch")
		}
	}
	// Unique backup names preserve any earlier recovery directory. Rollback
	// only the directory this operation actually moved.
	backup := ".previous-" + p.ID + "-" + suffix
	moved := false
	if st, e := base.Lstat(p.ID); e == nil {
		if !st.IsDir() {
			return Pack{}, os.ErrPermission
		}
		if e = base.Rename(p.ID, backup); e != nil {
			return Pack{}, e
		}
		moved = true
	} else if !os.IsNotExist(e) {
		return Pack{}, e
	}
	if err = base.Rename(stage, p.ID); err != nil {
		if moved {
			err = errors.Join(err, base.Rename(backup, p.ID))
		}
		return Pack{}, err
	}
	if moved {
		if err = base.RemoveAll(backup); err != nil {
			return p, fmt.Errorf("theme installed; previous version cleanup failed: %w", err)
		}
	}
	return p, nil
}
func (m *Manager) Lookup(id string) (Pack, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	dir, err := m.openTheme(id)
	if err != nil {
		return Pack{}, err
	}
	defer dir.Close()
	return lookupThemeAt(dir, id)
}
func lookupThemeAt(dir *os.Root, id string) (Pack, error) {
	a, err := readThemeMetadata(dir, "manifest.json")
	if err != nil {
		return Pack{}, err
	}
	b, err := readThemeMetadata(dir, "theme.json")
	if err != nil {
		return Pack{}, err
	}
	var manifest Manifest
	var theme Theme
	if err := decodeStrict(a, &manifest); err != nil {
		return Pack{}, err
	}
	if err := decodeStrict(b, &theme); err != nil {
		return Pack{}, err
	}
	if manifest.ID != id {
		return Pack{}, errors.New("installed theme id mismatch")
	}
	// Validate real declared assets, not only placeholder metadata. Reject
	// substituted directories/files before loading any values into the UI.
	paths := append(imagePaths(theme.Assets.ThemeImages, theme.Night), manifest.Preview, theme.Assets.Font, theme.Assets.Splash)
	for _, f := range theme.Icons {
		paths = append(paths, f)
	}
	for _, d := range theme.Decorations {
		if d.Asset != "" {
			paths = append(paths, d.Asset)
		}
	}
	if len(paths) > maxFiles {
		return Pack{}, errors.New("too many declared theme assets")
	}
	files := map[string]*zip.File{}
	var total uint64
	for _, name := range paths {
		if name == "" || files[name] != nil {
			continue
		}
		if !validAsset(name, ".png", ".jpg", ".jpeg", ".webp", ".ttf", ".otf") {
			return Pack{}, os.ErrPermission
		}
		f, info, e := openThemeRegular(dir, name, int64(maxAssetBytes))
		if e != nil {
			return Pack{}, e
		}
		f.Close()
		size := uint64(info.Size())
		if total > maxTotalBytes-size {
			return Pack{}, errors.New("theme assets exceed size limits")
		}
		total += size
		files[name] = &zip.File{FileHeader: zip.FileHeader{UncompressedSize64: size}}
	}
	return validate(manifest, theme, files)
}
func (m *Manager) List() ([]Pack, error) {
	entries, err := os.ReadDir(m.Root)
	if os.IsNotExist(err) {
		return []Pack{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := []Pack{}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p, err := m.Lookup(e.Name())
		if err == nil {
			result = append(result, p)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}
func (m *Manager) Remove(id string) error {
	if !themeID.MatchString(id) || len(id) > 100 || builtins[id] {
		return os.ErrNotExist
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	base, err := os.OpenRoot(m.Root)
	if err != nil {
		return err
	}
	defer base.Close()
	child, err := openThemeChild(base, id)
	if err != nil {
		return err
	}
	info, err := child.Stat(".")
	child.Close()
	if err != nil {
		return err
	}
	current, err := base.Lstat(id)
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) || !current.IsDir() {
		return os.ErrPermission
	}
	return base.RemoveAll(id)
}

// OpenAsset returns an already verified file handle. Serve it directly,
// rather than reopening an absolute path after validation.
func (m *Manager) OpenAsset(id, asset string) (*os.File, os.FileInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	dir, err := m.openTheme(id)
	if err != nil {
		return nil, nil, err
	}
	defer dir.Close()
	p, err := lookupThemeAt(dir, id)
	if err != nil {
		return nil, nil, err
	}
	available := map[string]bool{}
	for _, x := range append(imagePaths(p.Assets.ThemeImages, p.Night), p.Preview, p.Assets.Font, p.Assets.Splash) {
		if x != "" {
			available[x] = true
		}
	}
	for _, file := range p.Icons {
		available[file] = true
	}
	for _, d := range p.Decorations {
		if d.Type == "image" {
			available[d.Asset] = true
		}
	}
	if !available[asset] {
		return nil, nil, os.ErrNotExist
	}
	return openThemeRegular(dir, asset, int64(maxAssetBytes))
}

// Asset is retained for path-based metadata callers. Runtime HTTP serving
// must use OpenAsset and the returned handle instead.
func (m *Manager) Asset(id, asset string) (string, error) {
	f, _, err := m.OpenAsset(id, asset)
	if err != nil {
		return "", err
	}
	f.Close()
	return filepath.Join(m.Root, id, filepath.FromSlash(asset)), nil
}
