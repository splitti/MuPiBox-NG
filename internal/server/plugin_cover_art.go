package server

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
)

// One bounded decode job at a time on the appliance. No client-supplied paths,
// URLs, IDs or image parameters; never contact a provider or scan NAS media.
var pluginCoverJob = make(chan struct{}, 1)

type coverCandidate struct{ root, name string }

func (a *API) pluginCoverSample(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	select {
	case pluginCoverJob <- struct{}{}:
		defer func() { <-pluginCoverJob }()
	default:
		problem(w, http.StatusTooManyRequests, errors.New("cover sampling busy"))
		return
	}
	var candidates []coverCandidate
	if lib := a.librarySnapshot(); lib != nil && lib.Root != "" {
		for _, f := range lib.Folders {
			if f.Source != "" && f.Source != "local" {
				continue
			}
			if f.ID == "" || f.Cover != "/api/cover/"+f.ID {
				continue
			}
			p := f.CoverPath
			if p == "" {
				p = f.EmbeddedCoverPath
			}
			rel, err := filepath.Rel(lib.Root, p)
			if err == nil && filepath.IsLocal(rel) {
				candidates = append(candidates, coverCandidate{lib.Root, rel})
			}
		}
	}
	if a.ArtworkCache != nil && a.ArtworkCache.Dir != "" {
		for _, c := range cachedCoverMemoryCards(a.ArtworkCache.Dir) {
			candidates = append(candidates, coverCandidate{a.ArtworkCache.Dir, filepath.Base(c.Cover)})
		}
	}
	rand.Shuffle(len(candidates), func(i, j int) { candidates[i], candidates[j] = candidates[j], candidates[i] })
	result := make([]string, 0, 8)
	seen := map[string]bool{}
	for i, c := range candidates {
		if i >= 32 || len(result) >= 8 || r.Context().Err() != nil {
			break
		}
		data := coverThumbnail(c)
		if data != "" && !seen[data] {
			seen[data] = true
			result = append(result, data)
		}
	}
	jsonResponse(w, http.StatusOK, map[string]any{"images": result})
}

func coverThumbnail(c coverCandidate) string {
	root, err := os.OpenRoot(c.root)
	if err != nil {
		return ""
	}
	defer root.Close()
	f, err := root.OpenFile(c.name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	const maxFile = 4 << 20
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxFile {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || len(raw) > maxFile {
		return ""
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 || int64(cfg.Width)*int64(cfg.Height) > 4_000_000 {
		return ""
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	b := src.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 {
		return ""
	}
	// Re-encode tiny RGB thumbnails; strips metadata and original filenames.
	const size = 160
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			rr, gg, bb, _ := src.At(b.Min.X+x*b.Dx()/size, b.Min.Y+y*b.Dy()/size).RGBA()
			dst.SetRGBA(x, y, color.RGBA{uint8(rr >> 8), uint8(gg >> 8), uint8(bb >> 8), 255})
		}
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, dst, &jpeg.Options{Quality: 78}) != nil {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(out.Bytes())
}
