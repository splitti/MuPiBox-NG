package server

// USB storage as a guest in the library: found by kernel events, mounted
// read-only by the system agent, indexed within limits and gone from every
// list the moment it is unplugged. Favourites, cards and positions of a stick
// stay stored and work again when it returns (its ID and folder IDs are
// stable). Its folders carry the source "usb:<medium>".
import (
	"context"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"

	"golang.org/x/sys/unix"
)

const (
	usbProvider     = "usb-library"
	usbSourcePrefix = "usb:"

	usbMaxEntries    = 50_000
	usbMaxAudioFiles = 20_000
	usbMaxDepth      = 12
	usbMaxHomeTiles  = 60
	usbMaxRetries    = 3
)

// Variables so tests can shorten waits and use their own directory.
var (
	usbMountRoot  = connectivity.USBMountRoot
	usbSettleTime = 800 * time.Millisecond
	usbRetryAfter = 15 * time.Second
	usbIsMounted  = connectivity.USBMounted
	usbWakeTime   = 90 * time.Second
	usbUptime     = func() time.Duration {
		var info unix.Sysinfo_t
		if err := unix.Sysinfo(&info); err != nil {
			return 0
		}
		return time.Duration(info.Uptime) * time.Second
	}
)

type usbAgent interface {
	USBMedia(context.Context) ([]connectivity.USBMedium, error)
	MountUSB(context.Context, string) error
	UnmountUSB(context.Context, string) error
}

type usbMediaState struct {
	mu       sync.Mutex
	media    map[string]*usbEntry
	order    []string
	settings sync.Mutex    // read-change-write of the stored settings
	trigger  chan struct{} // wakes RunUSBMedia after a settings change
	once     sync.Once
	scan     chan struct{} // one stick is indexed at a time
	agent    usbAgent      // tests

	importCancel context.CancelFunc // nil unless an import runs
	importStatus usbImportStatus
}

type usbEntry struct {
	medium  connectivity.USBMedium
	state   string // approval, unsupported, scanning, ready, error
	limited bool
	mounted bool
	albums  int
	quiet   bool // was plugged in already: never starts playing
	failed  int  // attempts so far; retry is set when the next one is due
	retry   bool
	cancel  context.CancelFunc // nil unless scanning or ready
}

func isUSBSource(source string) bool { return strings.HasPrefix(source, usbSourcePrefix) }

func usbFolders(lib *library.Library, source string) []library.Folder {
	var out []library.Folder
	if lib != nil {
		for _, folder := range lib.Folders {
			if folder.Source == source && folder.Kind == "" {
				out = append(out, folder)
			}
		}
	}
	return out
}

func (a *API) usbInit() *usbMediaState {
	a.usb.once.Do(func() {
		a.usb.media = map[string]*usbEntry{}
		a.usb.trigger = make(chan struct{}, 1)
		a.usb.scan = make(chan struct{}, 1)
	})
	return &a.usb
}

func (a *API) usbAgentClient() usbAgent {
	if a.usb.agent != nil {
		return a.usb.agent
	}
	return a.Connectivity
}

func (a *API) wakeUSBMedia() {
	select {
	case a.usbInit().trigger <- struct{}{}:
	default:
	}
}

// RunUSBMedia waits for block device events; between them it costs nothing.
func (a *API) RunUSBMedia(ctx context.Context) {
	if a.Store == nil || a.Connectivity == nil {
		return
	}
	state := a.usbInit()
	go watchBlockDevices(ctx, a.wakeUSBMedia)
	boot, retry := true, usbRetryAfter
	for {
		err := a.reconcileUSBMedia(ctx, boot)
		var again <-chan time.Time
		if err == nil {
			boot, retry = false, usbRetryAfter
		} else if ctx.Err() == nil {
			log.Printf("USB media: %v", err)
			again = time.After(retry)
			retry = min(2*retry, 10*time.Minute)
		}
		select {
		case <-ctx.Done():
			return
		case <-again:
			continue
		case <-state.trigger:
			a.stopVanishedUSB()
		}
		// One stick causes a burst of events; act once it is over.
		for settled := false; !settled; {
			select {
			case <-ctx.Done():
				return
			case <-state.trigger:
				a.stopVanishedUSB()
			case <-time.After(usbSettleTime):
				settled = true
			}
		}
	}
}

