package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	splashDesignerVersion = 1
	splashCanvasWidth     = 800
	splashCanvasHeight    = 480
)

type splashDesignerBackground struct {
	Source     string `json:"source"` // theme|template|upload
	TemplateID string `json:"template_id,omitempty"`
}

type splashDesignerText struct {
	Enabled bool   `json:"enabled"`
	Text    string `json:"text"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Font    string `json:"font"`
	Size    int    `json:"size"`
	Color   string `json:"color"`
	Align   string `json:"align"`
	Bold    bool   `json:"bold"`
	Italic  bool   `json:"italic"`
	Shadow  bool   `json:"shadow"`
	Outline bool   `json:"outline"`
}

type splashDesignerConfig struct {
	Version    int                      `json:"version"`
	Background splashDesignerBackground `json:"background"`
	Texts      []splashDesignerText     `json:"texts"`
}

type splashDesignerTemplate struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url"`
}

type splashDesignerFont struct {
	ID     string `json:"id"`
	Family string `json:"family"`
	URL    string `json:"url"`
}

type splashDesignerResponse struct {
	Config           splashDesignerConfig     `json:"config"`
	Templates        []splashDesignerTemplate `json:"templates"`
	Fonts            []splashDesignerFont     `json:"fonts"`
	CurrentTheme     string                   `json:"current_theme"`
	BackgroundExists bool                     `json:"background_exists"`
	BackgroundURL    string                   `json:"background_url,omitempty"`
}

type appBackgroundResponse struct {
	Backgrounds  []splashDesignerTemplate `json:"backgrounds"`
	CustomExists bool                     `json:"custom_exists"`
	CustomURL    string                   `json:"custom_url,omitempty"`
}

var splashDesignerTemplateIDs = []string{
	"modern-dark",
	"pulse",
	"arcade-8bit",
	"block-world",
	"mupi-kids",
	"ark-storybook",
	"space",
	"magic",
	"dino",
	"neon-arcade",
	"neon-grid",
	"neon-grid-red",
	"lcars",
	"dreamy-pastel",
	"kawaii-pop",
	"fairy-garden",
	"moonwalk",
	"web-hero",
	"night-guardian",
	"football",
	"classic",
}

var splashDesignerFonts = []struct {
	ID     string
	Family string
	File   string
}{
	{ID: "comic-neue", Family: "Comic Neue", File: "fonts/ComicNeue-Bold.ttf"},
	{ID: "bubblegum-sans", Family: "Bubblegum Sans", File: "fonts/BubblegumSans-Regular.ttf"},
	{ID: "sniglet", Family: "Sniglet", File: "fonts/Sniglet-Regular.ttf"},
	{ID: "patrick-hand", Family: "Patrick Hand", File: "fonts/PatrickHand-Regular.ttf"},
	{ID: "kalam", Family: "Kalam", File: "fonts/Kalam-Bold.ttf"},
	{ID: "caveat", Family: "Caveat", File: "fonts/Caveat-Variable.ttf"},
	{ID: "dancing-script", Family: "Dancing Script", File: "fonts/DancingScript-Variable.ttf"},
	{ID: "pacifico", Family: "Pacifico", File: "fonts/Pacifico-Regular.ttf"},
	{ID: "great-vibes", Family: "Great Vibes", File: "fonts/GreatVibes-Regular.ttf"},
	{ID: "almendra", Family: "Almendra", File: "fonts/Almendra-Bold.ttf"},
	{ID: "marcellus", Family: "Marcellus", File: "fonts/Marcellus-Regular.ttf"},
	{ID: "bebas-neue", Family: "Bebas Neue", File: "fonts/BebasNeue-Regular.ttf"},
	{ID: "rajdhani", Family: "Rajdhani", File: "fonts/Rajdhani-SemiBold.ttf"},
	{ID: "chakra-petch", Family: "Chakra Petch", File: "fonts/ChakraPetch-Medium.ttf"},
	{ID: "audiowide", Family: "Audiowide", File: "fonts/Audiowide-Regular.ttf"},
	{ID: "silkscreen", Family: "Silkscreen", File: "fonts/Silkscreen-Regular.ttf"},
	{ID: "press-start-2p", Family: "Press Start 2P", File: "PressStart2P-Regular.ttf"},
}

