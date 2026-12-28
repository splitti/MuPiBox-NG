package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
)

// Spoken notes when a card cannot do what was expected: a child who hears
// nothing does not know why.

const (
	announcementPause = 2 * time.Minute
	weakWiFiDBM       = -75
	cardStartLimit    = 10 * time.Second
	spotifyStartLimit = 35 * time.Second
	unknownCardQuiet  = 5 * time.Second
)

// The order of the languages: de, en, es, fr, it, nl, sv.
var announcementDefaults = map[string][7]string{
	"unknown_card": {"Diese Karte kenne ich noch nicht.", "I don't know this card yet.", "Todavía no conozco esta tarjeta.", "Je ne connais pas encore cette carte.", "Questa scheda non la conosco ancora.", "Deze kaart ken ik nog niet.", "Det här kortet känner jag inte än."},
	"no_router":    {"Ich habe keine Verbindung zum WLAN.", "I have no connection to the Wi-Fi.", "No tengo conexión con la red Wi-Fi.", "Je n'ai pas de connexion au Wi-Fi.", "Non ho una connessione Wi-Fi.", "Ik heb geen verbinding met de wifi.", "Jag har ingen anslutning till Wi-Fi."},
	"no_internet":  {"Ich komme gerade nicht ins Internet.", "I can't reach the internet right now.", "Ahora no puedo conectarme a Internet.", "Je n'arrive pas à me connecter à Internet.", "In questo momento non riesco a collegarmi a Internet.", "Ik kom nu niet op internet.", "Jag når inte internet just nu."},
	"weak_wifi":    {"Das WLAN ist sehr schwach. Bitte stell mich näher an den Router.", "The Wi-Fi is very weak. Please put me closer to the router.", "La señal Wi-Fi es muy débil. Acércame al router.", "Le Wi-Fi est très faible. Rapproche-moi de la box Internet.", "Il Wi-Fi è molto debole. Avvicinami al router.", "De wifi is erg zwak. Zet me dichter bij de router.", "Wi-Fi är väldigt svagt. Ställ mig närmare routern."},
	"slow":         {"Das lässt sich gerade nicht laden. Versuch es gleich noch einmal.", "That won't load right now. Try again in a moment.", "Ahora no se puede cargar. Inténtalo de nuevo en un momento.", "Impossible de charger pour le moment. Réessaie dans un instant.", "Ora non si riesce a caricare. Riprova tra poco.", "Dat laden lukt nu niet. Probeer het zo nog eens.", "Det går inte att ladda just nu. Försök igen om en stund."},
	"nas":          {"Der Netzwerkspeicher ist gerade nicht erreichbar.", "The network storage can't be reached right now.", "El almacenamiento en red no está disponible ahora.", "Le stockage réseau n'est pas accessible pour le moment.", "L'archivio di rete non è raggiungibile al momento.", "De netwerkopslag is nu niet bereikbaar.", "Nätverkslagringen går inte att nå just nu."},
	"spotify":      {"Spotify ist gerade nicht erreichbar.", "Spotify can't be reached right now.", "Spotify no está disponible ahora.", "Spotify n'est pas accessible pour le moment.", "Spotify non è raggiungibile al momento.", "Spotify is nu niet bereikbaar.", "Spotify går inte att nå just nu."},
	"battery":      {"Bitte steck mich zum Laden an.", "Please plug me in to charge.", "Por favor, enchúfame para cargar.", "Branche-moi pour me recharger, s'il te plaît.", "Collegami per ricaricarmi, per favore.", "Sluit me aan om op te laden.", "Koppla in mig så jag kan laddas."},
}

func defaultAnnouncement(key, language string) string {
	index := map[string]int{"de": 0, "en": 1, "es": 2, "fr": 3, "it": 4, "nl": 5, "sv": 6}
	i, ok := index[language]
	if !ok {
		i = 1
	}
	return announcementDefaults[key][i]
}

type announcer struct {
	mu       sync.Mutex
	last     map[string]time.Time
	busy     bool
	cancel   context.CancelFunc // start check of the latest card
	slot     int                // its reader
	unknown  string
	unknowAt time.Time
	// speak renders and plays a sentence; tests replace it.
	speak func(ctx context.Context, key, text string) error
}

func (a *API) speakAnnouncement(ctx context.Context, key, text string) error {
	manager := a.CurrentTTSManager()
	if manager == nil {
		return errors.New("speech output is not set up")
	}
	path, err := manager.ResolveSpeech(ctx, "announcement", key, text)
	if err != nil {
		return err
	}
	// The file stays in the speech cache for the next time.
	return a.playTestClip(path, func() {})
}

// announce speaks one note if a parent switched it on and the box may make a
// sound now. It never blocks the caller.
func (a *API) announce(key string) {
	if a.Store == nil {
		return
	}
	list, err := a.Store.Announcements()
	if err != nil || !list[key].Enabled {
		return
	}
	// Standby, quiet times, limits and mute are silent.
	if a.StandbyActive() || a.currentBoxVolume() == 0 || a.parentalPlaybackAllowed("local-library") != nil {
		return
	}
	n := &a.announcements
	n.mu.Lock()
	defer n.mu.Unlock()
	// Every placing of an unknown card answers; the rest at most now and then.
	if n.busy || key != "unknown_card" && time.Since(n.last[key]) < announcementPause {
		return
	}
	if n.last == nil {
		n.last = map[string]time.Time{}
	}
	n.busy, n.last[key] = true, time.Now()
	speak := n.speak
	if speak == nil {
		speak = a.speakAnnouncement
	}
	text := list[key].Text
	if text == "" {
		text = defaultAnnouncement(key, a.boxLanguage())
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := speak(ctx, key, text); err != nil {
			log.Printf("announcement %s: %v", key, err)
		}
		n.mu.Lock()
		n.busy = false
		n.mu.Unlock()
	}()
}