// reconcileUSBMedia makes the box match what is plugged in. boot marks media
// that were there before the service started; those never start playing.
func (a *API) reconcileUSBMedia(ctx context.Context, boot bool) error {
	state, agent := a.usbInit(), a.usbAgentClient()
	settings, err := a.Store.LoadUSBMediaSettings()
	if err != nil {
		return err
	}
	// Taken before the list is made: a mount that is finished meanwhile must
	// not look like one that vanished.
	mounted := map[string]bool{}
	state.mu.Lock()
	for id, entry := range state.media {
		mounted[id] = entry.mounted
	}
	state.mu.Unlock()
	plugged := []connectivity.USBMedium{}
	if listed, err := agent.USBMedia(ctx); err != nil {
		return err
	} else {
		for _, medium := range listed {
			if store.ValidUSBMediumID(medium.ID) {
				plugged = append(plugged, medium)
			}
		}
	}
	wanted := func(medium connectivity.USBMedium) string {
		switch {
		case settings.Disabled:
			return "disabled"
		case !medium.Supported:
			return "unsupported"
		case settings.RequireApproval && !settings.Approved(medium.ID):
			return "approval"
		}
		return ""
	}
	find := func(id string) (connectivity.USBMedium, bool) {
		i := slices.IndexFunc(plugged, func(m connectivity.USBMedium) bool { return m.ID == id })
		if i < 0 {
			return connectivity.USBMedium{}, false
		}
		return plugged[i], true
	}
	state.mu.Lock()
	var gone []string
	before := map[string]*usbEntry{} // stays plugged in, only starts over
	for id, entry := range state.media {
		medium, present := find(id)
		// A mount that vanished means the stick was pulled out and back in.
		replugged := entry.cancel != nil && mounted[id] && !medium.Mounted
		changed := entry.cancel != nil && wanted(medium) != "" || entry.cancel == nil && entry.state != wanted(medium) || entry.retry
		if !present || replugged || changed {
			gone = append(gone, id)
		}
		if present && !replugged {
			before[id] = entry
		}
	}
	state.mu.Unlock()
	for _, id := range gone {
		a.removeUSBMedium(ctx, id)
	}
	for _, medium := range plugged {
		state.mu.Lock()
		_, known := state.media[medium.ID]
		state.mu.Unlock()
		if known {
			continue
		}
		reason := wanted(medium)
		if reason != "disabled" {
			a.noteUSBMedium(medium)
		}
		entry := &usbEntry{medium: medium, state: reason, quiet: boot || before[medium.ID] != nil}
		if old := before[medium.ID]; old != nil && old.retry {
			entry.failed, entry.quiet = old.failed, old.quiet
		}
		if reason != "" {
			if medium.Mounted {
				_ = agent.UnmountUSB(ctx, medium.ID)
			}
			state.add(entry)
			continue
		}
		scanCtx, cancel := context.WithCancel(a.backgroundContext())
		entry.state, entry.cancel = "scanning", cancel
		state.add(entry)
		a.runBackground(func(context.Context) { a.indexUSBMedium(scanCtx, entry) })
	}
	return nil
}

func (s *usbMediaState) add(entry *usbEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.media[entry.medium.ID] = entry
	s.order = append(s.order, entry.medium.ID)
}

func (a *API) noteUSBMedium(medium connectivity.USBMedium) {
	a.usb.settings.Lock()
	defer a.usb.settings.Unlock()
	settings, err := a.Store.LoadUSBMediaSettings()
	if err != nil {
		return
	}
	dropped := settings.NoteUSBMedium(medium.ID, medium.Label, time.Now())
	if err := a.Store.SaveUSBMediaSettings(settings); err != nil {
		log.Printf("USB media: %v", err)
		return
	}
	for _, id := range dropped {
		library.ForgetMetadata(filepath.Join(usbMountRoot, id))
	}
}