func defaultSplashDesignerConfig() splashDesignerConfig {
	return splashDesignerConfig{
		Version:    splashDesignerVersion,
		Background: splashDesignerBackground{Source: "theme"},
		Texts: []splashDesignerText{
			{Enabled: true, X: 400, Y: 170, Font: "comic-neue", Size: 54, Color: "#ffffff", Align: "center", Bold: true, Shadow: true, Outline: true},
			{Enabled: false, X: 400, Y: 260, Font: "bubblegum-sans", Size: 38, Color: "#ffffff", Align: "center", Shadow: true},
			{Enabled: false, X: 400, Y: 350, Font: "patrick-hand", Size: 32, Color: "#ffffff", Align: "center", Shadow: true},
		},
	}
}

func splashDesignerTemplateAllowed(id string) bool {
	if strings.HasPrefix(id, "gallery-") && len(id) == len("gallery-")+16 {
		return true
	}
	for _, candidate := range splashDesignerTemplateIDs {
		if id == candidate {
			return true
		}
	}
	return false
}

func splashDesignerGalleryID(filename string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(filename))
	return fmt.Sprintf("gallery-%016x", h.Sum64())
}

func splashDesignerGalleryName(filename string) string {
	ext := filepath.Ext(filename)
	name := strings.TrimSuffix(filename, ext)
	name = strings.NewReplacer("-", " ", "_", " ").Replace(name)
	words := strings.Fields(name)
	for i, word := range words {
		if word != "" {
			words[i] = strings.ToUpper(word[:1]) + word[1:]
		}
	}
	return strings.Join(words, " ")
}

func (a *API) splashDesignerGalleryTemplates() ([]splashDesignerTemplate, map[string]string) {
	dir := filepath.Join(a.SplashAssetsDir, "backgrounds")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, map[string]string{}
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})
	templates := make([]splashDesignerTemplate, 0, len(entries))
	paths := make(map[string]string, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" {
			continue
		}
		id := splashDesignerGalleryID(entry.Name())
		path := filepath.Join(dir, entry.Name())
		templates = append(templates, splashDesignerTemplate{
			ID:   id,
			Name: splashDesignerGalleryName(entry.Name()),
			URL:  "/api/admin/splash/template/" + id,
		})
		paths[id] = path
	}
	return templates, paths
}

func (a *API) splashDesignerTemplatePath(id string) (string, bool) {
	if splashDesignerTemplateAllowed(id) && !strings.HasPrefix(id, "gallery-") {
		path := filepath.Join(a.SplashAssetsDir, themeSplashAsset(id))
		if _, err := os.Stat(path); err == nil {
			return path, true
		}
		return "", false
	}
	_, paths := a.splashDesignerGalleryTemplates()
	path, ok := paths[id]
	return path, ok
}

func splashDesignerFontByID(id string) (family, file string, ok bool) {
	for _, font := range splashDesignerFonts {
		if id == font.ID {
			return font.Family, font.File, true
		}
	}
	return "", "", false
}

func validSplashDesignerColor(v string) bool {
	if len(v) != 7 || v[0] != '#' {
		return false
	}
	_, err := strconv.ParseUint(v[1:], 16, 24)
	return err == nil
}

func normalizeSplashDesignerConfig(v splashDesignerConfig) splashDesignerConfig {
	defaults := defaultSplashDesignerConfig()
	v.Version = splashDesignerVersion
	if v.Background.Source == "" {
		v.Background = defaults.Background
	}
	for len(v.Texts) < 3 {
		v.Texts = append(v.Texts, defaults.Texts[len(v.Texts)])
	}
	if len(v.Texts) > 3 {
		v.Texts = v.Texts[:3]
	}
	for i := range v.Texts {
		if strings.TrimSpace(v.Texts[i].Font) == "" {
			v.Texts[i].Font = defaults.Texts[i].Font
		}
		if v.Texts[i].Size == 0 {
			v.Texts[i].Size = defaults.Texts[i].Size
		}
		if strings.TrimSpace(v.Texts[i].Color) == "" {
			v.Texts[i].Color = defaults.Texts[i].Color
		}
		if strings.TrimSpace(v.Texts[i].Align) == "" {
			v.Texts[i].Align = defaults.Texts[i].Align
		}
	}
	return v
}

