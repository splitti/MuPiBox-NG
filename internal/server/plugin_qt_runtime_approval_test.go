package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mupibox/internal/pluginapps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQtGuestBrokerRejectsUnapprovedNativeAppBeforeSDK(t *testing.T) {
	manager := &pluginapps.Manager{Root: t.TempDir()}
	dir := filepath.Join(manager.Root, "installed", "official.mupi-lost-notes")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	app := pluginapps.Manifest{APIVersion: "1", ID: "official.mupi-lost-notes", Name: "MuPi und die verlorenen Noten", Version: "0.1.0-alpha.4", Runtime: "qtquick", Category: "games", Entry: "MupiNotesCommunity.qml", Permissions: []string{"audio", "controller", "storage"}}
	value, _ := json.Marshal(app)
	if err := os.WriteFile(filepath.Join(dir, ".signed-notes"), []byte("test fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), value, 0600); err != nil {
		t.Fatal(err)
	}
	a := &API{}
	var output bytes.Buffer
	err := a.serveQtGuestIPC(context.Background(), strings.NewReader(""), &output, manager, app.ID)
	if err == nil || !strings.Contains(err.Error(), "approval") {
		t.Fatalf("unapproved app reached SDK: %v", err)
	}
}
