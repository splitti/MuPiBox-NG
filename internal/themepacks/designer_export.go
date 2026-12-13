package themepacks

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"sort"
	"strings"
)

// DesignerExportRequest is data-only: no script, QML, CSS, arbitrary paths,
// or filesystem references can be carried by the browser into the package.
type DesignerExportRequest struct {
	Night       *NightVariant             `json:"night,omitempty"`
	ID          string                    `json:"id"`
	Name        string                    `json:"name"`
	Version     string                    `json:"version"`
	Extends     string                    `json:"extends"`
	Author      string                    `json:"author,omitempty"`
	Description string                    `json:"description,omitempty"`
	License     string                    `json:"license,omitempty"`
	Tokens      map[string]any            `json:"tokens"`
	Components  map[string]map[string]any `json:"components,omitempty"`
	Decorations []Decoration              `json:"decorations,omitempty"`
	Icons       map[string]string         `json:"icons,omitempty"`
	Visuals     map[string]ElementStyle   `json:"visuals,omitempty"`
	ColorAlphas map[string]float64        `json:"colorAlphas,omitempty"`
	Assets      Assets                    `json:"assets,omitempty"`
	Files       map[string]string         `json:"files,omitempty"` // base64 for approved raster assets
}

func rasterSignature(name string, data []byte) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".png":
		return len(data) >= 8 && bytes.Equal(data[:8], []byte{137, 80, 78, 71, 13, 10, 26, 10})
	case ".jpg", ".jpeg":
		return len(data) >= 3 && bytes.Equal(data[:3], []byte{255, 216, 255})
	case ".webp":
		return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
	default:
		return false
	}
}

// ExportDesignerTheme validates every byte against the same host contract
// used for installed .mupitheme files. No installation takes place.
func ExportDesignerTheme(req DesignerExportRequest) ([]byte, error) {
	if len(req.Files) > 20 {
		return nil, errors.New("too many designer files")
	}
	theme := Theme{
		Night: req.Night, Tokens: req.Tokens, Components: req.Components,
		Decorations: req.Decorations, Icons: req.Icons, Assets: req.Assets, Visuals: req.Visuals, ColorAlphas: req.ColorAlphas,
	}
	manifest := Manifest{APIVersion: "1", Kind: "theme", ID: strings.TrimSpace(req.ID),
		Name: strings.TrimSpace(req.Name), Version: strings.TrimSpace(req.Version),
		Extends: req.Extends, Theme: "theme.json", Author: req.Author, Description: req.Description, License: req.License}
	if manifest.Version == "" {
		manifest.Version = "1.0.0"
	}
	references := map[string]bool{}
	for _, v := range append(imagePaths(req.Assets.ThemeImages, req.Night), req.Assets.Splash) {
		if v != "" {
			references[v] = true
		}
	}
	// Font binaries are deliberately not accepted in browser designer uploads.
	if req.Assets.Font != "" {
		return nil, errors.New("designer fonts must use a bundled family")
	}
	for _, v := range req.Icons {
		references[v] = true
	}
	for _, d := range req.Decorations {
		if d.Type == "image" {
			references[d.Asset] = true
		}
	}
	var total int
	decoded := map[string][]byte{}
	for name, encoded := range req.Files {
		if !references[name] || !validAsset(name, ".png", ".jpg", ".jpeg", ".webp") {
			return nil, fmt.Errorf("unreferenced or unsafe designer asset: %q", name)
		}
		if len(encoded) > 6<<20 {
			return nil, errors.New("designer image too large")
		}
		raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || !rasterSignature(name, raw) {
			return nil, fmt.Errorf("invalid raster data for %q", name)
		}
		total += len(raw)
		if total > 10<<20 {
			return nil, errors.New("designer assets exceed 10 MiB")
		}
		decoded[name] = raw
	}
	for name := range references {
		if !validAsset(name, ".png", ".jpg", ".jpeg", ".webp") || len(decoded[name]) == 0 {
			return nil, fmt.Errorf("missing designer image %q", name)
		}
	}
	// Prevent speculative dangerous extensions, even before Inspect.
	for slot, name := range req.Icons {
		if !allowedIconSlots[slot] || !validAsset(name, ".png", ".webp") {
			return nil, errors.New("invalid designer icon slot or format")
		}
	}
	mbytes, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	tbytes, err := json.Marshal(theme)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name string, data []byte) error {
		w, err := z.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err = add("manifest.json", mbytes); err != nil {
		return nil, err
	}
	if err = add("theme.json", tbytes); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(decoded))
	for name := range decoded {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err = add(name, decoded[name]); err != nil {
			return nil, err
		}
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	if _, err = Inspect(buf.Bytes()); err != nil {
		return nil, fmt.Errorf("designer export failed validation: %w", err)
	}
	return buf.Bytes(), nil
}