// unknownCard answers once per placing: readers report a resting card again
// and again.
func (a *API) unknownCard(uid string) {
	n := &a.announcements
	n.mu.Lock()
	again := n.unknown == uid && time.Since(n.unknowAt) < unknownCardQuiet
	n.unknown, n.unknowAt = uid, time.Now()
	n.mu.Unlock()
	if !again {
		a.announce("unknown_card")
	}
}

// cardGone lets a lifted card answer again. Where lifting stops the medium,
// it also ends the start check of that reader's card.
func (a *API) cardGone(slot int) {
	stops := a.rfidRemoveAction() != ""
	n := &a.announcements
	n.mu.Lock()
	defer n.mu.Unlock()
	n.unknown = ""
	if n.cancel != nil && stops && n.slot == slot {
		n.cancel()
		n.cancel = nil
	}
}

func targetProvider(target PlaybackTarget) string {
	switch {
	case target.Provider != "":
		return target.Provider
	case strings.HasPrefix(target.Type, "spotify-"):
		return "spotify"
	case strings.HasPrefix(target.Type, "local-"):
		return "local-library"
	case strings.HasPrefix(target.Type, "radio"):
		return "radio"
	case strings.HasPrefix(target.Type, "podcast"):
		return "podcast"
	case strings.HasPrefix(target.Type, "ard-"):
		return "ard-sounds"
	case strings.HasPrefix(target.Type, "audible"):
		return "audible"
	}
	return target.Type
}

// cardTrouble names what is in the way of a card's medium.
func (a *API) cardTrouble(target PlaybackTarget) string {
	provider := targetProvider(target)
	if provider == "local-library" {
		if lib := a.librarySnapshot(); lib != nil {
			if f, ok := lib.Folder(target.ID); ok && len(f.Tracks) > 0 && f.Tracks[0].Provider == "nas" {
				return "nas"
			}
		}
		return "slow"
	}
	need := homeItemRequirement(HomeItem{Provider: provider})
	if need == requiresOffline {
		return "slow"
	}
	status := a.currentSystemStatus()
	switch {
	case !status.Online:
		return "no_router"
	case need != requiresNetwork && !status.Internet:
		return "no_internet"
	case need == requiresSpotify:
		return "spotify"
	}
	return "slow"
}

// cardFailed speaks about a card whose medium did not start. A refusal by the
// parental rules stays silent.
func (a *API) cardFailed(target PlaybackTarget, err error) {
	if errors.Is(err, errParentalPlaybackLocked) || errors.Is(err, errOutsideLibrary) || strings.HasPrefix(err.Error(), "parental control") {
		return
	}
	a.announce(a.cardTrouble(target))
}

// watchCardStart listens a while after a card until something is heard.
func (a *API) watchCardStart(target PlaybackTarget, slot int) {
	provider := targetProvider(target)
	if a.Player == nil || provider == "music-assistant" || provider == "tidal" && target.URI != "" {
		return
	}
	limit := cardStartLimit
	if provider == "spotify" {
		limit = spotifyStartLimit
	}
	session := a.localPlaybackSession()
	ctx, cancel := context.WithCancel(a.backgroundContext())
	n := &a.announcements
	n.mu.Lock()
	if n.cancel != nil {
		n.cancel()
	}
	n.cancel, n.slot = cancel, slot
	n.mu.Unlock()
	a.backgroundWG.Add(1)
	go func() {
		defer a.backgroundWG.Done()
		defer cancel()
		a.checkCardStart(ctx, target, session, limit, time.Second)
	}()
}

// checkCardStart speaks only if nothing was heard until the limit: a short
// clip, a pause or a stop by hand afterwards is no trouble.
func (a *API) checkCardStart(ctx context.Context, target PlaybackTarget, session uint64, limit, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	for {
		if a.localPlaybackSession() != session {
			return // something else was chosen
		}
		if a.cardHeard(target) {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			a.announce(a.cardTrouble(target))
			return
		case <-ticker.C:
		}
	}
	if homeItemRequirement(HomeItem{Provider: targetProvider(target)}) != requiresOffline {
		if wifi := a.currentSystemStatus().WiFi; wifi.Connected && wifi.SignalDBM != 0 && wifi.SignalDBM < weakWiFiDBM {
			a.announce("weak_wifi")
		}
	}
}

func (a *API) cardHeard(target PlaybackTarget) bool {
	if targetProvider(target) == "spotify" {
		return a.Spotify != nil && a.Spotify.Status().Playing()
	}
	state := a.Player.Status().State
	return state == "playing" || state == "paused"
}

func (a *API) registerAnnouncementRoutes(mux *http.ServeMux) {
	answer := func(w http.ResponseWriter) {
		list, err := a.Store.Announcements()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		items := []map[string]any{}
		for _, key := range store.AnnouncementKeys {
			items = append(items, map[string]any{"key": key, "enabled": list[key].Enabled, "text": list[key].Text,
				"default_text": defaultAnnouncement(key, a.boxLanguage())})
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items, "speech_ready": a.CurrentTTSManager() != nil})
	}
	mux.HandleFunc("GET /api/admin/announcements", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		answer(w)
	})
	mux.HandleFunc("PUT /api/admin/announcements", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var input struct {
			Items map[string]store.Announcement `json:"items"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.Store.SaveAnnouncements(input.Items); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		answer(w)
	})
}
