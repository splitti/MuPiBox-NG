package tts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestNormalizeForSpeechRewritesDreiFragezeichen(t *testing.T) {
	cases := []string{
		"Die drei ???",
		"die drei ???",
		"DIE DREI ???",
		"Die Drei ???",
		"  Die drei ???  ",
		"Die drei ??? - Folge 195: Feuriger Abgrund",
	}
	for _, in := range cases {
		got := NormalizeForSpeech(in, "de-DE")
		want := "Die drei Fragezeichen"
		if in == "Die drei ??? - Folge 195: Feuriger Abgrund" {
			want = "Die drei Fragezeichen - Folge 195: Feuriger Abgrund"
		}
		if got != want {
			t.Fatalf("NormalizeForSpeech(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeForSpeechRewritesDreiAusrufezeichen(t *testing.T) {
	cases := []string{"Die drei !!!", "die drei !!!", "DIE DREI !!!", "  Die drei !!!  "}
	for _, in := range cases {
		if got := NormalizeForSpeech(in, "de-DE"); got != "Die drei Ausrufezeichen" {
			t.Fatalf("NormalizeForSpeech(%q) = %q, want %q", in, got, "Die drei Ausrufezeichen")
		}
	}
}

func TestNormalizeForSpeechLeavesUnrelatedPunctuationAlone(t *testing.T) {
	cases := []string{
		"Was???",
		"???",
		"Toll!!!",
		"Die drei Kids",
		"Die drei Musketiere",
		"Wer, wie, was???",
		"Achtung!!! Vorsicht!!!",
	}
	for _, in := range cases {
		if got := NormalizeForSpeech(in, "de-DE"); got != in {
			t.Fatalf("NormalizeForSpeech(%q) = %q, want it left unchanged", in, got)
		}
	}
}

func TestNormalizeForSpeechOnlyAppliesGermanRulesUnderGermanLanguage(t *testing.T) {
	text := "Die drei ???"
	if got := NormalizeForSpeech(text, "en-US"); got != text {
		t.Fatalf("expected the German rule not to apply under en-US, got %q", got)
	}
	if got := NormalizeForSpeech(text, "de-DE"); got != "Die drei Fragezeichen" {
		t.Fatalf("expected the German rule to apply under de-DE, got %q", got)
	}
	if got := NormalizeForSpeech(text, "de-AT"); got != "Die drei Fragezeichen" {
		t.Fatalf("expected the German rule to apply under any de-* locale, got %q", got)
	}
}

func TestLanguageMatchesRejectsPrefixCollisions(t *testing.T) {
	if languageMatches("de", "den-XX") {
		t.Fatal("\"de\" must not match a locale that merely starts with the same letters, e.g. \"den-XX\"")
	}
	if !languageMatches("de", "de") {
		t.Fatal("\"de\" must match an exact bare-language locale")
	}
	if !languageMatches("de", "de-DE") {
		t.Fatal("\"de\" must match \"de-DE\"")
	}
}

// --- Integration: the cache key and the synthesized audio must reflect the
// spoken form, and every TTS entry point must go through it. ---

func TestEnsureTextUsesNormalizedSpeechFormForCacheAndSynthesis(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	engine := &fakeEngine{}
	m := NewManager(s, engine, t.TempDir(), mapSystemTexts{}, nil)
	m.Start()
	defer m.Stop()
	if _, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30}); err != nil {
		t.Fatal(err)
	}

	gen, _, err := s.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := m.EnsureText(ctx, "category", "the-three", "Die drei ???", PriorityHigh); err != nil {
		t.Fatal(err)
	}

	spokenHash := TextHash(gen.Engine, gen.EngineVersion, gen.Language, "de-voice", gen.VoiceSettings, "Die drei Fragezeichen")
	cachePath := m.cacheFilePath(gen.ID, spokenHash)
	data, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("expected cache file keyed on the SPOKEN text to exist: %v", err)
	}
	if string(data) != "wav:Die drei Fragezeichen" {
		t.Fatalf("expected the engine to synthesize the spoken form, got %q", string(data))
	}
}

