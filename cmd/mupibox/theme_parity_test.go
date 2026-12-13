package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode"
)

// intentionalThemeDrift lists the only differences allowed between the touch UI
// built-in themes and the Admin customizer presets/preview CSS. Everything else
// must stay identical, so a theme edited in ThemeDefs.js (or in the Admin) can
// no longer drift silently. An entry that no longer differs is itself a failure,
// which keeps this list honest.
//
// ark-storybook: the QML Storybook chrome paints the status area from the
// background artwork (transparent bar, no border, no shadow, Fredoka), which
// the generic customizer cannot reproduce; the preset is the closest
// approximation (white bar, soft shadow, Sniglet).
var intentionalThemeDrift = map[string]bool{
	"ark-storybook\tstatus_shadow":       true,
	"ark-storybook\tfont":                true,
	"ark-storybook\tstatus_opacity_pct":  true,
	"ark-storybook\tstatus_border_width": true,
}

func TestBuiltInThemesMatchAdminPresetsAndPreviewCSS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; theme parity guard needs it")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, filepath.Join("testdata", "theme_parity.js"), root).CombinedOutput()
	if err != nil {
		t.Fatalf("theme parity script failed: %v\n%s", err, out)
	}
	seen := map[string]bool{}
	var drift []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 {
			t.Fatalf("unexpected parity output %q", line)
		}
		key := parts[0] + "\t" + parts[1]
		seen[key] = true
		if !intentionalThemeDrift[key] {
			drift = append(drift, parts[0]+": "+parts[1]+" -> "+parts[2])
		}
	}
	sort.Strings(drift)
	if len(drift) > 0 {
		t.Fatalf("built-in theme drifted from Admin presets/preview CSS (update ThemeDefs.js, admin.js THEME_CUSTOM_PRESETS and themes.css together):\n  %s", strings.Join(drift, "\n  "))
	}
	for key := range intentionalThemeDrift {
		if !seen[key] {
			t.Errorf("intentionalThemeDrift entry %q no longer differs; remove it", strings.ReplaceAll(key, "\t", " "))
		}
	}
}

// TestAdminThemeNamesAreEnglish prevents accidental reintroduction of a
// localized theme name while keeping stable theme IDs untouched. This checks
// display names only; other Admin UI labels remain translated normally.
func TestAdminThemeNamesAreEnglish(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile(filepath.Join(root, "webui/static/admin/index.html"))
	if err != nil {
		t.Fatal(err)
	}
	selectRe := regexp.MustCompile(`<select name="theme">([^<]*(?:<option[^>]*>[^<]*</option>)*[^<]*)</select>`)
	match := selectRe.FindSubmatch(html)
	if len(match) != 2 {
		t.Fatal("Admin theme picker not found")
	}
	optionRe := regexp.MustCompile(`<option value="([^"]+)"(?: [^>]*)?>([^<]+)</option>`)
	options := optionRe.FindAllSubmatch(match[1], -1)
	if len(options) != 25 {
		t.Fatalf("expected 24 built-in themes plus custom, got %d", len(options))
	}
	expected := map[string]string{
		"football": "Football", "ark-storybook": "Pirate Cove · Storybook",
		"classic": "Classic", "custom": "Custom Theme",
		"ocean": "Ocean Explorer", "vinyl": "Retro Radio", "rainbow": "Rainbow",
	}
	seen := map[string]bool{}
	for _, option := range options {
		id, label := string(option[1]), string(option[2])
		if seen[id] {
			t.Errorf("duplicate theme id %q", id)
		}
		seen[id] = true
		if want, ok := expected[id]; ok && label != want {
			t.Errorf("%s: label = %q, want %q", id, label, want)
		}
		for _, r := range label {
			if r > unicode.MaxASCII && r != '·' {
				t.Errorf("%s: non-English theme label %q", id, label)
				break
			}
		}
	}
	for id := range expected {
		if !seen[id] {
			t.Errorf("missing theme id %q", id)
		}
	}
}
