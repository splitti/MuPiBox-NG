package manifest

import (
	"strings"
	"testing"
)

func TestLoadValidatesAndReturnsAllVoices(t *testing.T) {
	voices, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(voices) == 0 {
		t.Fatal("expected a non-empty voice catalog")
	}
	ids := map[string]bool{}
	for _, v := range voices {
		if ids[v.ID()] {
			t.Fatalf("duplicate voice id %s", v.ID())
		}
		ids[v.ID()] = true
		if v.Tier != TierMandatory && v.Tier != TierOptional {
			t.Fatalf("voice %s has invalid tier %q", v.ID(), v.Tier)
		}
	}
}

func TestMandatoryCoversTheSevenMainLanguages(t *testing.T) {
	voices, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	required := []string{"de-DE", "en-GB", "en-US", "fr-FR", "es-ES", "nl-NL", "sv-SE", "ru-RU"}
	// sv-SE and ru-RU plus the five others: the spec's "at least" list is
	// de, en, fr, es, nl, sv, ru -- en counted once here since en-GB and
	// en-US are both present.
	got := map[string]bool{}
	for _, v := range Mandatory(voices) {
		got[v.Language] = true
		if v.License == "" {
			t.Fatalf("mandatory voice %s must have a resolved license", v.ID())
		}
	}
	for _, lang := range required {
		if !got[lang] {
			t.Fatalf("expected a mandatory voice for %s, mandatory set: %v", lang, got)
		}
	}
}

// Phase 11 licensing round, owner decision: the tr-TR "dfki" voice's own
// model license (CC BY-NC-SA 4.0, non-commercial) is unsuitable for the
// first public Alpha -- Selectable() must exclude it without removing it
// from the catalog (Turkish support stays architecturally present).
func TestSelectableExcludesNonCommercialVoiceButKeepsItInCatalog(t *testing.T) {
	voices, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	foundExcludedInCatalog := false
	for _, v := range voices {
		if v.Language == "tr-TR" {
			foundExcludedInCatalog = true
			if !v.AlphaExcluded {
				t.Fatalf("expected tr-TR voice %s to be marked AlphaExcluded", v.ID())
			}
		}
	}
	if !foundExcludedInCatalog {
		t.Fatal("tr-TR voice must remain in the catalog (architecture kept), just not selectable yet")
	}
	for _, v := range Selectable(voices) {
		if v.Language == "tr-TR" {
			t.Fatalf("tr-TR voice %s must not be selectable for the first Alpha", v.ID())
		}
	}
	if len(Selectable(voices)) != len(voices)-1 {
		t.Fatalf("expected exactly one voice excluded from Selectable(), got %d excluded", len(voices)-len(Selectable(voices)))
	}
}

func TestModelAndConfigPathsAreFlatFilesUnderRoot(t *testing.T) {
	voices, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	v := voices[0]
	model := ModelPath("/srv/voices", v)
	config := ConfigPath("/srv/voices", v)
	if model == config {
		t.Fatal("model and config paths must differ")
	}
	if model != "/srv/voices/"+v.ModelFileName() {
		t.Fatalf("unexpected model path: %s", model)
	}
}

func TestGermanAndEnglishCatalogOfferMultiplePreviewableVoices(t *testing.T) {
	voices, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, v := range Selectable(voices) {
		counts[v.Language]++
	}
	for _, language := range []string{"de-DE", "en-GB", "en-US"} {
		if counts[language] < 3 {
			t.Fatalf("expected at least three selectable voices for %s, got %d", language, counts[language])
		}
	}
	for _, id := range []string{
		"de-DE-kerstin-low", "de-DE-ramona-low",
		"en-GB-cori-medium", "en-GB-northern_english_male-medium",
		"en-US-kristin-medium", "en-US-joe-medium",
	} {
		v, ok := FindSelectable(voices, id)
		if !ok {
			t.Fatalf("expected optional voice %s", id)
		}
		if v.Tier != TierOptional || v.SampleURL == "" || v.ModelSizeBytes <= 0 {
			t.Fatalf("voice %s lacks on-demand catalog metadata: %#v", id, v)
		}
	}
}

func TestCuratedHighAndSharedSpeakerModels(t *testing.T) {
	voices, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	required := []string{
		"de-DE-thorsten-high",
		"de-DE-thorsten_emotional_neutral-medium",
		"de-DE-thorsten_emotional_amused-medium",
		"de-DE-thorsten_emotional_whisper-medium",
		"de-DE-mls_2422-medium",
		"de-DE-mls_4536-medium",
		"de-DE-mls_9565-medium",
		"en-GB-cori-high",
		"en-GB-vctk_p236-medium",
		"en-GB-vctk_p264-medium",
		"en-GB-vctk_p250-medium",
		"en-US-ljspeech-high",
		"en-US-libritts_high_p3922-high",
		"en-US-libritts_high_p8699-high",
		"en-US-libritts_high_p4535-high",
	}
	for _, id := range required {
		v, ok := FindSelectable(voices, id)
		if !ok {
			t.Fatalf("expected curated voice %s", id)
		}
		if v.SampleURL == "" || v.ModelSizeBytes <= 0 {
			t.Fatalf("voice %s lacks preview/size metadata: %#v", id, v)
		}
	}

	mlsA, _ := FindSelectable(voices, "de-DE-mls_2422-medium")
	mlsB, _ := FindSelectable(voices, "de-DE-mls_4536-medium")
	if mlsA.ModelID() != "de-DE-mls-medium" || mlsA.ModelID() != mlsB.ModelID() {
		t.Fatalf("MLS speakers must share one model: %q vs %q", mlsA.ModelID(), mlsB.ModelID())
	}
	vctkExtra, _ := FindSelectable(voices, "en-GB-vctk_p236-medium")
	if !ModelRequiredByMandatory(voices, vctkExtra) {
		t.Fatal("additional VCTK speakers must be protected by the mandatory VCTK model")
	}
	if got := len(ModelMembers(voices, vctkExtra)); got < 4 {
		t.Fatalf("expected mandatory VCTK plus curated speakers to share a model, got %d members", got)
	}
}

func TestGermanMLSCurationIsBalancedAndSharesOneModel(t *testing.T) {
	voices, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]int{
		"de-DE-mls_2422-medium":  0,
		"de-DE-mls_4536-medium":  1,
		"de-DE-mls_9565-medium":  3,
		"de-DE-mls_5055-medium":  6,
		"de-DE-mls_2037-medium":  2,
		"de-DE-mls_10148-medium": 4,
		"de-DE-mls_6507-medium":  5,
		"de-DE-mls_3990-medium":  10,
	}
	found := 0
	male, female := 0, 0
	for _, v := range Selectable(voices) {
		wantSpeaker, ok := expected[v.ID()]
		if !ok {
			continue
		}
		found++
		if v.SpeakerID == nil || *v.SpeakerID != wantSpeaker {
			t.Fatalf("%s speaker_id=%v, want %d", v.ID(), v.SpeakerID, wantSpeaker)
		}
		if v.ModelID() != "de-DE-mls-medium" {
			t.Fatalf("%s model=%q, want shared de-DE-mls-medium", v.ID(), v.ModelID())
		}
		if strings.Contains(v.DisplayName, "Männlich") {
			male++
		}
		if strings.Contains(v.DisplayName, "Weiblich") {
			female++
		}
	}
	if found != 8 || male != 4 || female != 4 {
		t.Fatalf("curated MLS set found=%d male=%d female=%d; want 8/4/4", found, male, female)
	}
}