// Help ensure the endpoint is never accidentally cached as a public asset.
func DesignerPackageHeaders(w http.ResponseWriter, id string) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.mupitheme"`, id))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

// ImportDesignerTheme inspects a third-party .mupitheme and returns an editable,
// data-only draft. Only referenced raster assets are included. Bundled foreign
// fonts cannot be edited by this lightweight browser designer.
func ImportDesignerTheme(blob []byte) (DesignerExportRequest, error) {
	validated, err := Inspect(blob)
	if err != nil {
		return DesignerExportRequest{}, err
	}
	if validated.Assets.Font != "" {
		return DesignerExportRequest{}, errors.New("themes with embedded font binaries are not editable in the browser designer")
	}
	zr, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil {
		return DesignerExportRequest{}, err
	}
	var theme Theme
	for _, file := range zr.File {
		if file.Name != "theme.json" {
			continue
		}
		handle, openErr := file.Open()
		if openErr != nil {
			return DesignerExportRequest{}, openErr
		}
		raw, readErr := io.ReadAll(io.LimitReader(handle, 1<<20))
		handle.Close()
		if readErr != nil {
			return DesignerExportRequest{}, readErr
		}
		if err = json.Unmarshal(raw, &theme); err != nil {
			return DesignerExportRequest{}, err
		}
		break
	}
	referenced := map[string]bool{}
	for _, name := range append(imagePaths(theme.Assets.ThemeImages, theme.Night), theme.Assets.Splash) {
		if name != "" {
			referenced[name] = true
		}
	}
	for _, name := range theme.Icons {
		referenced[name] = true
	}
	for _, layer := range theme.Decorations {
		if layer.Type == "image" {
			referenced[layer.Asset] = true
		}
	}
	assets := map[string]string{}
	var total int
	for _, f := range zr.File {
		if !referenced[f.Name] {
			continue
		}
		if f.UncompressedSize64 > 3<<20 {
			return DesignerExportRequest{}, fmt.Errorf("image exceeds designer size limit: %s", f.Name)
		}
		rc, openErr := f.Open()
		if openErr != nil {
			return DesignerExportRequest{}, openErr
		}
		raw, readErr := io.ReadAll(io.LimitReader(rc, 3<<20+1))
		rc.Close()
		if readErr != nil {
			return DesignerExportRequest{}, readErr
		}
		if !rasterSignature(f.Name, raw) {
			return DesignerExportRequest{}, fmt.Errorf("unsupported or invalid image %q", f.Name)
		}
		total += len(raw)
		if total > 10<<20 {
			return DesignerExportRequest{}, errors.New("designer images exceed 10 MiB")
		}
		assets[f.Name] = base64.StdEncoding.EncodeToString(raw)
	}
	if len(assets) != len(referenced) {
		return DesignerExportRequest{}, errors.New("referenced image missing in archive")
	}
	return DesignerExportRequest{
		ID: validated.ID, Name: validated.Name, Version: validated.Version, Extends: validated.Extends,
		Author: validated.Author, Description: validated.Description, License: validated.License,
		Night: theme.Night, Tokens: theme.Tokens, Components: theme.Components, Assets: theme.Assets,
		Decorations: theme.Decorations, Icons: theme.Icons, Visuals: theme.Visuals, ColorAlphas: theme.ColorAlphas, Files: assets,
	}, nil
}