func validateSplashDesignerConfig(v splashDesignerConfig) error {
	switch v.Background.Source {
	case "theme", "upload":
	case "template":
		if !splashDesignerTemplateAllowed(v.Background.TemplateID) {
			return errors.New("unknown splash template")
		}
	default:
		return errors.New("background.source must be theme, template or upload")
	}
	if len(v.Texts) != 3 {
		return errors.New("splash designer requires exactly three text slots")
	}
	for i, text := range v.Texts {
		if len([]rune(text.Text)) > 180 {
			return fmt.Errorf("text %d is too long", i+1)
		}
		if text.X < 0 || text.X > splashCanvasWidth || text.Y < 0 || text.Y > splashCanvasHeight {
			return fmt.Errorf("text %d position is outside the canvas", i+1)
		}
		if _, _, ok := splashDesignerFontByID(text.Font); !ok {
			return fmt.Errorf("text %d uses an unknown font", i+1)
		}
		if text.Size < 12 || text.Size > 120 {
			return fmt.Errorf("text %d font size must be between 12 and 120", i+1)
		}
		if !validSplashDesignerColor(text.Color) {
			return fmt.Errorf("text %d color must be #RRGGBB", i+1)
		}
		switch text.Align {
		case "left", "center", "right":
		default:
			return fmt.Errorf("text %d alignment is invalid", i+1)
		}
	}
	return nil
}

func (a *API) splashDesignerConfigPath() string {
	return filepath.Join(a.SplashStateDir, "splash-designer.json")
}

func (a *API) splashDesignerBackgroundPath() string {
	return filepath.Join(a.SplashStateDir, "splash-designer-background.jpg")
}

func (a *API) appBackgroundCustomPath() string {
	return filepath.Join(a.SplashStateDir, "app-background-custom.jpg")
}

func (a *API) appBackgroundRevision() string {
	info, err := os.Stat(a.appBackgroundCustomPath())
	if err != nil {
		return ""
	}
	return strconv.FormatInt(info.ModTime().UnixNano(), 10)
}

func (a *API) appBackgroundPayload() appBackgroundResponse {
	backgrounds, _ := a.splashDesignerGalleryTemplates()
	_, err := os.Stat(a.appBackgroundCustomPath())
	customExists := err == nil
	result := appBackgroundResponse{Backgrounds: backgrounds, CustomExists: customExists}
	if customExists {
		result.CustomURL = "/api/background/custom"
	}
	return result
}

func (a *API) loadSplashDesignerConfig() (splashDesignerConfig, error) {
	config := defaultSplashDesignerConfig()
	raw, err := os.ReadFile(a.splashDesignerConfigPath())
	if errors.Is(err, os.ErrNotExist) {
		return config, nil
	}
	if err != nil {
		return config, err
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return defaultSplashDesignerConfig(), fmt.Errorf("decode splash designer state: %w", err)
	}
	config = normalizeSplashDesignerConfig(config)
	if err := validateSplashDesignerConfig(config); err != nil {
		return defaultSplashDesignerConfig(), fmt.Errorf("invalid splash designer state: %w", err)
	}
	if config.Background.Source == "template" && strings.HasPrefix(config.Background.TemplateID, "gallery-") {
		if _, ok := a.splashDesignerTemplatePath(config.Background.TemplateID); !ok {
			config.Background = splashDesignerBackground{Source: "theme"}
		}
	}
	return config, nil
}

