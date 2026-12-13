package themepacks

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"mupibox/internal/store"
)

// ExportCustomTheme converts a custom theme edited in Admin into a portable,
// importable .mupitheme archive. It exports only the current editor values;
// no credentials, player state, photos, or device-specific settings.
func ExportCustomTheme(id, name string, custom store.CustomThemeSettings) ([]byte, error) {
	id = strings.TrimSpace(id)
	name = strings.TrimSpace(name)
	if len(id) > 100 || !themeID.MatchString(id) || builtins[id] || len(name) == 0 || len(name) > 100 {
		return nil, fmt.Errorf("invalid community theme ID or display name")
	}
	// Only font families already available in NG's trusted font bundle.
	families := map[string]string{
		"dejavu-sans": "DejaVu Sans", "sniglet": "Sniglet",
		"comic-neue": "Comic Neue", "bubblegum-sans": "Bubblegum Sans",
		"patrick-hand": "Patrick Hand", "kalam": "Kalam",
		"caveat": "Caveat", "dancing-script": "Dancing Script",
		"pacifico": "Pacifico", "great-vibes": "Great Vibes",
		"almendra": "Almendra", "marcellus": "Marcellus",
		"bebas-neue": "Bebas Neue", "rajdhani": "Rajdhani",
		"chakra-petch": "Chakra Petch", "audiowide": "Audiowide",
		"silkscreen": "Silkscreen", "press-start-2p": "Press Start 2P",
	}
	family, exists := families[custom.Font]
	if !exists {
		return nil, fmt.Errorf("custom theme uses an unavailable font")
	}
	accentText := "#FFFFFF"
	var r, g, b int
	if _, err := fmt.Sscanf(custom.Accent, "#%02x%02x%02x", &r, &g, &b); err != nil {
		return nil, fmt.Errorf("invalid custom theme accent: %w", err)
	}
	if r*299+g*587+b*114 > 150000 {
		accentText = "#111111"
	}
	t := Theme{Tokens: map[string]any{
		"bg": custom.Background, "status": custom.Status, "panel": custom.Panel,
		"card": custom.Card, "text": custom.Text, "muted": custom.Muted,
		"heading": custom.Heading, "accent": custom.Accent,
		"accentPressed": custom.Accent2, "accentText": accentText,
		"accent2": custom.Accent2, "line": custom.Line, "focus": custom.Accent2,
		"statusAccent": custom.StatusAccent, "statusShape": custom.StatusShape,
		"statusShadow": custom.StatusShadow, "statusEdge": custom.Line,
		"player": custom.Panel, "playerEdge": custom.Accent2,
		"radius":            float64(custom.RadiusPercent) / 100,
		"statusAlpha":       float64(custom.StatusOpacityPct) / 100,
		"statusBorderWidth": float64(custom.StatusBorderWidth),
		"cardBorder":        float64(custom.BorderWidth),
		"font":              family,
	}}
	m := Manifest{
		APIVersion: "1", Kind: "theme", ID: id, Name: name,
		Version: "1.0.0", Extends: "modern-dark", Theme: "theme.json",
	}
	meta, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	appearance, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	zw := zip.NewWriter(&buffer)
	for _, entry := range []struct {
		name    string
		content []byte
	}{
		{"manifest.json", meta}, {"theme.json", appearance},
	} {
		f, err := zw.Create(entry.name)
		if err != nil {
			return nil, err
		}
		if _, err := f.Write(entry.content); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	p, err := Inspect(buffer.Bytes())
	if err != nil {
		return nil, fmt.Errorf("theme export validation failed: %w", err)
	}
	if p.ID != id || p.Name != name {
		return nil, fmt.Errorf("theme export metadata mismatch")
	}
	return buffer.Bytes(), nil
}
