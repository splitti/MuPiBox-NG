package store

import (
	"path/filepath"
	"testing"
)

func TestExternalContentCRUDAndProviderToken(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := s.SaveExternalProviderToken("music-assistant", "secret-token"); err != nil {
		t.Fatal(err)
	}
	token, ok, err := s.LoadExternalProviderToken("music-assistant")
	if err != nil || !ok || token != "secret-token" {
		t.Fatalf("unexpected token state ok=%v token=%q err=%v", ok, token, err)
	}

	item, err := s.InsertExternalContentItem(ExternalContentItem{
		RowID: "external-row", Provider: "music-assistant", MediaType: "album",
		ProviderID: "42", ProviderURI: "library://album/42", Source: "library", Name: "Album 42",
		Subtitle: "Artist",
	})
	if err != nil {
		t.Fatal(err)
	}
	if item.ID == "" || item.SortOrder != 1 {
		t.Fatalf("unexpected inserted item: %#v", item)
	}
	items, err := s.ListExternalContentItems("external-row", "music-assistant")
	if err != nil || len(items) != 1 || items[0].ProviderURI != "library://album/42" || items[0].Source != "library" {
		t.Fatalf("unexpected list %#v err=%v", items, err)
	}
	if err := s.UpdateExternalContentArtwork(item.ID, "https://example.invalid/cover.jpg", "/api/artwork/test.jpg"); err != nil {
		t.Fatal(err)
	}
	got, found, err := s.GetExternalContentItem(item.ID)
	if err != nil || !found || got.ArtworkCachePath != "/api/artwork/test.jpg" {
		t.Fatalf("unexpected get %#v found=%v err=%v", got, found, err)
	}
	if err := s.DeleteExternalContentItem(item.ID); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.GetExternalContentItem(item.ID); err != nil || found {
		t.Fatalf("expected deleted item, found=%v err=%v", found, err)
	}
}

func TestExternalContentRejectsUnsupportedProvider(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.InsertExternalContentItem(ExternalContentItem{
		RowID: "external-row", Provider: "unknown", MediaType: "track",
		ProviderID: "1", ProviderURI: "x://1", Name: "Nope",
	}); err == nil {
		t.Fatal("expected unsupported provider to be rejected")
	}
}
