package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func gainSettings(startup, maximum int) store.BoxSettings {
	var s store.BoxSettings
	s.Audio.StartupVolume = startup
	s.Audio.MaxVolume = maximum
	return s
}

func withWiredHeadphones(s store.BoxSettings, limit int) store.BoxSettings {
	s.Output.TargetID = "local-headphones"
	s.Output.HeadphonesEnabled = true
	s.Output.HeadphonesMaxVolume = limit
	return s
}

// The default limits keep the gain that apps had before the ceiling.
func TestPluginAudioGainKeepsDefaultLimits(t *testing.T) {
	s := gainSettings(30, 60)
	for requested := 0; requested <= 100; requested++ {
		if got, want := pluginAudioGain(requested, true, s), float64(pluginNoteRelativeVolume(requested, 30, 60))/100; got != want {
			t.Fatalf("relative %d: gain %v, want %v", requested, got, want)
		}
		if got, want := pluginAudioGain(requested, false, s), float64(pluginNoteEffectiveVolume(requested, 30, 60))/100; got != want {
			t.Fatalf("absolute %d: gain %v, want %v", requested, got, want)
		}
	}
	if got := pluginAudioGain(100, true, s); got != 0.18 {
		t.Fatalf("full slider at default limits: %v, want 0.18", got)
	}
}

// App audio must never be louder than box music at the effective maximum,
// which mpv reaches with the cubic gain (maximum/100)³.
func TestPluginAudioGainNeverLouderThanBoxMusicAtEffectiveMaximum(t *testing.T) {
	for maximum := 1; maximum <= 100; maximum += 3 {
		for startup := 0; startup <= maximum; startup += 7 {
			for _, headphones := range []int{0, 10, 30, 50, 100} {
				s := gainSettings(startup, maximum)
				if headphones > 0 {
					s = withWiredHeadphones(s, headphones)
				}
				ceiling := boxMusicGainAt(store.EffectiveOutputMaxVolume(s))
				for requested := 0; requested <= 100; requested += 9 {
					for _, relative := range []bool{true, false} {
						got := pluginAudioGain(requested, relative, s)
						if got < 0 || got > ceiling+1e-12 {
							t.Fatalf("max %d startup %d headphones %d requested %d relative %v: gain %v above music %v",
								maximum, startup, headphones, requested, relative, got, ceiling)
						}
					}
				}
			}
		}
	}
}

// Before the fix an app reached 0.18 with wired headphones limited to 30,
// while box music there is limited to 0.3³ = 0.027.
func TestPluginAudioGainAppliesWiredHeadphoneLimit(t *testing.T) {
	s := withWiredHeadphones(gainSettings(30, 60), 30)
	if got := pluginAudioGain(100, true, s); math.Abs(got-0.027) > 1e-9 {
		t.Fatalf("relative full slider with headphones: %v, want 0.027", got)
	}
	if got := pluginAudioGain(100, false, s); math.Abs(got-0.027) > 1e-9 {
		t.Fatalf("absolute full volume with headphones: %v, want 0.027", got)
	}
	// Headphones that are disabled do not limit the speaker.
	s.Output.HeadphonesEnabled = false
	if got := pluginAudioGain(100, true, s); got != 0.18 {
		t.Fatalf("speaker with disabled headphones: %v, want 0.18", got)
	}
}

// A low maximum keeps a small but audible gain instead of rounding to zero.
func TestPluginAudioGainLowMaximumStaysAudible(t *testing.T) {
	s := gainSettings(20, 20)
	got := pluginAudioGain(100, true, s)
	if got <= 0 || math.Abs(got-0.008) > 1e-9 {
		t.Fatalf("full slider at maximum 20: %v, want 0.008", got)
	}
}

func TestPianoVoiceGainValidation(t *testing.T) {
	for _, gain := range []float64{-0.01, 1.01, math.NaN()} {
		if _, err := newPianoVoiceGain("C4", "piano", gain); err == nil {
			t.Fatalf("gain %v accepted", gain)
		}
	}
	voice, err := newPianoVoice("C4", "piano", 50)
	if err != nil || voice.level != 0.5 {
		t.Fatalf("legacy volume 50: level %v err %v", voice.level, err)
	}
	if _, err := newPianoVoice("C4", "piano", 101); err == nil {
		t.Fatal("legacy volume 101 accepted")
	}
	p := &pianoStreamPlayer{}
	if err := p.playPluginAudioWithLoop("touch:x", []int16{1}, 1.5, false, true); err == nil {
		t.Fatal("plugin gain above 1 accepted")
	}
	p.pluginMusic = &pluginAudioVoice{owner: "touch:x", pcm: []int16{1}, loop: true}
	p.setPluginVolume("touch:x", 7, true)
	if p.pluginMusic.level != 1 {
		t.Fatalf("plugin volume above 1 not clamped: %v", p.pluginMusic.level)
	}
}

// Every app audio path must go through pluginAudioGain. A handler that calls
// the raw startup/maximum helpers again would bypass the ceiling.
func TestAppAudioVolumeOnlyThroughPluginAudioGain(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				ident, ok := call.Fun.(*ast.Ident)
				if ok && (ident.Name == "pluginNoteEffectiveVolume" || ident.Name == "pluginNoteRelativeVolume") && fn.Name.Name != "pluginAudioGain" {
					t.Errorf("%s: %s calls %s directly; use pluginAudioGain", fset.Position(call.Pos()), fn.Name.Name, ident.Name)
				}
				return true
			})
		}
	}
}
