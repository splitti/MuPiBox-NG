package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Besides its albums, Immich offers three kinds of collections the box shows
// like an album: the favourites, the memories of the day, and the pictures of
// a person (or of two or three people together). They are chosen in the same
// list as the albums, under ids no Immich album can have. The rules follow
// MuPiBox Classic (MIT). Older box versions ignore these ids.
const (
	immichFavoritesID  = "favorites"
	immichMemoriesID   = "memories"
	immichPeoplePrefix = "people-"
	// More people than this are hardly ever on one picture.
	immichPeopleTogether = 3
	// Names, counts and memories are asked again after this long.
	immichSpecialFor = 10 * time.Minute
	immichPeopleMax  = 2000
)

var immichUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

var (
	immichFavoritesNames = map[string]string{"de": "Favoriten", "en": "Favourites", "es": "Favoritos", "fr": "Favoris",
		"it": "Preferiti", "nl": "Favorieten", "sv": "Favoriter", "cs": "Oblíbené", "da": "Favoritter", "el": "Αγαπημένα",
		"fi": "Suosikit", "nb": "Favoritter", "pl": "Ulubione", "pt": "Favoritos", "ru": "Избранное", "tr": "Favoriler", "uk": "Вибране"}
	immichMemoriesNames = map[string]string{"de": "Erinnerungen", "en": "Memories", "es": "Recuerdos", "fr": "Souvenirs",
		"it": "Ricordi", "nl": "Herinneringen", "sv": "Minnen", "cs": "Vzpomínky", "da": "Minder", "el": "Αναμνήσεις",
		"fi": "Muistot", "nb": "Minner", "pl": "Wspomnienia", "pt": "Memórias", "ru": "Воспоминания", "tr": "Anılar", "uk": "Спогади"}
)

type immichPerson struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	IsHidden bool   `json:"isHidden,omitempty"`
}

type immichMemory struct {
	MemoryAt string        `json:"memoryAt"`
	ShowAt   string        `json:"showAt"`
	HideAt   string        `json:"hideAt"`
	Assets   []immichAsset `json:"assets"`
}

type immichName struct {
	name string
	at   time.Time
}

type immichDay struct {
	day    string
	at     time.Time
	assets []immichAsset
}

// immichPeopleOf returns the people of a "people-<id>[_<id>…]" id, or nil.
func immichPeopleOf(id string) []string {
	rest, ok := strings.CutPrefix(id, immichPeoplePrefix)
	if !ok {
		return nil
	}
	people := strings.Split(rest, "_")
	if len(people) > immichPeopleTogether {
		return nil
	}
	seen := map[string]bool{}
	for _, person := range people {
		if !immichUUID.MatchString(person) || seen[person] {
			return nil
		}
		seen[person] = true
	}
	return people
}

func immichSpecial(id string) bool {
	return id == immichFavoritesID || id == immichMemoriesID || immichPeopleOf(id) != nil
}

// immichFilter is the search that finds the pictures of an album or of one
// of the special collections (not of the memories, which are no search).
func immichFilter(id string) map[string]any {
	if id == immichFavoritesID {
		return map[string]any{"isFavorite": true}
	}
	if people := immichPeopleOf(id); people != nil {
		return map[string]any{"personIds": people}
	}
	return map[string]any{"albumIds": []string{id}}
}

func immichStatus(err error) int {
	var status immichStatusError
	if errors.As(err, &status) {
		return int(status)
	}
	return 0
}

// immichPersonName is empty when Immich no longer knows the person (deleted
// or merged) or the API key may not read people.
func (a *API) immichPersonName(ctx context.Context, cfg immichGalleryConfig, id string) string {
	key := cfg.URL + "\x00" + id
	a.gallery.mu.Lock()
	known, ok := a.gallery.immich.names[key]
	a.gallery.mu.Unlock()
	if ok && time.Since(known.at) < immichSpecialFor {
		return known.name
	}
	var person immichPerson
	if err := immichCall(ctx, cfg, http.MethodGet, "/people/"+url.PathEscape(id), nil, &person); err != nil {
		if status := immichStatus(err); status < 400 || status >= 500 {
			return known.name // not an answer: keep what was known
		}
		person.Name = ""
	}
	name := strings.TrimSpace(person.Name)
	a.gallery.mu.Lock()
	defer a.gallery.mu.Unlock()
	if a.gallery.immich.names == nil || len(a.gallery.immich.names) > 1000 {
		a.gallery.immich.names = map[string]immichName{}
	}
	a.gallery.immich.names[key] = immichName{name: name, at: time.Now()}
	return name
}

