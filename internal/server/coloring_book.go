package server

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

const (
	defaultColoringPagesDir = "/srv/mupibox/coloringpages"
	maxColoringPageBytes    = 32 << 20
	maxColoringPagePixels   = 20_000_000
	// Rendered line art is cached (bounded) because rendering decodes the full
	// source and walks every pixel, which takes seconds on a Raspberry Pi.
	maxLineArtCacheEntries = 4
	maxLineArtCacheBytes   = 12 << 20
)

type lineArtCacheEntry struct {
	key  string
	data []byte
}

// lineArtRenderer serializes renders (one decoded image in memory at a time)
// and keeps a small LRU of finished PNGs.
type lineArtRenderer struct {
	renderMu sync.Mutex
	mu       sync.Mutex
	entries  []lineArtCacheEntry // oldest first
}

var coloringLineArt lineArtRenderer

func (c *lineArtRenderer) lookup(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, entry := range c.entries {
		if entry.key == key {
			c.entries = append(append(c.entries[:i:i], c.entries[i+1:]...), entry)
			return entry.data, true
		}
	}
	return nil, false
}

func (c *lineArtRenderer) store(key string, data []byte) {
	if len(data) > maxLineArtCacheBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = append(c.entries, lineArtCacheEntry{key: key, data: data})
	total := 0
	for _, entry := range c.entries {
		total += len(entry.data)
	}
	for len(c.entries) > maxLineArtCacheEntries || (total > maxLineArtCacheBytes && len(c.entries) > 1) {
		total -= len(c.entries[0].data)
		c.entries = c.entries[1:]
	}
}

func (c *lineArtRenderer) render(path string, info os.FileInfo) ([]byte, error) {
	key := fmt.Sprintf("%s|%d|%d", path, info.ModTime().UnixNano(), info.Size())
	if data, ok := c.lookup(key); ok {
		return data, nil
	}
	c.renderMu.Lock()
	defer c.renderMu.Unlock()
	if data, ok := c.lookup(key); ok {
		return data, nil
	}
	var buf bytes.Buffer
	if err := renderColoringLineArt(&buf, path); err != nil {
		return nil, err
	}
	c.store(key, buf.Bytes())
	return buf.Bytes(), nil
}

type coloringBookTemplate struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Cover    string `json:"cover"`
	LineArt  string `json:"lineart"`
	Filename string `json:"filename"`
}

func (a *API) coloringBookEnabled() bool {
	if a == nil || a.Store == nil {
		return false
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	return err == nil && ok && settings.Services.ColoringBook.Enabled
}

func (a *API) coloringPagesDir() string {
	if a != nil {
		if dir := strings.TrimSpace(a.ColoringPagesDir); dir != "" {
			return filepath.Clean(dir)
		}
		if music := strings.TrimSpace(a.MusicDir); music != "" {
			return filepath.Join(filepath.Dir(filepath.Clean(music)), "coloringpages")
		}
	}
	return defaultColoringPagesDir
}

func coloringPageSupported(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg":
		return true
	default:
		return false
	}
}

func coloringPageTitle(name string) string {
	base := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	base = strings.NewReplacer("_", " ", "-", " ").Replace(base)
	title := strings.Join(strings.Fields(base), " ")
	if title == "" {
		return "Ausmalbild"
	}
	runes := []rune(title)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func validColoringPageImage(path string, info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxColoringPageBytes {
		return false
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	cfg, _, err := image.DecodeConfig(file)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return false
	}
	return int64(cfg.Width)*int64(cfg.Height) <= maxColoringPagePixels
}

func (a *API) coloringPageFile(name string) (string, os.FileInfo, bool) {
	name = strings.TrimSpace(name)
	if name == "" || filepath.Base(name) != name || strings.ContainsAny(name, "/\\") || !coloringPageSupported(name) {
		return "", nil, false
	}
	path := filepath.Join(a.coloringPagesDir(), name)
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !validColoringPageImage(path, info) {
		return "", nil, false
	}
	return path, info, true
}

func (a *API) coloringBookTemplates() ([]coloringBookTemplate, error) {
	dir := a.coloringPagesDir()
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []coloringBookTemplate{}, nil
	}
	if err != nil {
		return nil, err
	}

	templates := make([]coloringBookTemplate, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		// coloring.png is the user-replaceable generic cover asset. Keep it in
		// the Samba-visible coloringpages folder for easy replacement, but do
		// not offer it as an actual coloring template.
		if strings.EqualFold(name, "coloring.png") {
			continue
		}
		if entry.IsDir() || strings.HasPrefix(name, ".") || !coloringPageSupported(name) || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		path, info, ok := a.coloringPageFile(name)
		if !ok || path == "" {
			continue
		}
		version := "?v=" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
		escaped := url.PathEscape(name)
		templates = append(templates, coloringBookTemplate{
			ID:       "page:" + name,
			Title:    coloringPageTitle(name),
			Cover:    "/api/coloring-book/page/" + escaped + version,
			LineArt:  "/api/coloring-book/lineart/" + escaped + version,
			Filename: name,
		})
	}

	sort.SliceStable(templates, func(i, j int) bool {
		return strings.ToLower(templates[i].Title) < strings.ToLower(templates[j].Title)
	})
	return templates, nil
}

