package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Parents choose a cover themselves from what iTunes, Deezer and Open Library
// offer for their search words. Open Library is asked here only.

type coverOffer struct {
	Source string `json:"source"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Image  string `json:"image"`
}

const coverOffersPerSource = 6

// offers asks all three; a service that fails leaves out its part only.
func (s *coverSearchState) offers(ctx context.Context, term string) ([]coverOffer, error) {
	out := []coverOffer{}
	failed := 0
	add := func(source, title, artist, image string) {
		if u, err := url.Parse(image); err == nil && image != "" && s.imageHost(u) {
			out = append(out, coverOffer{source, title, artist, image})
		}
	}
	read := func(address string, into any) bool {
		raw, err := s.get(ctx, address, coverAnswerLimit)
		if err != nil || json.Unmarshal(raw, into) != nil {
			failed++
			return false
		}
		return true
	}
	limit := strconv.Itoa(coverOffersPerSource)
	var itunes struct {
		Results []struct {
			Title  string `json:"collectionName"`
			Artist string `json:"artistName"`
			Image  string `json:"artworkUrl100"`
		} `json:"results"`
	}
	if read(s.itunes+"?"+url.Values{"media": {"music"}, "entity": {"album"}, "limit": {limit}, "country": {"DE"}, "term": {term}}.Encode(), &itunes) {
		for _, r := range itunes.Results {
			add("iTunes", r.Title, r.Artist, strings.Replace(r.Image, "100x100bb", "600x600bb", 1))
		}
	}
	var deezer struct {
		Data []struct {
			Title  string `json:"title"`
			Image  string `json:"cover_big"`
			Artist struct {
				Name string `json:"name"`
			} `json:"artist"`
		} `json:"data"`
	}
	if read(s.deezer+"?"+url.Values{"limit": {limit}, "q": {term}}.Encode(), &deezer) {
		for _, r := range deezer.Data {
			add("Deezer", r.Title, r.Artist.Name, r.Image)
		}
	}
	var books struct {
		Docs []struct {
			Title   string   `json:"title"`
			Authors []string `json:"author_name"`
			Cover   int      `json:"cover_i"`
		} `json:"docs"`
	}
	if read(s.openlibrary+"?"+url.Values{"limit": {limit}, "fields": {"title,author_name,cover_i"}, "q": {term}}.Encode(), &books) {
		for _, r := range books.Docs {
			if r.Cover > 0 {
				add("Open Library", r.Title, strings.Join(r.Authors, ", "), "https://covers.openlibrary.org/b/id/"+strconv.Itoa(r.Cover)+"-L.jpg?default=false")
			}
		}
	}
	if failed == 3 {
		return nil, errors.New("the cover services cannot be reached")
	}
	return out, nil
}

// chooseCover replaces an album's found picture with the chosen one.
func (a *API) chooseCover(ctx context.Context, folderID, address string) error {
	lib := a.librarySnapshot()
	if lib == nil {
		return errors.New("library unavailable")
	}
	f, ok := lib.Folder(folderID)
	if !ok || f.Kind != "" {
		return errors.New("the album no longer exists")
	}
	s := a.coverSearchRuntime()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	raw, format, err := s.image(ctx, address)
	if err != nil {
		return err
	}
	settings, err := a.Store.CoverSearch()
	if err != nil {
		return err
	}
	// Removes the earlier found picture, also the file written for it.
	_ = a.discardCover(folderID)
	if err := a.ArtworkCache.Delete(userMediaArtworkKey("local-folder", folderID)); err != nil {
		return err
	}
	return a.keepCoverResult(lib, f, raw, format, settings.SaveFile)
}

func (a *API) registerCoverChoiceRoutes(mux *http.ServeMux) {
	ready := func(w http.ResponseWriter) bool {
		if a.Store == nil || a.ArtworkCache == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("artwork cache unavailable"))
			return false
		}
		// Choosing by hand needs no automatic search: only the words the
		// parent typed are sent, and only on their click.
		return true
	}
	mux.HandleFunc("GET /api/admin/cover-search/offers", func(w http.ResponseWriter, r *http.Request) {
		term := strings.TrimSpace(r.URL.Query().Get("q"))
		if !ready(w) {
			return
		}
		if len(term) < 2 || len(term) > 200 {
			problem(w, http.StatusBadRequest, errors.New("enter search words"))
			return
		}
		offers, err := a.coverSearchRuntime().offers(r.Context(), term)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"offers": offers})
	})
	mux.HandleFunc("PUT /api/admin/cover-search/{id}", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Image string `json:"image"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if !ready(w) {
			return
		}
		if err := a.chooseCover(r.Context(), r.PathValue("id"), input.Image); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
}
