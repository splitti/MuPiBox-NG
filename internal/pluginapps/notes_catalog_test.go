package pluginapps

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestNotesCatalogSignatureAndInstall(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	configured := notesPublicPEM
	notesPublicPEM = pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	t.Cleanup(func() { notesPublicPEM = configured })

	permissions := []string{"audio", "controller", "storage"}
	manifest := Manifest{APIVersion: "1", ID: NotesID, Name: "Lost Notes", Version: "0.1.0-alpha.5",
		Runtime: NotesRuntime, Entry: NotesEntry, Category: "games", Permissions: permissions,
		Admin: &AdminSurface{Entry: "admin/index.html", Capabilities: []string{"settings.read", "settings.write"}}}
	meta, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	archive := zip.NewWriter(&raw)
	for name, payload := range map[string][]byte{
		"manifest.json":         meta,
		NotesEntry:              []byte("import QtQuick\nItem {}\n"),
		"MupiGame.qml":          []byte("import QtQuick\nItem {}\n"),
		"assets/audio/menu.wav": []byte("fixture"),
		"admin/index.html":      []byte("<html>Settings</html>"),
	} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	blob := raw.Bytes()
	entry := CatalogEntry{ID: NotesID, Name: manifest.Name, Version: manifest.Version, Permissions: permissions}
	manager := &Manager{Root: t.TempDir()}
	if _, err := manager.Install(blob, permissions); err == nil {
		t.Fatal("ordinary upload accepted executable QML")
	}
	if _, err := manager.InstallCatalog(blob, permissions, entry); err == nil {
		t.Fatal("accepted unsigned catalog package")
	}
	entry.notesSignature = base64.StdEncoding.EncodeToString(ed25519.Sign(private, blob))
	tampered := append(append([]byte(nil), blob...), 0)
	if _, err := manager.InstallCatalog(tampered, permissions, entry); err == nil {
		t.Fatal("accepted tampered bytes")
	}
	if _, err := manager.InstallCatalog(blob, []string{"controller"}, entry); err == nil {
		t.Fatal("accepted without permission approval")
	}
	if _, err := manager.InstallCatalog(blob, permissions, entry); err != nil {
		t.Fatal(err)
	}
	if apps, err := manager.List(); err != nil || len(apps) != 1 || apps[0].Runtime != NotesRuntime {
		t.Fatalf("installed app missing: %v, %v", apps, err)
	}
	if installed, err := manager.Lookup(NotesID); err != nil || installed.Admin == nil {
		t.Fatal("signed admin surface missing")
	}
	if _, err := manager.File(NotesID, NotesEntry); err == nil {
		t.Fatal("served executable Qt entry over the app asset route")
	}
	audio := filepath.Join(manager.appsDir(), NotesID, "assets/audio/menu.wav")
	info, err := os.Stat(audio)
	if err != nil || info.Mode().Perm() != 0644 {
		t.Fatalf("sandbox-readable audio: %v, %v", info, err)
	}
	if err := os.Remove(filepath.Join(manager.appsDir(), NotesID, notesInstalledMarker)); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Lookup(NotesID); err == nil {
		t.Fatal("unsigned local manifest appeared as an installed app")
	}
}