func renderColoringLineArt(w io.Writer, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	source, _, err := image.Decode(file)
	if err != nil {
		return err
	}
	bounds := source.Bounds()
	if int64(bounds.Dx())*int64(bounds.Dy()) > maxColoringPagePixels {
		return fmt.Errorf("coloring page is too large")
	}

	// User-supplied coloring pages are commonly ordinary opaque white PNG/JPEG
	// files. The paint canvas intentionally sits below the line art so the black
	// outlines stay crisp while children color underneath them. Convert white to
	// transparency on the fly, preserving dark contours as an alpha-only black
	// overlay. The source file itself is never modified.
	lineArt := image.NewNRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r16, g16, b16, a16 := source.At(x, y).RGBA()
			r8, g8, b8 := int(r16>>8), int(g16>>8), int(b16>>8)
			darkness := 255 - min(r8, min(g8, b8))
			alpha := darkness * 4
			if darkness <= 2 {
				alpha = 0
			} else if alpha > 255 {
				alpha = 255
			}
			alpha = alpha * int(a16>>8) / 255
			lineArt.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: uint8(alpha)})
		}
	}

	return png.Encode(w, lineArt)
}

func (a *API) registerColoringBookRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/coloring-book/templates", func(w http.ResponseWriter, r *http.Request) {
		if !a.coloringBookEnabled() {
			http.NotFound(w, r)
			return
		}
		templates, err := a.coloringBookTemplates()
		if err != nil {
			problem(w, http.StatusInternalServerError, fmt.Errorf("list coloring pages: %w", err))
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"directory": filepath.Base(a.coloringPagesDir()),
			"templates": templates,
		})
	})

	mux.HandleFunc("GET /api/coloring-book/page/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !a.coloringBookEnabled() {
			http.NotFound(w, r)
			return
		}
		path, _, ok := a.coloringPageFile(r.PathValue("name"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		// Template URLs include the file mtime as a query token, so a replaced
		// image with the same filename gets a fresh QML cache key automatically.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeFile(w, r, path)
	})

	mux.HandleFunc("GET /api/coloring-book/lineart/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !a.coloringBookEnabled() {
			http.NotFound(w, r)
			return
		}
		path, info, ok := a.coloringPageFile(r.PathValue("name"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		data, err := coloringLineArt.render(path, info)
		if err != nil {
			problem(w, http.StatusUnprocessableEntity, fmt.Errorf("render coloring page: %w", err))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = w.Write(data)
	})
}

func (a *API) coloringBookItemsForRow(row HomeRowConfig) []HomeItem {
	if !a.coloringBookEnabled() {
		return []HomeItem{}
	}
	titles := map[string]string{
		"de": "Malbuch", "en": "Coloring Book", "nl": "Kleurboek", "fr": "Coloriage",
		"es": "Libro para colorear", "it": "Album da colorare", "sv": "Målarbok",
	}
	subtitles := map[string]string{
		"de": "Freies Malen & MuPi-Ausmalbilder",
		"en": "Free drawing & MuPi coloring pages",
		"nl": "Vrij tekenen & MuPi-kleurplaten",
		"fr": "Dessin libre & coloriages MuPi",
		"es": "Dibujo libre y dibujos MuPi",
		"it": "Disegno libero e pagine MuPi",
		"sv": "Fri målning & MuPi-målarbilder",
	}
	language := strings.ToLower(strings.TrimSpace(a.boxLanguage()))
	title := titles[language]
	if title == "" {
		title = titles["en"]
	}
	subtitle := subtitles[language]
	if subtitle == "" {
		subtitle = subtitles["en"]
	}
	return []HomeItem{{
		ID:           "coloring-book-" + row.ID,
		Kind:         "coloring-book-app",
		Title:        title,
		Subtitle:     subtitle,
		Cover:        "/coloring-book-cover.png",
		Provider:     "coloring-book",
		Capabilities: CapabilitiesForKind("coloring-book-app"),
	}}
}