func (a *API) saveSplashDesignerConfig(config splashDesignerConfig) error {
	if strings.TrimSpace(a.SplashStateDir) == "" {
		return errors.New("splash management unavailable")
	}
	config = normalizeSplashDesignerConfig(config)
	if err := validateSplashDesignerConfig(config); err != nil {
		return err
	}
	if config.Background.Source == "template" && strings.HasPrefix(config.Background.TemplateID, "gallery-") {
		if _, ok := a.splashDesignerTemplatePath(config.Background.TemplateID); !ok {
			return errors.New("unknown splash template")
		}
	}
	if err := os.MkdirAll(a.SplashStateDir, 0750); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	path := a.splashDesignerConfigPath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0640); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (a *API) splashDesignerPayload() (splashDesignerResponse, error) {
	if strings.TrimSpace(a.SplashStateDir) == "" || strings.TrimSpace(a.SplashAssetsDir) == "" {
		return splashDesignerResponse{}, errors.New("splash management unavailable")
	}
	config, err := a.loadSplashDesignerConfig()
	if err != nil {
		return splashDesignerResponse{}, err
	}
	currentTheme := "modern-dark"
	if a.Store != nil {
		if settings, ok, loadErr := a.Store.LoadBoxSettings(); loadErr == nil && ok && strings.TrimSpace(settings.Theme) != "" {
			currentTheme = settings.Theme
		}
	}
	templates := make([]splashDesignerTemplate, 0, len(splashDesignerTemplateIDs))
	for _, id := range splashDesignerTemplateIDs {
		templates = append(templates, splashDesignerTemplate{ID: id, URL: "/api/admin/splash/template/" + id})
	}
	galleryTemplates, _ := a.splashDesignerGalleryTemplates()
	templates = append(templates, galleryTemplates...)
	fonts := make([]splashDesignerFont, 0, len(splashDesignerFonts))
	for _, font := range splashDesignerFonts {
		fonts = append(fonts, splashDesignerFont{ID: font.ID, Family: font.Family, URL: "/api/admin/splash/font/" + font.ID})
	}
	_, statErr := os.Stat(a.splashDesignerBackgroundPath())
	backgroundExists := statErr == nil
	response := splashDesignerResponse{
		Config: config, Templates: templates, Fonts: fonts, CurrentTheme: currentTheme,
		BackgroundExists: backgroundExists,
	}
	if backgroundExists {
		response.BackgroundURL = "/api/admin/splash/designer/background"
	}
	return response, nil
}

func readSplashDesignerUpload(w http.ResponseWriter, r *http.Request, field string) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSplashUploadSize+1024*1024)
	if err := r.ParseMultipartForm(maxSplashUploadSize); err != nil {
		return nil, errors.New("invalid image upload")
	}
	file, _, err := r.FormFile(field)
	if err != nil {
		return nil, errors.New("image is missing")
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxSplashUploadSize+1))
	if err != nil || len(raw) > maxSplashUploadSize {
		return nil, errors.New("image is too large")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") {
		return nil, errors.New("image must be JPEG or PNG")
	}
	if cfg.Width < 320 || cfg.Height < 200 || cfg.Width > 7680 || cfg.Height > 4320 {
		return nil, errors.New("image dimensions are unsupported")
	}
	return raw, nil
}

