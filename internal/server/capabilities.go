package server

import (
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"mupibox/internal/store"
)

// validArtworkFile restricts GET /api/artwork/{file} to exactly the shape
// internal/artwork.Cache writes (a 32-hex-char key hash plus a known image
// extension) -- an admin session's browser is the only caller, but this
// still closes off any path-traversal-shaped input before it ever reaches
// the filesystem, the same defensive rule already applied to RFID's
// device_path (see internal/server/rfid.go's validRFIDDevicePath).
var validArtworkFile = regexp.MustCompile(`^[0-9a-f]{32}\.(jpg|png|webp|gif)$`)

// registerArtworkRoutes serves cached provider artwork (see
// internal/artwork and cacheSpotifyArtwork) so QML/admin/webplayer all load
// the same locally-cached file by URL instead of hot-linking the provider's
// CDN on every render. A cache miss (unknown/not-yet-downloaded file) is a
// plain 404 -- callers already have a remote-URL/placeholder fallback for
// that, see spotifyItemCover.
func (a *API) registerArtworkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/artwork/preview", func(w http.ResponseWriter, r *http.Request) {
		if a.ArtworkCache == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("artwork cache is not available"))
			return
		}
		remote := strings.TrimSpace(r.URL.Query().Get("url"))
		key := strings.TrimSpace(r.URL.Query().Get("key"))
		if remote == "" || key == "" {
			problem(w, http.StatusBadRequest, errors.New("artwork preview requires key and url"))
			return
		}
		if !a.AllowInsecureArtworkURLs {
			if err := validateArtworkCoverURL(remote); err != nil {
				problem(w, http.StatusBadRequest, err)
				return
			}
		}
		diskPath, err := a.ArtworkCache.Fetch(r.Context(), "admin-preview:"+key, remote)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		http.Redirect(w, r, "/api/artwork/"+filepath.Base(diskPath), http.StatusTemporaryRedirect)
	})

	mux.HandleFunc("GET /api/artwork/{file}", func(w http.ResponseWriter, r *http.Request) {
		if a.ArtworkCache == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("artwork cache is not available"))
			return
		}
		file := r.PathValue("file")
		if !validArtworkFile.MatchString(file) {
			problem(w, http.StatusBadRequest, errors.New("invalid artwork file name"))
			return
		}
		http.ServeFile(w, r, filepath.Join(a.ArtworkCache.Dir, file))
	})
}

// MediaCapabilities is the provider-neutral capability set the admin
// portal and QML use to decide what to offer for one media/provider item
// (RFID-assign button, artwork slot, browse-vs-play tap target), instead
// of hardcoding provider/type string checks ("if kind == spotify-album")
// at each call site -- see docs "Target-Typen über Capability/Media-Type
// entscheiden".
type MediaCapabilities struct {
	CanBrowse   bool `json:"can_browse"`
	CanPlay     bool `json:"can_play"`
	CanBindRFID bool `json:"can_bind_rfid"`
	HasArtwork  bool `json:"has_artwork"`
	CanTTS      bool `json:"can_tts"`
}

// CapabilitiesForKind returns the capability set for a HomeItem/content
// "kind" ("local-folder", "spotify-artist", "spotify-album",
// "spotify-playlist", "spotify-show", "spotify-episode", "spotify-track"). An unrecognized kind gets the
// all-false zero value, never a guess. CanBindRFID always defers to
// store.BindableRFIDTargetType so this never drifts out of sync with what
// the store layer actually accepts.
func CapabilitiesForKind(kind string) MediaCapabilities {
	switch kind {
	case "media-collection":
		return MediaCapabilities{CanBrowse: true, HasArtwork: true, CanTTS: true}
	case "piano-app", "tonstudio-app", "games-app", "coloring-book-app", "gallery-app":
		return MediaCapabilities{HasArtwork: true}
	case "random-playback-app":
		return MediaCapabilities{CanPlay: true, HasArtwork: true}
	case "local-folder":
		return MediaCapabilities{
			CanPlay: true, CanBindRFID: store.BindableRFIDTargetType("local-folder"), CanTTS: true,
		}
	case "local-playlist", "local-metadata-album", "local-metadata-episode":
		return MediaCapabilities{
			CanPlay: true, CanBindRFID: store.BindableRFIDTargetType("local-folder"), HasArtwork: true, CanTTS: true,
		}
	case "local-directory", "local-metadata-root", "local-metadata-category", "local-metadata-artist", "local-metadata-series":
		return MediaCapabilities{CanBrowse: true, HasArtwork: true, CanTTS: false}
	case "nas-folder":
		return MediaCapabilities{CanBrowse: true}
	case "audible-book":
		return MediaCapabilities{CanPlay: true, CanBindRFID: store.BindableRFIDTargetType("audible-book"), HasArtwork: true}
	case audiobookshelfTargetType:
		return MediaCapabilities{CanPlay: true, CanBindRFID: store.BindableRFIDTargetType(audiobookshelfTargetType), HasArtwork: true}
	case "audible-collection":
		return MediaCapabilities{CanBrowse: true, HasArtwork: true}
	case "spotify-artist":
		return MediaCapabilities{
			CanBrowse: true, CanBindRFID: store.BindableRFIDTargetType("spotify-artist"), HasArtwork: true, CanTTS: true,
		}
	case "spotify-album":
		return MediaCapabilities{
			CanBrowse: true, CanPlay: true, CanBindRFID: store.BindableRFIDTargetType("spotify-album"), HasArtwork: true, CanTTS: true,
		}
	case "spotify-playlist":
		return MediaCapabilities{
			CanBrowse: true, CanPlay: true, CanBindRFID: store.BindableRFIDTargetType("spotify-playlist"), HasArtwork: true, CanTTS: true,
		}
	case "spotify-show":
		return MediaCapabilities{CanBrowse: true, HasArtwork: true, CanTTS: true}
	case "spotify-episode":
		return MediaCapabilities{CanPlay: true, HasArtwork: true, CanTTS: true}
	case "spotify-track":
		// Not addable as a standalone navigation item today (see
		// registerSpotifyRoutes' POST /api/admin/spotify/resolve, which
		// rejects a bare track URL), so CanBindRFID stays false even
		// though "spotify-track" is not itself in the RFID target-type
		// list -- there is nothing to bind yet.
		return MediaCapabilities{CanPlay: true, HasArtwork: true, CanTTS: true}
	case "radio-station":
		// Never a browse container, unlike spotify-artist/-album/-playlist
		// -- a station is a single stream, so CanBrowse stays false.
		return MediaCapabilities{
			CanPlay: true, CanBindRFID: store.BindableRFIDTargetType("radio-station"), HasArtwork: true, CanTTS: true,
		}
	case "tidal-library", "tidal-favorites", "tidal-artist", "tidal-album", "tidal-playlist":
		return MediaCapabilities{CanBrowse: true, HasArtwork: true}
	case "tidal-track":
		return MediaCapabilities{CanPlay: true, HasArtwork: true}
	case "podcast-feed":
		return MediaCapabilities{CanBrowse: true, HasArtwork: true, CanTTS: true}
	case "podcast-episode":
		return MediaCapabilities{CanPlay: true, HasArtwork: true, CanTTS: true}
	case "ard-sounds-show":
		return MediaCapabilities{CanBrowse: true, HasArtwork: true, CanTTS: true}
	case "ard-sounds-episode":
		return MediaCapabilities{CanPlay: true, CanBindRFID: store.BindableRFIDTargetType("ard-sounds-episode"), HasArtwork: true, CanTTS: true}
	default:
		return MediaCapabilities{}
	}
}