func (a *API) indexUSBMedium(ctx context.Context, entry *usbEntry) {
	state, id := &a.usb, entry.medium.ID
	select {
	case state.scan <- struct{}{}:
		defer func() { <-state.scan }()
	case <-ctx.Done():
		return
	}
	fail := func(err error) {
		if ctx.Err() != nil {
			return
		}
		log.Printf("USB media: %s: %v", id, err)
		state.mu.Lock()
		entry.state = "error"
		entry.failed++
		attempt := entry.failed
		state.mu.Unlock()
		if attempt > usbMaxRetries {
			return // until it is plugged in again
		}
		time.AfterFunc(usbRetryAfter*time.Duration(attempt), func() {
			state.mu.Lock()
			due := ctx.Err() == nil && state.media[id] == entry
			entry.retry = due
			state.mu.Unlock()
			if due {
				a.wakeUSBMedia()
			}
		})
	}
	if err := a.usbAgentClient().MountUSB(ctx, id); err != nil {
		fail(err)
		return
	}
	state.mu.Lock()
	entry.mounted = true
	state.mu.Unlock()
	started, limited := time.Now(), false
	source, root := usbSourcePrefix+id, filepath.Join(usbMountRoot, id)
	indexed, err := library.ScanExternalWithOptions(library.SourceRoot{ID: source, Root: root, Provider: "usb"},
		library.ScanOptions{Context: ctx, MaxEntries: usbMaxEntries, MaxAudioFiles: usbMaxAudioFiles, MaxDepth: usbMaxDepth, Limited: &limited})
	if err != nil {
		fail(err)
		return
	}
	// Without the mount the scan saw an empty directory or half a stick.
	if mounted, err := usbIsMounted(id); err != nil || !mounted {
		fail(errors.New("medium disappeared while it was read"))
		return
	}
	state.mu.Lock()
	if ctx.Err() != nil || state.media[id] != entry {
		state.mu.Unlock()
		return // removeUSBMedium was faster
	}
	a.replaceUSBFolders(source, root, indexed.Folders)
	entry.state, entry.limited, entry.albums = "ready", limited, len(usbFolders(indexed, source))
	state.mu.Unlock()
	log.Printf("USB media: %s ready in %s: %d folders", id, time.Since(started).Round(10*time.Millisecond), entry.albums)
	if !entry.quiet {
		a.playUSBOnPlug(source)
	}
}

func (a *API) removeUSBMedium(ctx context.Context, id string) {
	state := &a.usb
	state.mu.Lock()
	entry := state.media[id]
	delete(state.media, id)
	state.order = slices.DeleteFunc(state.order, func(other string) bool { return other == id })
	state.mu.Unlock()
	if entry == nil || entry.cancel == nil {
		return
	}
	entry.cancel()
	a.cancelUSBImport(id)
	// Unpublished first, so nothing can start from it after the stop.
	a.replaceUSBFolders(usbSourcePrefix+id, filepath.Join(usbMountRoot, id), nil)
	if a.playingUSBMedium() == id {
		a.stopUSBPlayback()
	}
	if err := a.usbAgentClient().UnmountUSB(ctx, id); err != nil {
		log.Printf("USB media: %s: %v", id, err)
	}
}

// playingUSBMedium returns the ID of the medium the loaded title lies on.
func (a *API) playingUSBMedium() string {
	if a.Player == nil {
		return ""
	}
	status := a.Player.Status()
	if status.Index < 0 || status.Index >= len(status.Queue) || status.State == "stopped" {
		return ""
	}
	relative, inside := strings.CutPrefix(status.Queue[status.Index].Path, usbMountRoot+"/")
	if !inside {
		return ""
	}
	id, _, _ := strings.Cut(relative, "/")
	return id
}

func (a *API) stopUSBPlayback() {
	if err := a.Player.Execute(core.Command{Action: "stop"}); err != nil {
		log.Printf("USB media: stop: %v", err)
	}
}

// stopVanishedUSB does not wait for the events to settle: the player has
// about a second of sound left and would then take the missing file for a
// finished title.
func (a *API) stopVanishedUSB() {
	if id := a.playingUSBMedium(); id != "" {
		if mounted, err := usbIsMounted(id); err == nil && !mounted {
			a.stopUSBPlayback()
		}
	}
}

