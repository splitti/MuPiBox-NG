package server

import (
	"log"

	"mupibox/internal/library"
)

// applyTrackOrder follows the saved setting at once, without reading a card,
// stick or NAS again. The queue that is playing keeps its order. Scans that
// run meanwhile are sorted by the new setting when they are published.
func (a *API) applyTrackOrder(value string) {
	if !library.SetTrackOrder(library.ParseTrackOrder(value)) {
		return
	}
	a.libraryPublishMu.Lock()
	defer a.libraryPublishMu.Unlock()
	a.libraryMu.Lock()
	latest := a.Library
	if latest == nil {
		a.libraryMu.Unlock()
		return
	}
	next := *latest
	next.Folders = append([]library.Folder(nil), latest.Folders...)
	library.ApplyTrackOrder(next.Folders)
	a.Library = &next
	a.libraryMu.Unlock()
	if a.Player != nil {
		a.Player.SetLibrary(&next)
	}
	log.Printf("library: playing order inside folders is now %q", value)
}
