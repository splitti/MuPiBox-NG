// Package retroskin keeps the one classic Winamp 2 skin (.wsz) the parents
// uploaded. Only bitmaps the display draws and the playlist colours are taken
// from the archive; no skin is shipped with the box.
//
// The file format and the set of pictures follow the Classic MuPiBox
// (MIT, Copyright MuPiBox.de).
package retroskin

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	MaxUpload  = 8 << 20
	maxEntries = 600
	maxFile    = 4 << 20
	maxTotal   = 16 << 20
	maxSide    = 2048
)

var errNoSkin = errors.New("not a classic Winamp skin (.wsz)")

var pictures = map[string]bool{
	"main.bmp": true, "cbuttons.bmp": true, "titlebar.bmp": true, "shufrep.bmp": true,
	"numbers.bmp": true, "nums_ex.bmp": true, "playpaus.bmp": true, "posbar.bmp": true,
	"volume.bmp": true,
}

// Playlist are the colours of pledit.txt.
type Playlist struct {
	Normal     string `json:"normal"`
	Current    string `json:"current"`
	Background string `json:"background"`
	Selected   string `json:"selected"`
}

type Meta struct {
	Name     string            `json:"name"`
	Version  int64             `json:"version"`
	Files    map[string][2]int `json:"files"`
	Playlist Playlist          `json:"playlist"`
}

// Has reports whether the installed skin brought this picture.
func (m Meta) Has(name string) bool { _, ok := m.Files[name]; return ok }

func bitmapSize(b []byte) ([2]int, bool) {
	if len(b) < 26 || b[0] != 'B' || b[1] != 'M' {
		return [2]int{}, false
	}
	w := int(int32(binary.LittleEndian.Uint32(b[18:])))
	h := int(int32(binary.LittleEndian.Uint32(b[22:])))
	if h < 0 {
		h = -h
	}
	return [2]int{w, h}, w > 0 && h > 0 && w <= maxSide && h <= maxSide
}

var colourLine = regexp.MustCompile(`(?mi)^\s*(Normal|Current|NormalBG|SelectedBG)\s*=\s*#?([0-9a-f]{6})\s*$`)

func playlistColours(text []byte) Playlist {
	p := Playlist{Normal: "#00FF00", Current: "#FFFFFF", Background: "#000000", Selected: "#0000C6"}
	for _, m := range colourLine.FindAllSubmatch(text, -1) {
		colour := "#" + strings.ToUpper(string(m[2]))
		switch strings.ToLower(string(m[1])) {
		case "normal":
			p.Normal = colour
		case "current":
			p.Current = colour
		case "normalbg":
			p.Background = colour
		case "selectedbg":
			p.Selected = colour
		}
	}
	return p
}

// parse returns the files worth keeping. Sizes are counted from what really
// unpacks, not from what the archive claims.
func parse(blob []byte) (map[string][]byte, Meta, error) {
	meta := Meta{Files: map[string][2]int{}, Playlist: playlistColours(nil)}
	if len(blob) > MaxUpload {
		return nil, meta, errNoSkin
	}
	archive, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil || len(archive.File) > maxEntries {
		return nil, meta, errNoSkin
	}
	files := map[string][]byte{}
	total := 0
	for _, entry := range archive.File {
		// Some skins keep everything in a folder: only the file name counts,
		// so nothing from the archive ever becomes a path.
		name := strings.ToLower(path.Base(strings.ReplaceAll(entry.Name, `\`, "/")))
		if !pictures[name] && name != "pledit.txt" {
			continue
		}
		rc, err := entry.Open()
		if err != nil {
			return nil, meta, errNoSkin
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxFile+1))
		rc.Close()
		total += len(data)
		if err != nil || len(data) > maxFile || total > maxTotal {
			return nil, meta, errNoSkin
		}
		if name == "pledit.txt" {
			meta.Playlist = playlistColours(data)
			continue
		}
		if size, ok := bitmapSize(data); ok {
			files[name] = data
			meta.Files[name] = size
		}
	}
	if !meta.Has("main.bmp") || !meta.Has("cbuttons.bmp") {
		return nil, meta, errNoSkin
	}
	return files, meta, nil
}

// Install replaces the skin in dir. The display never sees half of one.
func Install(dir, name string, blob []byte) (Meta, error) {
	files, meta, err := parse(blob)
	if err != nil {
		return Meta{}, err
	}
	meta.Name = strings.TrimSpace(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
	if r := []rune(meta.Name); len(r) > 60 {
		meta.Name = string(r[:60])
	}
	meta.Version = time.Now().UnixNano()
	if err := os.MkdirAll(filepath.Dir(dir), 0750); err != nil {
		return Meta{}, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dir), ".retro-skin-*")
	if err != nil {
		return Meta{}, err
	}
	defer os.RemoveAll(stage)
	for file, data := range files {
		if err := os.WriteFile(filepath.Join(stage, file), data, 0640); err != nil {
			return Meta{}, err
		}
	}
	description, err := json.Marshal(meta)
	if err != nil {
		return Meta{}, err
	}
	if err := os.WriteFile(filepath.Join(stage, "skin.json"), description, 0640); err != nil {
		return Meta{}, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return Meta{}, err
	}
	return meta, os.Rename(stage, dir)
}

// Load returns the installed skin, if there is a complete one.
func Load(dir string) (Meta, bool) {
	var meta Meta
	description, err := os.ReadFile(filepath.Join(dir, "skin.json"))
	if err != nil || json.Unmarshal(description, &meta) != nil || !meta.Has("main.bmp") {
		return Meta{}, false
	}
	return meta, true
}

func Remove(dir string) error { return os.RemoveAll(dir) }
