package server

import (
	"testing"

	"mupibox/internal/store"
)

// Ticking media folders in Admin sends the share without protocol fields
// (as older clients do); a WebDAV share must not silently become SMB.
func TestSavingMediaPathsKeepsTheWebDAVConnection(t *testing.T) {
	s, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	api := &API{Store: s}
	insecure := true
	created, err := api.saveNASMount("nas-dav", nasSaveRequest{Name: "Cloud", Protocol: "webdav", URL: "https://nas.local:8443/Multimedia",
		InsecureTLS: &insecure, AuthMode: "password", Username: "kind", Password: "geheim", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if created.Protocol != "webdav" || created.URL != "https://nas.local:8443/Multimedia" || !created.InsecureTLS {
		t.Fatalf("created %+v", created)
	}
	updated, err := api.saveNASMount("nas-dav", nasSaveRequest{Name: "Cloud", AuthMode: "password", Username: "kind", Enabled: true,
		MediaPaths: []string{"03_Hörbücher"}})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Protocol != "webdav" || updated.URL != created.URL || !updated.InsecureTLS || len(updated.MediaPaths) != 1 {
		t.Fatalf("protocol lost on media path change: %+v", updated)
	}
	mounts, _ := s.LoadNASMounts()
	if len(mounts) != 1 || mounts[0].Protocol != "webdav" {
		t.Fatalf("stored %+v", mounts)
	}
	// Switching back to SMB explicitly is still possible.
	smb, err := api.saveNASMount("nas-dav", nasSaveRequest{Name: "Cloud", Protocol: "smb", Server: "192.168.249.5", Share: "Multimedia",
		AuthMode: "password", Username: "kind", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if smb.Protocol != "smb" || smb.URL != "" || smb.InsecureTLS || smb.Share != "Multimedia" {
		t.Fatalf("switch to SMB: %+v", smb)
	}
}