// immichMemoryOfDay is for an Immich that cannot be asked for one day: shown
// from showAt to hideAt, or else a memory of this day of an earlier year.
func immichMemoryOfDay(memory immichMemory, now time.Time) bool {
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	show, showErr := time.Parse(time.RFC3339, memory.ShowAt)
	hide, hideErr := time.Parse(time.RFC3339, memory.HideAt)
	if showErr == nil || hideErr == nil {
		return (showErr != nil || !show.After(noon)) && (hideErr != nil || !hide.Before(noon))
	}
	if len(memory.MemoryAt) < 10 {
		return false
	}
	day := now.Format("2006-01-02")
	return memory.MemoryAt[4:10] == day[4:] && memory.MemoryAt[:4] < day[:4]
}

// immichMemories returns the pictures Immich shows as memories today, newest
// year first and each picture once. A key without memory.read, or an Immich
// without memories, has none.
func (a *API) immichMemories(ctx context.Context, cfg immichGalleryConfig, now time.Time) ([]immichAsset, error) {
	day := now.Format("2006-01-02")
	key := cfg.URL + "\x00" + day
	a.gallery.mu.Lock()
	known := a.gallery.immich.memories
	a.gallery.mu.Unlock()
	if known.day == key && time.Since(known.at) < immichSpecialFor {
		return known.assets, nil
	}
	var memories []immichMemory
	err := immichCall(ctx, cfg, http.MethodGet, "/memories?for="+day, nil, &memories)
	if immichStatus(err) == http.StatusBadRequest {
		var all []immichMemory
		if err = immichCall(ctx, cfg, http.MethodGet, "/memories", nil, &all); err == nil {
			memories = memories[:0]
			for _, memory := range all {
				if immichMemoryOfDay(memory, now) {
					memories = append(memories, memory)
				}
			}
		}
	}
	if status := immichStatus(err); status >= 400 && status < 500 && status != http.StatusUnauthorized {
		memories, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	sort.SliceStable(memories, func(i, j int) bool { return memories[i].MemoryAt > memories[j].MemoryAt })
	assets, seen := []immichAsset{}, map[string]bool{}
	for _, memory := range memories {
		for _, asset := range memory.Assets {
			if seen[asset.ID] || asset.IsTrashed || asset.Visibility == "hidden" || asset.Visibility == "locked" {
				continue
			}
			seen[asset.ID] = true
			assets = append(assets, asset)
		}
	}
	a.gallery.mu.Lock()
	a.gallery.immich.memories = immichDay{day: key, at: time.Now(), assets: assets}
	a.gallery.mu.Unlock()
	return assets, nil
}

func immichShown(assets []immichAsset, videos bool) []immichAsset {
	shown := make([]immichAsset, 0, len(assets))
	for _, asset := range assets {
		if gallerySafeName(asset.ID) && (asset.Type == "IMAGE" || videos && asset.Type == "VIDEO") {
			shown = append(shown, asset)
		}
	}
	return shown
}

// immichSpecialAlbum describes one special collection for the album list.
// ok is false when there is nothing to show (no memories today, a person
// Immich no longer knows, no pictures).
func (a *API) immichSpecialAlbum(ctx context.Context, cfg immichGalleryConfig, id string, videos bool) (album galleryAlbum, ok bool) {
	album = galleryAlbum{Source: "immich", SourceName: "Immich", ID: id, Photos: []galleryPhoto{}, Paged: true,
		PhotosURL: "/api/gallery/immich/album/" + url.PathEscape(id)}
	if id == immichMemoriesID {
		assets, err := a.immichMemories(ctx, cfg, time.Now())
		if err != nil {
			return album, false
		}
		shown := immichShown(assets, videos)
		if len(shown) == 0 {
			return album, false
		}
		album.Name, album.Count = a.galleryText(immichMemoriesNames), len(shown)
		album.Cover = immichPhotoURL(cfg, id, shown[0].ID, "preview")
		return album, true
	}
	people := immichPeopleOf(id)
	album.Name = a.galleryText(immichFavoritesNames)
	if people != nil {
		names := make([]string, 0, len(people))
		for _, person := range people {
			name := a.immichPersonName(ctx, cfg, person)
			if name == "" {
				return album, false
			}
			names = append(names, name)
		}
		album.Name = strings.Join(names, " & ")
	}
	// The newest picture is the cover; one person is shown by the face.
	var newest immichSearchResult
	payload := immichFilter(id)
	payload["page"], payload["size"] = 1, 1
	if !videos {
		payload["type"] = "IMAGE"
	}
	if err := immichCall(ctx, cfg, http.MethodPost, "/search/metadata", payload, &newest); err != nil {
		return album, false
	}
	shown := immichShown(newest.Assets.Items, videos)
	if len(shown) == 0 {
		return album, false
	}
	album.Cover = immichPhotoURL(cfg, id, shown[0].ID, "preview")
	if len(people) == 1 {
		album.Cover = immichPhotoURL(cfg, id, people[0], "face")
	}
	// The count has no "changed" mark in Immich, so it is asked again after
	// a while; until the first answer the album shows one picture.
	mark := strconv.FormatInt(time.Now().Unix()/int64(immichSpecialFor/time.Second), 10) + strconv.FormatBool(videos)
	pseudo := immichAlbum{ID: id, AssetCount: 1, UpdatedAt: mark}
	a.gallery.mu.Lock()
	if last, known := a.gallery.immich.counts[id]; known && last.images > 0 {
		pseudo.AssetCount = last.images
		if last.updated == mark {
			pseudo.AssetCount = last.assets
		}
	}
	a.gallery.mu.Unlock()
	album.Count = max(a.immichImageCounts(ctx, cfg, []immichAlbum{pseudo}, videos)[id], 1)
	return album, true
}

func (a *API) immichSpecialAlbums(ctx context.Context, cfg immichGalleryConfig, videos bool) []galleryAlbum {
	ids := []string{}
	for _, id := range cfg.Albums {
		if immichSpecial(id) {
			ids = append(ids, id)
		}
	}
	found := make([]*galleryAlbum, len(ids))
	limit := make(chan struct{}, 4)
	var wait sync.WaitGroup
	for i, id := range ids {
		wait.Add(1)
		go func() {
			defer wait.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			if album, ok := a.immichSpecialAlbum(ctx, cfg, id, videos); ok {
				found[i] = &album
			}
		}()
	}
	wait.Wait()
	albums := []galleryAlbum{}
	for _, album := range found {
		if album != nil {
			albums = append(albums, *album)
		}
	}
	return albums
}

// immichPeople lists the people with a name for the settings page.
func immichPeople(ctx context.Context, cfg immichGalleryConfig) ([]immichPerson, error) {
	people := []immichPerson{}
	for page := 1; page <= 10 && len(people) < immichPeopleMax; page++ {
		var answer struct {
			People      []immichPerson `json:"people"`
			HasNextPage bool           `json:"hasNextPage"`
		}
		if err := immichCall(ctx, cfg, http.MethodGet, "/people?withHidden=false&size=500&page="+strconv.Itoa(page), nil, &answer); err != nil {
			return nil, err
		}
		for _, person := range answer.People {
			person.Name = strings.TrimSpace(person.Name)
			if person.Name != "" && !person.IsHidden && immichUUID.MatchString(person.ID) {
				people = append(people, person)
			}
		}
		if !answer.HasNextPage {
			break
		}
	}
	sort.SliceStable(people, func(i, j int) bool {
		return strings.ToLower(people[i].Name) < strings.ToLower(people[j].Name)
	})
	return people, nil
}
