package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var coloringPluginJob = make(chan struct{}, 1)

func validPluginColoringName(name string) bool {
	return name != "" && len(name) <= 180 && filepath.Base(name) == name && !strings.ContainsAny(name, "/\\") &&
		!strings.HasPrefix(name, ".") && !strings.EqualFold(name, "coloring.png") && coloringPageSupported(name)
}

// Only the administrator's existing coloringpages folder is exposed, never
// arbitrary app-provided paths or the user's media library.
func (a *API) pluginColoringPages(w http.ResponseWriter, r *http.Request, method string, payload json.RawMessage) {
	w.Header().Set("Cache-Control", "no-store")
	root, err := os.OpenRoot(a.coloringPagesDir())
	if err != nil {
		if method == "coloring.list" && os.IsNotExist(err) {
			jsonResponse(w, 200, map[string]any{"pages": []any{}})
			return
		}
		problem(w, 404, errors.New("coloring pages unavailable"))
		return
	}
	defer root.Close()
	if method == "coloring.list" {
		dir, err := root.Open(".")
		if err != nil {
			problem(w, 503, errors.New("coloring pages unavailable"))
			return
		}
		defer dir.Close()
		entries, err := dir.ReadDir(512)
		if err != nil && err != io.EOF {
			problem(w, 503, errors.New("coloring pages unavailable"))
			return
		}
		pages := make([]map[string]string, 0, 128)
		for _, e := range entries {
			if len(pages) >= 128 {
				break
			}
			if e.Type().IsRegular() && validPluginColoringName(e.Name()) {
				pages = append(pages, map[string]string{"id": e.Name(), "title": coloringPageTitle(e.Name())})
			}
		}
		jsonResponse(w, 200, map[string]any{"pages": pages})
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	var extra any
	if dec.Decode(&req) != nil || !validPluginColoringName(req.ID) || dec.Decode(&extra) != io.EOF {
		problem(w, 400, errors.New("invalid coloring page ID"))
		return
	}
	select {
	case coloringPluginJob <- struct{}{}:
		defer func() { <-coloringPluginJob }()
	default:
		problem(w, 429, errors.New("coloring page busy"))
		return
	}
	// O_NOFOLLOW prevents even an in-root symlink from selecting another file.
	f, err := root.OpenFile(req.ID, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		problem(w, 404, errors.New("coloring page unavailable"))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	const maxBytes = maxColoringPageBytes
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxBytes {
		problem(w, 422, errors.New("unsupported coloring page"))
		return
	}
	// Decode configuration and image from the same immutable, bounded bytes.
	// The Samba user may replace or modify the source concurrently.
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(raw) > maxBytes {
		problem(w, 422, errors.New("unsupported coloring page"))
		return
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") || cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > maxColoringPagePixels {
		problem(w, 422, errors.New("unsupported coloring page"))
		return
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		problem(w, 422, errors.New("unsupported coloring page"))
		return
	}
	b := src.Bounds()
	width, height := b.Dx(), b.Dy()
	if width > 1024 || height > 768 {
		scale := min(1024.0/float64(width), 768.0/float64(height))
		width, height = max(1, int(float64(width)*scale)), max(1, int(float64(height)*scale))
	}
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			c := color.NRGBAModel.Convert(src.At(b.Min.X+x*b.Dx()/width, b.Min.Y+y*b.Dy()/height)).(color.NRGBA)
			dark := 255 - int(min(c.R, min(c.G, c.B)))
			if dark <= 2 {
				dark = 0
			}
			alpha := min(255, dark*4) * int(c.A) / 255
			dst.SetNRGBA(x, y, color.NRGBA{A: uint8(alpha)})
		}
	}
	var out bytes.Buffer
	if png.Encode(&out, dst) != nil {
		problem(w, 422, errors.New("coloring page encoding failed"))
		return
	}
	jsonResponse(w, 200, map[string]string{"image": "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes())})
}
