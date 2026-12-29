package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

// A card for all albums of one folder, usually an artist: it plays the chosen
// album, and a dial picks another one for this time.

const artistTargetType = "local-artist"

type cardAlbum struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// artistKey names a folder of the library that holds albums: source and path.
func artistKey(source, relative string) string { return source + "|" + relative }

// artistAlbums lists the albums directly in the folder, by name.
func (a *API) artistAlbums(targetID string) []cardAlbum {
	source, parent, ok := strings.Cut(targetID, "|")
	lib := a.librarySnapshot()
	if !ok || parent == "" || parent == "." || lib == nil {
		return nil
	}
	var albums []cardAlbum
	for _, f := range lib.Folders {
		if f.Source == source && path.Dir(f.Relative) == parent {
			albums = append(albums, cardAlbum{ID: f.ID, Name: f.Name})
		}
	}
	slices.SortFunc(albums, func(x, y cardAlbum) int { return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)) })
	return albums
}

// chosenAlbum is the album a card starts: the one a parent chose, else the first.
func (a *API) chosenAlbum(tagUID string, albums []cardAlbum) int {
	choice := a.Store.RFIDAlbumChoices()[tagUID]
	return max(0, slices.IndexFunc(albums, func(x cardAlbum) bool { return x.ID == choice }))
}

type albumDial struct {
	mu     sync.Mutex
	card   rfid.TagEvent
	target PlaybackTarget // what the card itself starts
	albums []cardAlbum
	index  int
	turned bool
	window time.Duration // 0: until another card
	until  time.Time
}

// armAlbumDial follows every newly placed card with a medium: only a card
// with several albums arms it.
func (a *API) armAlbumDial(binding store.RFIDBinding, ev rfid.TagEvent, target PlaybackTarget) {
	var albums []cardAlbum
	index := 0
	if binding.TargetType == artistTargetType {
		albums = a.artistAlbums(binding.TargetID)
		index = a.chosenAlbum(ev.TagUID, albums)
	}
	d := &a.albumDial
	d.mu.Lock()
	defer d.mu.Unlock()
	d.card, d.target = ev, target
	d.albums, d.index, d.turned = albums, index, false
	d.window = time.Duration(a.Store.RFIDAlbumWindow()) * time.Second
	d.until = time.Now().Add(d.window)
}

// turnAlbumDial steps through the albums (+1, -1) or plays the shown one (0).
// A press before turning does nothing.
func (a *API) turnAlbumDial(ctx context.Context, step int) error {
	d := &a.albumDial
	d.mu.Lock()
	if len(d.albums) < 2 || d.window > 0 && time.Now().After(d.until) || step == 0 && !d.turned {
		d.mu.Unlock()
		return nil
	}
	d.until = time.Now().Add(d.window)
	if step != 0 {
		d.index = (d.index + step + len(d.albums)) % len(d.albums)
		d.turned = true
	} else {
		d.turned = false
	}
	album, position, count := d.albums[d.index], d.index+1, len(d.albums)
	card, target := d.card, d.target
	d.mu.Unlock()
	if step != 0 {
		a.publishUIMessage("", fmt.Sprintf("%s  ‹ %d/%d ›", album.Name, position, count), 10000, "album")
		return nil
	}
	if err := a.ExecutePlaybackTarget(ctx, PlaybackTarget{Type: "local-folder", ID: album.ID}); err != nil {
		return err
	}
	// Still this card's playback: lifting it pauses, reading it again does
	// not go back to the stored album.
	a.rememberCardPlayback(card, target)
	return nil
}

func (a *API) registerAlbumCardRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/admin/rfid/cards/{id}/album", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var input struct {
			Album string `json:"album"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		binding, err := a.Store.GetRFIDBindingByID(r.PathValue("id"))
		if err != nil || binding.TargetType != artistTargetType {
			problem(w, http.StatusNotFound, errors.New("this card has no albums to choose"))
			return
		}
		if !slices.ContainsFunc(a.artistAlbums(binding.TargetID), func(x cardAlbum) bool { return x.ID == input.Album }) {
			problem(w, http.StatusBadRequest, errors.New("unknown album"))
			return
		}
		if err := a.Store.SetRFIDAlbumChoice(binding.TagUID, input.Album); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/admin/rfid/album-window", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		jsonResponse(w, http.StatusOK, map[string]int{"seconds": a.Store.RFIDAlbumWindow()})
	})
	mux.HandleFunc("PUT /api/admin/rfid/album-window", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var input struct {
			Seconds int `json:"seconds"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.Store.SaveRFIDAlbumWindow(input.Seconds); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]int{"seconds": input.Seconds})
	})
}
