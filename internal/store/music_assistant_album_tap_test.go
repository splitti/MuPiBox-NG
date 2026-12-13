package store

import "testing"

func TestMusicAssistantAlbumTapValidation(t *testing.T) {
	v := RemoteMediaProviderSettings{AlbumTapMode: "direct", AlbumTapOverrides: map[string]string{"library://album/42": "list"}}
	if err := validateMusicAssistantAlbumTap(v); err != nil {
		t.Fatal(err)
	}
	if v.DirectAlbumTap("library://album/42") || !v.DirectAlbumTap("library://album/43") {
		t.Fatal("album override priority")
	}
	v.AlbumTapOverrides["library://track/42"] = "direct"
	if validateMusicAssistantAlbumTap(v) == nil {
		t.Fatal("track override accepted")
	}
}
