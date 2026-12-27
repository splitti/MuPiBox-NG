package pluginapps

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"time"
)

const NotesID = "official.mupi-lost-notes"
const NotesRuntime = "qtquick"
const NotesEntry = "MupiNotesCommunity.qml"
const NotesAppsDir = "/var/lib/mupibox-ng/plugin-apps"
const notesInstalledMarker = ".signed-notes"
const notesCatalogURL = "https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/catalog/lost-notes.json"

//go:embed lost-notes-catalog-public.pem
var notesPublicPEM []byte

// The separate feed is ignored by legacy firmware. One signed first-party
// app is admitted; ordinary developer and catalog uploads stay data-only.
func (s *CatalogService) appendNotes(ctx context.Context, catalog *Catalog) {
	if s.AllowNotes == nil || !s.AllowNotes() {
		return
	}
	if _, found := catalog.Find(NotesID); found {
		return
	}
	feedCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	body, err := getLimited(feedCtx, s.client(), notesCatalogURL, 16<<10)
	if err != nil {
		return
	}
	var feed struct {
		Schema    int          `json:"schema"`
		App       CatalogEntry `json:"app"`
		Signature string       `json:"signature"`
	}
	if err := json.Unmarshal(body, &feed); err != nil || feed.Schema != 1 ||
		feed.App.ID != NotesID || feed.App.Category != "games" ||
		!SamePermissions(feed.App.Permissions, []string{"audio", "controller", "storage"}) ||
		ValidateCatalog(Catalog{Schema: 1, Apps: []CatalogEntry{feed.App}}) != nil {
		return
	}
	if signature, err := base64.StdEncoding.DecodeString(feed.Signature); err != nil || len(signature) != ed25519.SignatureSize {
		return
	}
	feed.App.notesSignature = feed.Signature
	catalog.Apps = append(catalog.Apps, feed.App)
}

func verifyNotes(blob []byte, entry CatalogEntry) error {
	if entry.ID != NotesID || entry.notesSignature == "" {
		return errors.New("Qt package requires the official Lost Notes catalog signature")
	}
	signature, err := base64.StdEncoding.DecodeString(entry.notesSignature)
	if err != nil {
		return errors.New("invalid Lost Notes signature encoding")
	}
	block, _ := pem.Decode(notesPublicPEM)
	if block == nil {
		return errors.New("invalid Lost Notes catalog public key")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	publicKey, valid := key.(ed25519.PublicKey)
	if err != nil || !valid || !ed25519.Verify(publicKey, blob, signature) {
		return errors.New("invalid Lost Notes catalog signature")
	}
	return nil
}

func validNotesQML(s string) bool {
	return s == NotesEntry || s == "MupiGame.qml"
}

func validateNotesManifest(a Manifest) error {
	if a.ID != NotesID || a.Category != "games" || a.Runtime != NotesRuntime || a.Entry != NotesEntry ||
		!SamePermissions(a.Permissions, []string{"audio", "controller", "storage"}) ||
		len(a.SharedDirectories) != 0 || len(a.GalleryDirectories) != 0 {
		return errors.New("unexpected Lost Notes manifest capabilities")
	}
	return nil
}

func scanCatalogArchive(blob []byte, entry CatalogEntry) (scanned, error) {
	notes := entry.notesSignature != ""
	if notes {
		if err := verifyNotes(blob, entry); err != nil {
			return scanned{}, err
		}
	} else if entry.ID == NotesID {
		return scanned{}, errors.New("Lost Notes is available only through the signed Qt catalog")
	}
	s, err := scanArchiveForRuntime(blob, notes)
	if err != nil {
		return scanned{}, err
	}
	a := s.manifest
	if a.ID != entry.ID || a.Name != entry.Name || a.Version != entry.Version || !SamePermissions(a.Permissions, entry.Permissions) {
		return scanned{}, errors.New("catalog metadata does not match package manifest")
	}
	return s, nil
}

func InspectCatalog(blob []byte, entry CatalogEntry) (Manifest, error) {
	s, err := scanCatalogArchive(blob, entry)
	return s.manifest, err
}

func (m *Manager) InstallCatalog(blob []byte, approved []string, entry CatalogEntry, options ...InstallOptions) (App, error) {
	s, err := scanCatalogArchive(blob, entry)
	if err != nil {
		return App{}, err
	}
	return m.install(s, approved, false, options...)
}

// UpdateCatalog never creates a missing app or replaces an equal/newer version.
func (m *Manager) UpdateCatalog(blob []byte, approved []string, entry CatalogEntry, options ...InstallOptions) (App, error) {
	s, err := scanCatalogArchive(blob, entry)
	if err != nil {
		return App{}, err
	}
	return m.install(s, approved, true, options...)
}

func supportedInstalledRuntime(a Manifest) bool {
	switch a.Runtime {
	case "web", "qtquick-scene":
		return true
	case NotesRuntime:
		return validateNotesManifest(a) == nil
	default:
		return false
	}
}
