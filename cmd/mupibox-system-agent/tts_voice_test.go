package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/tts/manifest"
)

func fakeTTSDownloader(_ context.Context, _ string, dir, pattern string, _ int64) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	if _, err = f.WriteString("fixture"); err != nil {
		f.Close()
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	return f.Name(), nil
}

func TestInstallTTSVoiceAtPublishesCatalogFilesAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	id := "de-DE-kerstin-low"
	changed, err := installTTSVoiceAt(context.Background(), id, dir, fakeTTSDownloader)
	if err != nil || !changed {
		t.Fatalf("install changed=%v err=%v", changed, err)
	}
	voices, _ := manifest.Load()
	voice, ok := manifest.FindSelectable(voices, id)
	if !ok {
		t.Fatal("test voice missing from catalog")
	}
	for _, path := range []string{manifest.ModelPath(dir, voice), manifest.ConfigPath(dir, voice)} {
		info, statErr := os.Stat(path)
		if statErr != nil || info.Size() == 0 {
			t.Fatalf("installed file %s missing/empty: %v", path, statErr)
		}
	}
	changed, err = installTTSVoiceAt(context.Background(), id, dir, func(context.Context, string, string, string, int64) (string, error) {
		t.Fatal("idempotent install must not download again")
		return "", nil
	})
	if err != nil || changed {
		t.Fatalf("second install changed=%v err=%v", changed, err)
	}
}

func TestRemoveTTSVoiceAtOnlyAllowsOptionalVoices(t *testing.T) {
	dir := t.TempDir()
	voices, _ := manifest.Load()
	optional, _ := manifest.FindSelectable(voices, "de-DE-kerstin-low")
	for _, path := range []string{manifest.ModelPath(dir, optional), manifest.ConfigPath(dir, optional)} {
		if err := os.WriteFile(path, []byte("fixture"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	changed, err := removeTTSVoiceAt(optional.ID(), dir)
	if err != nil || !changed {
		t.Fatalf("remove optional changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(manifest.ModelPath(dir, optional)); !os.IsNotExist(err) {
		t.Fatalf("optional model still exists: %v", err)
	}
	if _, err := removeTTSVoiceAt("de-DE-thorsten-medium", dir); err == nil || !strings.Contains(err.Error(), "mandatory") {
		t.Fatalf("expected mandatory voice protection, got %v", err)
	}
}

func TestValidateTTSDownloadURL(t *testing.T) {
	for _, raw := range []string{
		"https://huggingface.co/rhasspy/piper-voices/resolve/main/de/model.onnx",
		"https://cas-bridge.xethub.hf.co/file",
	} {
		if err := validateTTSDownloadURL(raw); err != nil {
			t.Fatalf("expected trusted URL %q: %v", raw, err)
		}
	}
	for _, raw := range []string{
		"http://huggingface.co/model",
		"https://example.com/model",
		"file:///etc/passwd",
	} {
		if err := validateTTSDownloadURL(raw); err == nil {
			t.Fatalf("expected URL %q rejected", raw)
		}
	}
}

func TestOptionalVoiceFilesStayInsideChosenDirectory(t *testing.T) {
	dir := t.TempDir()
	voices, _ := manifest.Load()
	voice, _ := manifest.FindSelectable(voices, "en-US-joe-medium")
	for _, path := range []string{manifest.ModelPath(dir, voice), manifest.ConfigPath(dir, voice)} {
		rel, err := filepath.Rel(dir, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			t.Fatalf("voice path escaped root: %s", path)
		}
	}
}

func TestSharedMultiSpeakerModelUsesOneFilePair(t *testing.T) {
	dir := t.TempDir()
	firstID := "de-DE-mls_2422-medium"
	secondID := "de-DE-mls_4536-medium"
	downloads := 0
	downloader := func(ctx context.Context, rawURL, dir, pattern string, maxBytes int64) (string, error) {
		downloads++
		return fakeTTSDownloader(ctx, rawURL, dir, pattern, maxBytes)
	}
	changed, err := installTTSVoiceAt(context.Background(), firstID, dir, downloader)
	if err != nil || !changed {
		t.Fatalf("first install changed=%v err=%v", changed, err)
	}
	if downloads != 2 {
		t.Fatalf("expected model+config downloads, got %d", downloads)
	}
	changed, err = installTTSVoiceAt(context.Background(), secondID, dir, downloader)
	if err != nil || changed {
		t.Fatalf("shared sibling install changed=%v err=%v", changed, err)
	}
	if downloads != 2 {
		t.Fatalf("shared sibling downloaded duplicate files: %d", downloads)
	}
	voices, _ := manifest.Load()
	first, _ := manifest.FindSelectable(voices, firstID)
	second, _ := manifest.FindSelectable(voices, secondID)
	if manifest.ModelPath(dir, first) != manifest.ModelPath(dir, second) {
		t.Fatalf("expected shared model path: %s != %s", manifest.ModelPath(dir, first), manifest.ModelPath(dir, second))
	}
}

func TestSharedMandatoryModelCannotBeRemovedThroughOptionalSpeaker(t *testing.T) {
	dir := t.TempDir()
	if _, err := removeTTSVoiceAt("en-GB-vctk_p236-medium", dir); err == nil || !strings.Contains(err.Error(), "shared with a mandatory") {
		t.Fatalf("expected shared mandatory model protection, got %v", err)
	}
}