// writeSplashDesignerJPEG replaces path only after the image was decoded
// and encoded completely; a rejected or failed upload leaves the existing
// file untouched.
func writeSplashDesignerJPEG(raw []byte, path string) error {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return errors.New("image could not be decoded")
	}
	release, err := beginImageDecode(raw, cfg, format)
	if err != nil {
		return err
	}
	defer release()
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return errors.New("image could not be decoded")
	}
	tmp := path + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0640)
	if err != nil {
		return err
	}
	encodeErr := jpeg.Encode(out, img, &jpeg.Options{Quality: 92})
	closeErr := out.Close()
	if encodeErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if encodeErr != nil {
			return encodeErr
		}
		return closeErr
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (a *API) registerSplashDesignerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/splash/designer", func(w http.ResponseWriter, r *http.Request) {
		payload, err := a.splashDesignerPayload()
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, payload)
	})
	mux.HandleFunc("PUT /api/admin/splash/designer", func(w http.ResponseWriter, r *http.Request) {
		var config splashDesignerConfig
		if err := decode(w, r, &config); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		config = normalizeSplashDesignerConfig(config)
		if config.Background.Source == "upload" {
			if _, err := os.Stat(a.splashDesignerBackgroundPath()); err != nil {
				problem(w, http.StatusBadRequest, errors.New("uploaded designer background is missing"))
				return
			}
		}
		if err := a.saveSplashDesignerConfig(config); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		payload, err := a.splashDesignerPayload()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, payload)
	})
	mux.HandleFunc("DELETE /api/admin/splash/designer", func(w http.ResponseWriter, r *http.Request) {
		_ = os.Remove(a.splashDesignerConfigPath())
		_ = os.Remove(a.splashDesignerBackgroundPath())
		payload, err := a.splashDesignerPayload()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, payload)
	})
	mux.HandleFunc("POST /api/admin/splash/designer/background", func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(a.SplashStateDir) == "" {
			problem(w, http.StatusServiceUnavailable, errors.New("splash management unavailable"))
			return
		}
		raw, err := readSplashDesignerUpload(w, r, "background")
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := os.MkdirAll(a.SplashStateDir, 0750); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if err := writeSplashDesignerJPEG(raw, a.splashDesignerBackgroundPath()); err != nil {
			if !imageUploadProblem(w, err) {
				problem(w, http.StatusInternalServerError, err)
			}
			return
		}
		config, err := a.loadSplashDesignerConfig()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		config.Background = splashDesignerBackground{Source: "upload"}
		if err := a.saveSplashDesignerConfig(config); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		payload, err := a.splashDesignerPayload()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, payload)
	})
	mux.HandleFunc("GET /api/admin/splash/designer/background", func(w http.ResponseWriter, r *http.Request) {
		path := a.splashDesignerBackgroundPath()
		if _, err := os.Stat(path); err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, path)
	})
	mux.HandleFunc("GET /api/admin/splash/template/{id}", func(w http.ResponseWriter, r *http.Request) {
		path, ok := a.splashDesignerTemplatePath(r.PathValue("id"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=3600")
		http.ServeFile(w, r, path)
	})
	mux.HandleFunc("GET /api/admin/backgrounds", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.appBackgroundPayload())
	})
	mux.HandleFunc("POST /api/admin/background/custom", func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(a.SplashStateDir) == "" {
			problem(w, http.StatusServiceUnavailable, errors.New("background management unavailable"))
			return
		}
		raw, err := readSplashDesignerUpload(w, r, "background")
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := os.MkdirAll(a.SplashStateDir, 0750); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if err := writeSplashDesignerJPEG(raw, a.appBackgroundCustomPath()); err != nil {
			if !imageUploadProblem(w, err) {
				problem(w, http.StatusInternalServerError, err)
			}
			return
		}
		jsonResponse(w, http.StatusOK, a.appBackgroundPayload())
	})
	mux.HandleFunc("DELETE /api/admin/background/custom", func(w http.ResponseWriter, r *http.Request) {
		if err := os.Remove(a.appBackgroundCustomPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if a.Store != nil {
			if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok && settings.Display.AppBackgroundSource == "custom" {
				settings.Display.AppBackgroundSource = "theme"
				settings.Display.AppBackgroundID = ""
				if saveErr := a.Store.SaveBoxSettings(settings); saveErr != nil {
					problem(w, http.StatusInternalServerError, saveErr)
					return
				}
			}
		}
		jsonResponse(w, http.StatusOK, a.appBackgroundPayload())
	})
	// Only the exact theme images referenced by ThemeDefs.js are exposed.
	// The touch runner cannot read arbitrary files from the Qt asset tree.
	mux.HandleFunc("GET /api/background/theme/{name}", func(w http.ResponseWriter, r *http.Request) {
		allowed := map[string]bool{
			"piratenbucht.png": true, "neon-grid-classic.png": true, "neon-grid-red.png": true,
		}
		name := r.PathValue("name")
		if !allowed[name] || strings.TrimSpace(a.SplashAssetsDir) == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=3600")
		http.ServeFile(w, r, filepath.Join(a.SplashAssetsDir, "backgrounds", name))
	})
	mux.HandleFunc("GET /api/background/custom", func(w http.ResponseWriter, r *http.Request) {
		path := a.appBackgroundCustomPath()
		if _, err := os.Stat(path); err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, path)
	})
	mux.HandleFunc("GET /api/background/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !strings.HasPrefix(id, "gallery-") {
			http.NotFound(w, r)
			return
		}
		_, paths := a.splashDesignerGalleryTemplates()
		path, ok := paths[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeFile(w, r, path)
	})
	mux.HandleFunc("GET /api/admin/splash/font/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, file, ok := splashDesignerFontByID(r.PathValue("id"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		path := filepath.Join(a.SplashAssetsDir, filepath.FromSlash(file))
		if _, err := os.Stat(path); err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "font/ttf")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeFile(w, r, path)
	})
}