// replaceUSBFolders swaps the folders of one medium in the published library.
func (a *API) replaceUSBFolders(source, root string, folders []library.Folder) {
	a.libraryPublishMu.Lock()
	defer a.libraryPublishMu.Unlock()
	a.libraryMu.Lock()
	latest := a.Library
	if latest == nil {
		a.libraryMu.Unlock()
		return
	}
	next := &library.Library{Root: latest.Root, Metadata: latest.Metadata}
	next.Roots = slices.DeleteFunc(slices.Clone(latest.Roots), func(other string) bool { return other == root })
	next.Folders = make([]library.Folder, 0, len(latest.Folders)+len(folders))
	for _, folder := range latest.Folders {
		if folder.Source != source {
			next.Folders = append(next.Folders, folder)
		}
	}
	if len(folders) > 0 {
		next.Roots = append(next.Roots, root)
		next.Folders = append(next.Folders, folders...)
		library.SortFolders(next.Folders)
	}
	library.ApplyTrackOrder(next.Folders)
	a.Library = next
	a.libraryMu.Unlock()
	if a.Player != nil {
		a.Player.SetLibrary(next)
	}
}

// keepUSBFolders carries USB media from the published library into one that
// was built from the local and NAS sources only.
func keepUSBFolders(next, latest *library.Library) {
	if latest == nil {
		return
	}
	for _, folder := range latest.Folders {
		if isUSBSource(folder.Source) {
			next.Folders = append(next.Folders, folder)
		}
	}
	for _, root := range latest.Roots {
		if filepath.Dir(root) == usbMountRoot && !slices.Contains(next.Roots, root) {
			next.Roots = append(next.Roots, root)
		}
	}
}

// usbMediaVisible: a profile limited to assigned media does not see a stick
// somebody plugs in, unless a parent allowed that.
func (a *API) usbMediaVisible() bool {
	if a.Store == nil {
		return false
	}
	settings, err := a.Store.LoadUSBMediaSettings()
	if err != nil || settings.Disabled || parentalProviderBlocked(a.parentalSettings(), usbProvider) {
		return false
	}
	return settings.RestrictedProfiles || !profileLibraryRestricted(a.parentalRuntimeSnapshot())
}

// usbOnPlug resolves "by interface": the Phoniebox style has only buttons and
// plays at once, the classic home screen has no room for another row and
// shows a symbol.
func (a *API) usbOnPlug() string {
	settings, err := a.Store.LoadUSBMediaSettings()
	if err == nil && settings.OnPlug != "" {
		return settings.OnPlug
	}
	if a.usbButtonsStyle() {
		return "play"
	}
	if box, err := a.currentSettings(); err == nil && box.ContentDisplay.ClassicHome {
		return "symbol"
	}
	return "row"
}

// usbButtonsStyle reports the "Phoniebox-Style" interface, which is the
// five-button app as the start screen.
func (a *API) usbButtonsStyle() bool {
	if !a.communityAppsEnabled() {
		return false
	}
	id, err := pluginAppManager().Autostart()
	return err == nil && id == "community.five-buttons"
}

func (a *API) playUSBOnPlug(source string) {
	if a.Player == nil || a.usbOnPlug() != "play" || !a.usbMediaVisible() || !a.usbMayStart() {
		return
	}
	folders := usbFolders(a.librarySnapshot(), source)
	if len(folders) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(a.backgroundContext(), 15*time.Second)
	defer cancel()
	// Locks, quiet times and quotas are checked there like for any tap.
	if err := a.ExecutePlaybackTarget(ctx, PlaybackTarget{Provider: usbProvider, Type: "local-folder", ID: folders[0].ID, Name: folders[0].Name, Cover: folders[0].Cover}); err != nil {
		log.Printf("USB media: not started: %v", err)
	}
}

// usbMayStart: never over something loaded, and never for a stick that only
// showed up because the box started or woke.
func (a *API) usbMayStart() bool {
	a.standby.mu.Lock()
	standby := a.standby.active || time.Since(a.standby.wokeAt) < usbWakeTime
	a.standby.mu.Unlock()
	return !standby && usbUptime() > usbWakeTime && a.nowPlaying().State == "stopped"
}

type usbReadyMedium struct{ source, label string }

