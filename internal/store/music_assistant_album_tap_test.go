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

func TestMusicAssistantMediaURI(t *testing.T) {
	for uri, want := range map[string]string{
		"library://album/1":                      "album",
		"apple_music--ab12://album/1440":         "album",
		"library://track/9":                      "track",
		"filesystem_local--x://track/A/01 b.mp3": "track",
		"library://playlist/3":                   "",
		"library://album/":                       "",
		"library://track":                        "",
		"://track/1":                             "",
		"spotify:track:1":                        "",
		"https://example.org/x://track/1":        "",
		"":                                       "",
	} {
		if MusicAssistantAlbumURI(uri) != (want == "album") || MusicAssistantTrackURI(uri) != (want == "track") {
			t.Errorf("%q is not recognised as %q", uri, want)
		}
	}
}