func TestEnsureTextDedupesDisplayTextAndAlreadySpokenTextToTheSameCacheEntry(t *testing.T) {
	// A category literally named "Die drei Fragezeichen" and one named
	// "Die drei ???" must speak identically and share one cache entry --
	// the cache key is entirely a function of the spoken form.
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	engine := &fakeEngine{}
	m := NewManager(s, engine, t.TempDir(), mapSystemTexts{}, nil)
	m.Start()
	defer m.Stop()
	if _, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := m.EnsureText(ctx, "category", "a", "Die drei ???", PriorityHigh); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureText(ctx, "category", "b", "Die drei Fragezeichen", PriorityHigh); err != nil {
		t.Fatal(err)
	}
	if calls := atomic.LoadInt32(&engine.calls); calls != 1 {
		t.Fatalf("expected both texts to dedupe to a single render, got %d renders", calls)
	}
}

func TestEnsureTextDoesNotRewriteEnglishText(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "en-voice", "en-US")
	engine := &fakeEngine{}
	m := NewManager(s, engine, t.TempDir(), mapSystemTexts{}, nil)
	m.Start()
	defer m.Stop()
	if _, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "en-US", VoiceID: "en-voice", BackgroundCPUPercent: 30}); err != nil {
		t.Fatal(err)
	}
	gen, _, err := s.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := m.EnsureText(ctx, "category", "the-three", "Die drei ???", PriorityHigh); err != nil {
		t.Fatal(err)
	}
	unrewrittenHash := TextHash(gen.Engine, gen.EngineVersion, gen.Language, "en-voice", gen.VoiceSettings, "Die drei ???")
	if _, err := os.Stat(m.cacheFilePath(gen.ID, unrewrittenHash)); err != nil {
		t.Fatalf("expected the literal (unrewritten) text to be cached under en-US: %v", err)
	}
}

func TestResolveSpeechUsesNormalizedSpeechForm(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	m := NewManager(s, &fakeEngine{}, t.TempDir(), mapSystemTexts{}, nil)
	m.Start()
	defer m.Stop()
	if _, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	path, err := m.ResolveSpeech(ctx, "category", "the-three", "Die drei !!!")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "wav:Die drei Ausrufezeichen" {
		t.Fatalf("expected ResolveSpeech to synthesize the spoken form, got %q", string(data))
	}
}

func TestSwitchLanguageAppliesSpeechRulesToSystemTexts(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	engine := &fakeEngine{}
	texts := mapSystemTexts{"de-DE": {"franchise_hint": "Die drei ??? ist da"}}
	m := NewManager(s, engine, t.TempDir(), texts, nil)
	m.Start()
	defer m.Stop()
	gen, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		g, _, err := s.GetTTSGeneration(gen.ID)
		return err == nil && g.Status == store.GenerationActive
	})
	hash := TextHash("fake", "1.0", "de-DE", "de-voice", "{}", "Die drei Fragezeichen ist da")
	if _, err := os.Stat(m.cacheFilePath(gen.ID, hash)); err != nil {
		t.Fatalf("expected the system text to be cached under its spoken form: %v", err)
	}
}

func TestTextHashIncludesSpeechRulesVersion(t *testing.T) {
	// Guards the cache-invalidation contract: TextHash's real output must
	// match hashing the same components PLUS speechRulesVersion, not just
	// the six explicit parameters -- proving a future bump of
	// speechRulesVersion (e.g. after adding/changing a rule) changes every
	// cache key, even for text whose rendered form happens to look
	// unchanged, rather than silently keeping stale audio in place.
	got := TextHash("engine", "1", "de-DE", "voice", "{}", "hello")
	withoutVersion := sha256Hex("engine", "1", "de-DE", "voice", "{}", "hello")
	withVersion := sha256Hex("engine", "1", "de-DE", "voice", "{}", speechRulesVersion, "hello")
	if got == withoutVersion {
		t.Fatal("TextHash must not match a hash computed without speechRulesVersion")
	}
	if got != withVersion {
		t.Fatalf("TextHash = %q, want it to match hashing with speechRulesVersion included: %q", got, withVersion)
	}
}

func sha256Hex(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