func (a *API) readyUSBMedia() []usbReadyMedium {
	state := a.usbInit()
	state.mu.Lock()
	defer state.mu.Unlock()
	var out []usbReadyMedium
	for _, id := range state.order {
		if entry := state.media[id]; entry.state == "ready" && entry.albums > 0 {
			out = append(out, usbReadyMedium{usbSourcePrefix + id, firstText(entry.medium.Label, "USB")})
		}
	}
	return out
}

func (a *API) usbRootItem(medium usbReadyMedium) HomeItem {
	folders := usbFolders(a.librarySnapshot(), medium.source)
	return HomeItem{ID: medium.source, Kind: "nas-folder", Title: medium.label, Subtitle: albumCountLabel(a.boxLanguage(), len(folders)),
		Cover: nasPreferredCover(folders), Provider: usbProvider, Capabilities: CapabilitiesForKind("nas-folder"),
		BrowseTarget: &ContentBrowseTarget{Provider: usbProvider, Type: "folder", ID: medium.source}}
}

// usbHomeCategories puts one row per stick in front while it is plugged in.
func (a *API) usbHomeCategories(categories []HomeCategory) []HomeCategory {
	media := a.readyUSBMedia()
	if len(media) == 0 || a.usbOnPlug() == "symbol" || !a.usbMediaVisible() {
		return categories
	}
	usb := HomeCategory{ID: "__usb", Labels: map[string]string{"de": "USB", "en": "USB"}}
	albums := a.localAlbumTapSettings()
	for _, medium := range media {
		row := HomeRow{ID: "__" + medium.source, Labels: map[string]string{"de": medium.label, "en": medium.label}}
		children, err := a.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: usbProvider, Type: "folder", ID: medium.source})
		if err == nil && len(children.Items) <= usbMaxHomeTiles {
			for _, child := range children.Items {
				item := HomeItem{ID: child.ProviderID, Kind: child.ProviderType, Title: child.Name, Subtitle: child.Subtitle, Cover: child.Cover,
					Provider: usbProvider, Capabilities: child.Capabilities, BrowseTarget: child.BrowseTarget, PlaybackTarget: child.PlaybackTarget}
				if child.PlaybackTarget != nil {
					item.Command, item.ResumePolicy = coreFolderCommand(child.PlaybackTarget.ID), "position"
				}
				applyLocalAlbumHome(albums, &item)
				row.Items = append(row.Items, item)
			}
		}
		if len(row.Items) == 0 {
			// Only a folder in the root, or too many for a row of tiles.
			row.Items = a.usbSingleItem(medium)
		}
		for i := range row.Items {
			setHomeItemRequirement(&row.Items[i])
		}
		usb.Rows = append(usb.Rows, row)
	}
	return append([]HomeCategory{usb}, categories...)
}

func (a *API) usbSingleItem(medium usbReadyMedium) []HomeItem {
	folders := usbFolders(a.librarySnapshot(), medium.source)
	if len(folders) != 1 {
		return []HomeItem{a.usbRootItem(medium)}
	}
	folder := folders[0]
	return []HomeItem{{ID: folder.ID, Kind: "local-folder", Title: medium.label, Subtitle: trackCountLabel(a.boxLanguage(), len(folder.Tracks)),
		Cover: folder.Cover, ResumePolicy: "position", Provider: usbProvider, Command: coreFolderCommand(folder.ID), Capabilities: CapabilitiesForKind("local-folder"),
		PlaybackTarget: &PlaybackTarget{Provider: usbProvider, Type: "local-folder", ID: folder.ID, Name: medium.label, Cover: folder.Cover}}}
}

// usbFavoriteAvailable hides favourites of a stick that is not plugged in.
func (a *API) usbFavoriteAvailable(item HomeItem) bool {
	if item.Provider != usbProvider {
		return true
	}
	lib := a.librarySnapshot()
	if lib == nil || !a.usbMediaVisible() {
		return false
	}
	if item.PlaybackTarget != nil {
		_, ok := lib.Folder(item.PlaybackTarget.ID)
		return ok
	}
	return item.BrowseTarget != nil && len(usbFolders(lib, item.BrowseTarget.ID)) > 0
}

