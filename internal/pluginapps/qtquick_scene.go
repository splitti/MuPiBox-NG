package pluginapps

// Qt Quick scene packages are declarative DATA, not executable QML.
// We deliberately do not load third-party QML/JS in the privileged UI process.
// A future arbitrary-QML runtime requires a separate OS-sandboxed process.
import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

const MaxQtSceneBytes = 32 << 10
const MaxQtSceneElements = 48

var sceneColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Coordinates use the same 800x480 logical canvas as the NG Qt UI.
type QtScene struct {
	OptionalSounds []string         `json:"optionalSounds,omitempty"`
	Engine         string           `json:"engine,omitempty"`
	SceneVersion   int              `json:"sceneVersion"`
	Title          string           `json:"title,omitempty"`
	Background     string           `json:"background"`
	Elements       []QtSceneElement `json:"elements"`
}
type QtSceneElement struct {
	Type     string            `json:"type"`
	X        float64           `json:"x"`
	Y        float64           `json:"y"`
	Width    float64           `json:"width"`
	Height   float64           `json:"height"`
	Text     string            `json:"text,omitempty"`
	Asset    string            `json:"asset,omitempty"`
	Color    string            `json:"color,omitempty"`
	FontSize int               `json:"fontSize,omitempty"`
	Action   string            `json:"action,omitempty"`
	AnimateY *QtSceneAnimation `json:"animateY,omitempty"`
}
type QtSceneAnimation struct {
	From       float64 `json:"from"`
	To         float64 `json:"to"`
	DurationMs int     `json:"durationMs"`
}

// ValidateQtScene accepts a deliberately small graphics/action language.
// Unknown JSON properties are rejected, including properties resembling QML/JS.
func ValidateQtScene(raw []byte, assets map[string]bool, permissions []string) error {
	if len(raw) == 0 || len(raw) > MaxQtSceneBytes {
		return errors.New("qtquick scene exceeds 32 KiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var scene QtScene
	if err := decoder.Decode(&scene); err != nil {
		return fmt.Errorf("invalid qtquick scene: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("qtquick scene has trailing JSON")
	}
	if scene.SceneVersion != 1 || !sceneColor.MatchString(scene.Background) ||
		!utf8.ValidString(scene.Title) || len(scene.Title) > 120 || len(scene.Elements) > MaxQtSceneElements {
		return errors.New("invalid qtquick scene version, background, title or element count")
	}
	if scene.Engine != "" {
		if scene.Engine != "mupi-run-v1" || scene.Elements == nil || !SamePermissions(permissions, []string{"audio", "storage", "controller"}) {
			return errors.New("unsupported built-in engine or scene permissions")
		}
		for name := range runnerArt {
			if !assets[name] {
				return fmt.Errorf("missing runner art: %s", name)
			}
		}
		for _, name := range []string{"music.wav", "jump.wav", "slide.wav", "collect.wav"} {
			if !assets["assets/audio/"+name] {
				return fmt.Errorf("missing runner sound: %s", name)
			}
		}
		seenSounds := map[string]bool{}
		for _, name := range scene.OptionalSounds {
			if (name != "run" && name != "kilometer") || seenSounds[name] || !assets["assets/audio/"+name+".wav"] {
				return errors.New("invalid optional runner sound")
			}
			seenSounds[name] = true
		}
	} else if scene.OptionalSounds != nil || len(scene.Elements) == 0 {
		return errors.New("empty Qt scene")
	}
	for i, e := range scene.Elements {
		bad := func(reason string) error { return fmt.Errorf("qtquick scene element %d: %s", i, reason) }
		// Older installed hosts can draw the rollback notice and its exit button.
		if scene.Engine != "" && e.Type != "text" && !(e.Type == "button" && e.Action == "exit") {
			return bad("runner fallback allows only text and exit")
		}
		if !finiteWithin(e.X, 0, 799) || !finiteWithin(e.Y, 0, 479) ||
			!finiteWithin(e.Width, 1, 800) || !finiteWithin(e.Height, 1, 480) ||
			e.X+e.Width > 800 || e.Y+e.Height > 480 {
			return bad("invalid bounds")
		}
		if !utf8.ValidString(e.Text) || len(e.Text) > 240 || strings.ContainsRune(e.Text, 0) {
			return bad("invalid text")
		}
		if e.Color != "" && !sceneColor.MatchString(e.Color) {
			return bad("invalid color")
		}
		if e.FontSize < 0 || e.FontSize > 64 {
			return bad("invalid font size")
		}
		switch e.Type {
		case "text", "counter":
			if e.Text == "" || e.Asset != "" || e.Action != "" {
				return bad("invalid text/counter fields")
			}
		case "rectangle":
			if e.Asset != "" || e.Action != "" || e.Text != "" || e.Color == "" {
				return bad("invalid rectangle fields")
			}
		case "image":
			ext := strings.ToLower(path.Ext(e.Asset))
			if !validPath(e.Asset) || !assets[e.Asset] ||
				(ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".webp") || e.Action != "" || e.Text != "" {
				return bad("image asset must be an installed PNG/JPEG/WebP")
			}
		case "button":
			if e.Text == "" {
				return bad("button must have text")
			}
			switch e.Action {
			case "increment", "reset", "exit":
				if e.Asset != "" {
					return bad("button action must not have asset")
				}
			case "saveScore", "loadScore":
				if !hasPermission(permissions, "storage") || e.Asset != "" {
					return bad("storage permission is required for save/load")
				}
			case "playSample", "playMusic":
				if !hasPermission(permissions, "audio") || !validPath(e.Asset) || !assets[e.Asset] {
					return bad("audio requires permission and an installed asset")
				}
				ext := strings.ToLower(path.Ext(e.Asset))
				if ext != ".wav" && ext != ".ogg" && ext != ".mp3" {
					return bad("unsupported audio extension")
				}
			case "stopMusic", "musicLouder", "musicQuieter", "soundLouder", "soundQuieter":
				if !hasPermission(permissions, "audio") || e.Asset != "" {
					return bad("audio permission is required")
				}
			default:
				return bad("unknown button action")
			}
		default:
			return bad("unknown element type")
		}
		if e.AnimateY != nil {
			a := e.AnimateY
			if e.Type != "image" && e.Type != "rectangle" {
				return bad("animation supported only for images/rectangles")
			}
			if !finiteWithin(a.From, 0, 480-e.Height) || !finiteWithin(a.To, 0, 480-e.Height) || a.DurationMs < 150 || a.DurationMs > 20000 {
				return bad("invalid animation")
			}
		}
	}
	return nil
}
func finiteWithin(x, lo, hi float64) bool {
	return !math.IsNaN(x) && !math.IsInf(x, 0) && x >= lo && x <= hi
}