type usbMediumView struct {
	ID         string    `json:"id"`
	Label      string    `json:"label"`
	Filesystem string    `json:"filesystem"`
	SizeBytes  int64     `json:"size_bytes"`
	State      string    `json:"state"`
	Limited    bool      `json:"limited"`
	Albums     int       `json:"albums"`
	Item       *HomeItem `json:"item,omitempty"`
}

func (a *API) usbMediumViews() []usbMediumView {
	state := a.usbInit()
	state.mu.Lock()
	defer state.mu.Unlock()
	out := []usbMediumView{}
	for _, id := range state.order {
		entry := state.media[id]
		out = append(out, usbMediumView{ID: id, Label: entry.medium.Label, Filesystem: entry.medium.Filesystem, SizeBytes: entry.medium.SizeBytes,
			State: entry.state, Limited: entry.limited, Albums: entry.albums})
	}
	return out
}

func (a *API) registerUSBMediaRoutes(mux *http.ServeMux) {
	needStore := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if a.Store == nil {
				problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
				return
			}
			next(w, r)
		}
	}
	// For the display: only what this profile may open.
	mux.HandleFunc("GET /api/usb-media", needStore(func(w http.ResponseWriter, _ *http.Request) {
		items, sources, reading := []HomeItem{}, []string{}, false
		if a.usbMediaVisible() {
			for _, medium := range a.readyUSBMedia() {
				sources = append(sources, medium.source)
				item := a.usbSingleItem(medium)[0]
				setHomeItemRequirement(&item)
				items = append(items, item)
			}
			reading = slices.ContainsFunc(a.usbMediumViews(), func(v usbMediumView) bool { return v.State == "scanning" })
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, http.StatusOK, map[string]any{"on_plug": a.usbOnPlug(), "items": items, "sources": sources, "reading": reading})
	}))
	answer := func(w http.ResponseWriter) {
		settings, err := a.Store.LoadUSBMediaSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"settings": settings, "on_plug_effective": a.usbOnPlug(), "media": a.usbMediumViews(), "import": a.usbImportSnapshot()})
	}
	change := func(w http.ResponseWriter, apply func(*store.USBMediaSettings) error) {
		a.usb.settings.Lock()
		settings, err := a.Store.LoadUSBMediaSettings()
		if err == nil {
			err = apply(&settings)
		}
		if err == nil {
			err = a.Store.SaveUSBMediaSettings(settings)
		}
		a.usb.settings.Unlock()
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		a.wakeUSBMedia()
		answer(w)
	}
	a.registerUSBImportRoutes(mux, answer)
	mux.HandleFunc("GET /api/admin/usb-media", needStore(func(w http.ResponseWriter, _ *http.Request) { answer(w) }))
	mux.HandleFunc("PUT /api/admin/usb-media", needStore(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Disabled           bool   `json:"disabled"`
			RequireApproval    bool   `json:"require_approval"`
			OnPlug             string `json:"on_plug"`
			RestrictedProfiles bool   `json:"restricted_profiles"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		change(w, func(s *store.USBMediaSettings) error {
			s.Disabled, s.RequireApproval, s.OnPlug, s.RestrictedProfiles = input.Disabled, input.RequireApproval, input.OnPlug, input.RestrictedProfiles
			return nil
		})
	}))
	mux.HandleFunc("PUT /api/admin/usb-media/known/{id}", needStore(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Approved bool `json:"approved"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		change(w, func(s *store.USBMediaSettings) error {
			i := slices.IndexFunc(s.Known, func(m store.USBKnownMedium) bool { return m.ID == r.PathValue("id") })
			if i < 0 {
				return errors.New("unknown USB medium")
			}
			s.Known[i].Approved = input.Approved
			return nil
		})
	}))
	mux.HandleFunc("DELETE /api/admin/usb-media/known/{id}", needStore(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		change(w, func(s *store.USBMediaSettings) error {
			before := len(s.Known)
			s.Known = slices.DeleteFunc(s.Known, func(m store.USBKnownMedium) bool { return m.ID == id })
			if len(s.Known) == before {
				return errors.New("unknown USB medium")
			}
			library.ForgetMetadata(filepath.Join(usbMountRoot, id))
			return nil
		})
	}))
}
