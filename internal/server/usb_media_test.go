package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

const (
	stickA = "usb-00000000000000aa"
	stickB = "usb-00000000000000bb"
)

// fakeUSBAgent behaves like the system agent: "mounting" reveals the stick's
// directory below the mount root.
type fakeUSBAgent struct {
	mu      sync.Mutex
	root    string
	sticks  map[string]string // ID -> content directory
	mounted map[string]bool
	mounts  int
	fails   int // mounts that fail before one works
	block   chan struct{}
}

func (f *fakeUSBAgent) USBMedia(context.Context) ([]connectivity.USBMedium, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []connectivity.USBMedium{{ID: "../etc", Supported: true}} // must be ignored
	for _, id := range []string{stickA, stickB} {
		if _, ok := f.sticks[id]; ok {
			out = append(out, connectivity.USBMedium{ID: id, Label: "Stick " + id[len(id)-1:], Filesystem: "vfat", SizeBytes: 1, Supported: true, Mounted: f.mounted[id]})
		}
	}
	return out, nil
}

func (f *fakeUSBAgent) MountUSB(ctx context.Context, id string) error {
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	content, ok := f.sticks[id]
	if !ok {
		return errors.New("gone")
	}
	if f.fails > 0 {
		f.fails--
		return errors.New("busy")
	}
	f.mounts++
	f.mounted[id] = true
	return os.CopyFS(filepath.Join(f.root, id), os.DirFS(content))
}

func (f *fakeUSBAgent) UnmountUSB(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mounted[id] = false
	return os.RemoveAll(filepath.Join(f.root, id))
}

func (f *fakeUSBAgent) unplug(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sticks, id)
	f.mounted[id] = false
	_ = os.RemoveAll(filepath.Join(f.root, id))
}

func usbTestContent(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, file := range files {
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func usbTestAPI(t *testing.T, parental store.ParentalControlSettings) (*API, *fakeUSBAgent) {
	t.Helper()
	root := t.TempDir()
	agent := &fakeUSBAgent{root: root, sticks: map[string]string{}, mounted: map[string]bool{}}
	oldRoot, oldMounted, oldUptime, oldRetry := usbMountRoot, usbIsMounted, usbUptime, usbRetryAfter
	usbUptime = func() time.Duration { return time.Hour }
	usbMountRoot = root
	usbIsMounted = func(id string) (bool, error) {
		agent.mu.Lock()
		defer agent.mu.Unlock()
		return agent.mounted[id], nil
	}
	local, err := library.Scan(usbTestContent(t, "Eigene/Drachen/1.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	player, err := core.New(local, &clockBackend{duration: 200}, 60)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Store: parentalTestSettings(t, parental), Player: player, Library: local}
	api.usb.agent = agent
	enableLibrarySearchTest(t, api.Store)
	t.Cleanup(func() {
		api.Shutdown()
		usbMountRoot, usbIsMounted, usbUptime, usbRetryAfter = oldRoot, oldMounted, oldUptime, oldRetry
	})
	return api, agent
}

func usbSettle(t *testing.T, api *API, boot bool) {
	t.Helper()
	if err := api.reconcileUSBMedia(context.Background(), boot); err != nil {
		t.Fatal(err)
	}
	api.backgroundWG.Wait()
}

func usbHomeTitles(api *API) string {
	titles := []string{}
	for _, category := range api.Home().Categories {
		if category.ID == "__usb" {
			for _, row := range category.Rows {
				for _, item := range row.Items {
					titles = append(titles, item.Title)
				}
			}
		}
	}
	return strings.Join(titles, "|")
}

func TestUSBMediumComesAndGoes(t *testing.T) {
	api, agent := usbTestAPI(t, store.ParentalControlSettings{})
	agent.sticks[stickA] = usbTestContent(t, "Drachen/Folge 1/1.mp3", "Drachen/Folge 2/1.mp3", "Lieder/a.mp3", "Lieder/b.mp3")
	usbSettle(t, api, true)
	if got := usbHomeTitles(api); got != "Drachen|Lieder" {
		t.Fatalf("home %q", got)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/usb-media", ""); !strings.Contains(w.Body.String(), `"sources":["usb:`+stickA+`"]`) {
		t.Errorf("display state: %s", w.Body.String())
	}
	// A stick needs no network: its tiles stay usable without Wi-Fi.
	tiles := 0
	for _, category := range api.Home().Categories {
		for _, row := range category.Rows {
			for _, item := range row.Items {
				if item.Provider != usbProvider {
					continue
				}
				tiles++
				if item.Requires != requiresOffline {
					t.Errorf("%s requires %q", item.Title, item.Requires)
				}
			}
		}
	}
	if tiles == 0 {
		t.Fatal("no USB tiles in the home data")
	}
	media := ttsRequest(t, api.Handler(), http.MethodGet, "/api/usb-media", "")
	if body := media.Body.String(); !strings.Contains(body, `"requires":"offline"`) || strings.Contains(body, `"requires":"network"`) {
		t.Errorf("USB list: %s", body)
	}
	if got := searchNames(t, api, "folge"); got != "Folge 1|Folge 2" {
		t.Errorf("search %q", got)
	}
	children, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: usbProvider, Type: "folder", ID: usbSourcePrefix + stickA, Path: "Drachen"})
	if err != nil || len(children.Items) != 2 || children.Items[0].PlaybackTarget == nil || children.Items[0].PlaybackTarget.Provider != usbProvider {
		t.Fatalf("browse %v %+v", err, children.Items)
	}
	// It is no NAS source, whatever the shared browser code allows.
	if _, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: "nas-library", Type: "folder", ID: usbSourcePrefix + stickA}); err == nil {
		t.Error("browsed as NAS")
	}
	target := *children.Items[0].PlaybackTarget
	h := api.Handler()
	favorite, _ := json.Marshal(map[string]any{"item": map[string]any{"id": target.ID, "title": "Folge 1", "provider": usbProvider, "playback_target": target}})
	if w := ttsRequest(t, h, http.MethodPost, "/api/favorites/toggle", string(favorite)); w.Code != http.StatusOK {
		t.Fatalf("favorite: %s", w.Body.String())
	}
	if err := api.ExecutePlaybackTarget(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if status := api.Player.Status(); status.State != "playing" || status.Queue[0].Provider != "usb" {
		t.Fatalf("status %+v", status)
	}
	// Rescans of the other sources leave the stick alone.
	if err := api.rescanNASLibrary(); err != nil {
		t.Fatal(err)
	}
	if err := api.rescanLibrary(); err != nil {
		t.Fatal(err)
	}
	if got := usbHomeTitles(api); got != "Drachen|Lieder" {
		t.Fatalf("after rescan: home %q", got)
	}
	if err := api.librarySnapshot().Validate(filepath.Join(usbMountRoot, stickA, "Lieder", "a.mp3")); err != nil {
		t.Fatalf("after rescan: %v", err)
	}

	content := agent.sticks[stickA]
	agent.unplug(stickA)
	usbSettle(t, api, false)
	if status := api.Player.Status(); status.State != "stopped" {
		t.Errorf("still %s", status.State)
	}
	if got := usbHomeTitles(api) + searchNames(t, api, "folge"); got != "" {
		t.Errorf("left behind %q", got)
	}
	for _, folder := range api.librarySnapshot().Folders {
		if folder.Source != "" {
			t.Errorf("folder left behind: %s", folder.Relative)
		}
	}
	if slices.Contains(api.librarySnapshot().Roots, filepath.Join(usbMountRoot, stickA)) {
		t.Error("mount point is still a media root")
	}
	favorites := func() int { items, _, _ := api.favoriteItems(); return len(items) }
	if favorites() != 0 {
		t.Error("favorite of a missing stick is offered")
	}
	if err := api.ExecutePlaybackTarget(context.Background(), target); err == nil {
		t.Error("played from a missing stick")
	}
	agent.sticks[stickA] = content
	usbSettle(t, api, false)
	if favorites() != 1 {
		t.Error("favorite did not come back")
	}
	if err := api.ExecutePlaybackTarget(context.Background(), target); err != nil {
		t.Errorf("same card or favorite after replugging: %v", err)
	}
}

func TestUSBReplugWithinOneBurstReadsAgain(t *testing.T) {
	api, agent := usbTestAPI(t, store.ParentalControlSettings{})
	agent.sticks[stickA] = usbTestContent(t, "Alt/1.mp3")
	usbSettle(t, api, true)
	agent.sticks[stickA] = usbTestContent(t, "Neu/1.mp3")
	_ = agent.UnmountUSB(context.Background(), stickA)
	usbSettle(t, api, false)
	usbSettle(t, api, false)
	if got := usbHomeTitles(api); got != "Neu" || agent.mounts != 2 {
		t.Errorf("home %q after %d mounts", got, agent.mounts)
	}
	if got := searchNames(t, api, "neu"); got != "Neu" {
		t.Errorf("search %q", got)
	}
}

func TestUSBFilesWithoutFolders(t *testing.T) {
	api, agent := usbTestAPI(t, store.ParentalControlSettings{})
	agent.sticks[stickA] = usbTestContent(t, "1.mp3", "2.mp3")
	agent.sticks[stickB] = usbTestContent(t, "readme.txt")
	usbSettle(t, api, true)
	if got := usbHomeTitles(api); got != "Stick a" {
		t.Errorf("home %q", got)
	}
}

func TestUSBMediumPulledWhileItIsRead(t *testing.T) {
	api, agent := usbTestAPI(t, store.ParentalControlSettings{})
	agent.block = make(chan struct{})
	agent.sticks[stickA] = usbTestContent(t, "Drachen/1.mp3")
	if err := api.reconcileUSBMedia(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	agent.unplug(stickA)
	usbSettle(t, api, false) // hangs if the scan is not cancelled
	if got := usbHomeTitles(api); got != "" || len(api.usbMediumViews()) != 0 {
		t.Errorf("home %q, media %+v", got, api.usbMediumViews())
	}
}

func TestUSBApprovalAndProfiles(t *testing.T) {
	api, agent := usbTestAPI(t, store.ParentalControlSettings{})
	h := api.Handler()
	put := func(path, body string) {
		t.Helper()
		if w := ttsRequest(t, h, http.MethodPut, path, body); w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		usbSettle(t, api, false)
	}
	put("/api/admin/usb-media", `{"require_approval":true}`)
	agent.sticks[stickA] = usbTestContent(t, "Drachen/1.mp3")
	usbSettle(t, api, false)
	if agent.mounts != 0 || usbHomeTitles(api) != "" || api.usbMediumViews()[0].State != "approval" {
		t.Fatalf("not approved, but mounts=%d media=%+v", agent.mounts, api.usbMediumViews())
	}
	put("/api/admin/usb-media/known/"+stickA, `{"approved":true}`)
	if usbHomeTitles(api) == "" {
		t.Fatal("approved stick missing")
	}
	folder := usbFolders(api.librarySnapshot(), usbSourcePrefix+stickA)[0]
	progress := store.Progress{Provider: "usb", ContextID: folder.ID, MediaID: folder.Tracks[0].ID, PositionMS: 60_000, DurationMS: 200_000}
	if _, ok := api.localResumeItem(progress); !ok {
		t.Error("no resume without a restricted profile")
	}
	runtime := store.NormalizeParentalRuntime(store.ParentalRuntimeState{})
	runtime.Profiles = map[string]store.ParentalProfile{"kid": store.NormalizeParentalProfile(store.ParentalProfile{Name: "Kid", LibraryRestricted: true})}
	runtime.ActiveProfile = "kid"
	if err := api.Store.SaveParentalRuntime(runtime); err != nil {
		t.Fatal(err)
	}
	restricted := &API{Store: api.Store, Library: api.Library}
	restricted.usbInit().media, restricted.usb.order = api.usb.media, api.usb.order
	if restricted.usbMediaVisible() || usbHomeTitles(restricted) != "" || searchNames(t, restricted, "drachen") != "" {
		t.Error("a profile with assigned media sees the stick")
	}
	if _, err := restricted.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: usbProvider, Type: "folder", ID: usbSourcePrefix + stickA}); err == nil {
		t.Error("that profile can browse the stick")
	}
	if w := ttsRequest(t, restricted.Handler(), http.MethodGet, "/api/nas/content/"+usbSourcePrefix+stickA+"/children", ""); w.Code == http.StatusOK {
		t.Errorf("that profile can browse the stick through the NAS route: %s", w.Body.String())
	}
	if _, ok := restricted.localResumeItem(progress); ok {
		t.Error("that profile is offered to resume from the stick")
	}
	put("/api/admin/usb-media", `{"require_approval":true,"restricted_profiles":true}`)
	if !restricted.usbMediaVisible() || usbHomeTitles(restricted) == "" {
		t.Error("allowed for restricted profiles, still hidden")
	}
	put("/api/admin/usb-media/known/"+stickA, `{"approved":false}`)
	if agent.mounted[stickA] || usbHomeTitles(api) != "" {
		t.Error("approval withdrawn, still mounted")
	}
	put("/api/admin/usb-media", `{"disabled":true}`)
	if agent.mounted[stickA] {
		t.Error("switched off, still mounted")
	}
	if w := ttsRequest(t, h, http.MethodPut, "/api/admin/usb-media", `{"on_plug":"explode"}`); w.Code != http.StatusBadRequest {
		t.Errorf("invalid behaviour: %d", w.Code)
	}
}

func TestBlockedLocalMediaBlocksUSB(t *testing.T) {
	api, agent := usbTestAPI(t, store.ParentalControlSettings{Enabled: true, BlockedProviders: []string{"local-library"}})
	agent.sticks[stickA] = usbTestContent(t, "Drachen/1.mp3")
	usbSettle(t, api, true)
	folders := usbFolders(api.librarySnapshot(), usbSourcePrefix+stickA)
	if len(folders) != 1 || usbHomeTitles(api) != "" || searchNames(t, api, "drachen") != "" {
		t.Fatalf("folders %d, home %q", len(folders), usbHomeTitles(api))
	}
	for _, provider := range []string{usbProvider, ""} {
		if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Provider: provider, Type: "local-folder", ID: folders[0].ID}); err == nil {
			t.Errorf("provider %q: played although local media are blocked", provider)
		}
	}
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Resume: &ResumeTarget{Provider: "usb", ContextID: folders[0].ID, MediaID: folders[0].Tracks[0].ID}}); err == nil {
		t.Error("resumed although local media are blocked")
	}
}

func TestUSBStartsPlayingOnlyWhenAsked(t *testing.T) {
	api, agent := usbTestAPI(t, store.ParentalControlSettings{})
	if err := api.Store.SaveUSBMediaSettings(store.USBMediaSettings{OnPlug: "play"}); err != nil {
		t.Fatal(err)
	}
	playing := func() string {
		if status := api.Player.Status(); status.State == "playing" {
			return status.Folder
		}
		return ""
	}
	agent.sticks[stickA] = usbTestContent(t, "Folge 10/1.mp3", "Folge 2/1.mp3")
	usbSettle(t, api, true)
	if playing() != "" {
		t.Fatal("a stick that was there at the start began to play")
	}
	agent.unplug(stickA)
	usbSettle(t, api, false)
	agent.sticks[stickA] = usbTestContent(t, "Folge 10/1.mp3", "Folge 2/1.mp3")
	usbSettle(t, api, false)
	if playing() != "Folge 2" {
		t.Fatalf("playing %q", playing())
	}
	agent.sticks[stickB] = usbTestContent(t, "Andere/1.mp3")
	usbSettle(t, api, false)
	if playing() != "Folge 2" {
		t.Errorf("a second stick interrupted: %q", playing())
	}
	replug := func() {
		t.Helper()
		content := agent.sticks[stickB]
		agent.unplug(stickB)
		usbSettle(t, api, false)
		agent.sticks[stickB] = content
		usbSettle(t, api, false)
	}
	if err := api.Player.Execute(core.Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	replug()
	if status := api.Player.Status(); status.State != "paused" || status.Folder != "Folge 2" {
		t.Errorf("paused title was replaced: %s %q", status.State, status.Folder)
	}
	if err := api.Player.Execute(core.Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	api.standby.wokeAt = time.Now()
	replug()
	if playing() != "" {
		t.Errorf("began to play after waking: %q", playing())
	}
	api.standby.wokeAt = time.Time{}
	usbUptime = func() time.Duration { return 20 * time.Second }
	replug()
	if playing() != "" {
		t.Errorf("began to play while the box was starting: %q", playing())
	}
	usbUptime = func() time.Duration { return time.Hour }
	replug()
	if playing() != "Andere" {
		t.Errorf("playing %q", playing())
	}
}

func TestUSBKnownMediaAreBounded(t *testing.T) {
	var settings store.USBMediaSettings
	id := func(i int) string {
		return "usb-" + strings.Repeat("0", 14) + string("0123456789abcdef"[i/16]) + string("0123456789abcdef"[i%16])
	}
	settings.NoteUSBMedium(id(0), "keep", time.Now())
	settings.Known[0].Approved = true
	dropped := []string{}
	for i := 1; i < 40; i++ {
		dropped = append(dropped, settings.NoteUSBMedium(id(i), "x", time.Now())...)
	}
	settings.NoteUSBMedium(id(0), "keep", time.Now())
	if len(settings.Known) != 32 || !settings.Approved(id(0)) || len(dropped) != 8 || dropped[0] != id(1) {
		t.Errorf("%d known, dropped %v", len(settings.Known), dropped)
	}
}

func TestUSBErrorIsRetried(t *testing.T) {
	api, agent := usbTestAPI(t, store.ParentalControlSettings{})
	if err := api.Store.SaveUSBMediaSettings(store.USBMediaSettings{OnPlug: "play"}); err != nil {
		t.Fatal(err)
	}
	usbRetryAfter = time.Millisecond
	agent.fails = 2
	agent.sticks[stickA] = usbTestContent(t, "Drachen/1.mp3")
	usbSettle(t, api, false)
	if state := api.usbMediumViews()[0].State; state != "error" {
		t.Fatalf("state %s", state)
	}
	for range 2 {
		select {
		case <-api.usb.trigger:
		case <-time.After(5 * time.Second):
			t.Fatal("no retry")
		}
		usbSettle(t, api, false)
	}
	if state := api.usbMediumViews()[0].State; state != "ready" || api.Player.Status().State != "playing" {
		t.Fatalf("state %s, player %s", state, api.Player.Status().State)
	}
	// A medium that never works is left alone after a few attempts.
	agent.fails = 100
	agent.sticks[stickB] = usbTestContent(t, "Drachen/1.mp3")
	usbSettle(t, api, false)
	for range usbMaxRetries {
		<-api.usb.trigger
		usbSettle(t, api, false)
	}
	select {
	case <-api.usb.trigger:
		t.Error("retried without end")
	case <-time.After(50 * time.Millisecond):
	}
}

// The mount finishes while the list is being made: that is no replugging.
func TestUSBMountDuringListIsNoReplug(t *testing.T) {
	api, agent := usbTestAPI(t, store.ParentalControlSettings{})
	agent.block = make(chan struct{})
	agent.sticks[stickA] = usbTestContent(t, "Drachen/1.mp3")
	lists := 0
	api.usb.agent = lateUSBList{agent, func() {
		if lists++; lists == 2 {
			close(agent.block)
			api.backgroundWG.Wait()
		}
	}}
	if err := api.reconcileUSBMedia(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	usbSettle(t, api, false)
	if agent.mounts != 1 || usbHomeTitles(api) != "Drachen" {
		t.Errorf("%d mounts, home %q", agent.mounts, usbHomeTitles(api))
	}
}

type lateUSBList struct {
	*fakeUSBAgent
	during func()
}

func (l lateUSBList) USBMedia(ctx context.Context) ([]connectivity.USBMedium, error) {
	media, err := l.fakeUSBAgent.USBMedia(ctx)
	l.during()
	return media, err
}

func TestUSBOnPlugFollowsTheInterface(t *testing.T) {
	api, _ := usbTestAPI(t, store.ParentalControlSettings{})
	root := t.TempDir()
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", root)
	if got := api.usbOnPlug(); got != "row" {
		t.Errorf("NG: %s", got)
	}
	settings, err := api.currentSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.ContentDisplay.ClassicHome = true
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := api.usbOnPlug(); got != "symbol" {
		t.Errorf("Classic: %s", got)
	}
}

// ext4 sticks carry a lost+found only root may read.
func TestUSBImportSkipsUnreadableFolders(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything; run the test binary as another user")
	}
	api, agent := usbTestAPI(t, store.ParentalControlSettings{})
	api.MusicDir = t.TempDir()
	agent.sticks[stickA] = usbTestContent(t, "Drachen/1.mp3")
	usbSettle(t, api, true)
	locked := filepath.Join(agent.root, stickA, "lost+found")
	if err := os.Mkdir(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if err := api.startUSBImport(stickA); err != nil {
		t.Fatal(err)
	}
	api.backgroundWG.Wait()
	if status := api.usbImportSnapshot(); status.State != "done" || status.Copied != 1 || status.Skipped != 1 {
		t.Fatalf("%+v", status)
	}
}

func TestUSBImportCopiesMediaWithoutOverwriting(t *testing.T) {
	api, agent := usbTestAPI(t, store.ParentalControlSettings{})
	api.MusicDir = t.TempDir()
	agent.sticks[stickA] = usbTestContent(t, "Drachen/1.mp3", "Drachen/cover.jpg", "Drachen/run.sh", "Drachen/.hidden.mp3")
	if err := os.Symlink("/etc/hostname", filepath.Join(agent.sticks[stickA], "Drachen", "link.mp3")); err != nil {
		t.Fatal(err)
	}
	h := api.Handler()
	start := func() int {
		w := ttsRequest(t, h, http.MethodPost, "/api/admin/usb-media/known/"+stickA+"/import", "")
		api.backgroundWG.Wait()
		return w.Code
	}
	if code := start(); code != http.StatusConflict {
		t.Fatalf("import of a missing stick: %d", code)
	}
	usbSettle(t, api, true)
	if code := start(); code != http.StatusOK {
		t.Fatalf("import: %d", code)
	}
	status := api.usbImportSnapshot()
	target := filepath.Join(api.MusicDir, filepath.FromSlash(status.Folder), "Drachen")
	entries, err := os.ReadDir(target)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if status.State != "done" || strings.Join(names, ",") != "1.mp3,cover.jpg" {
		t.Fatalf("%+v: %v", status, names)
	}
	// Changed on the box: a second import leaves it alone.
	if err := os.WriteFile(filepath.Join(target, "1.mp3"), []byte("edited on the box"), 0o644); err != nil {
		t.Fatal(err)
	}
	start()
	if raw, err := os.ReadFile(filepath.Join(target, "1.mp3")); err != nil || string(raw) != "edited on the box" {
		t.Errorf("overwritten: %q %v", raw, err)
	}
}

// The player may notice the missing file before the removal is handled.
func TestUSBRemovalClearsReadError(t *testing.T) {
	api, agent := usbTestAPI(t, store.ParentalControlSettings{})
	agent.sticks[stickA] = usbTestContent(t, "Drachen/1.mp3", "Drachen/2.mp3")
	usbSettle(t, api, true)
	var folder library.Folder
	for _, candidate := range api.librarySnapshot().Folders {
		if len(candidate.Tracks) == 2 {
			folder = candidate
		}
	}
	if len(folder.Tracks) != 2 {
		t.Fatalf("setup: %+v", api.librarySnapshot().Folders)
	}
	if err := api.Player.Execute(core.Command{Action: "folder", FolderID: folder.ID}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(folder.Tracks[1].Path); err != nil {
		t.Fatal(err)
	}
	_ = api.Player.Execute(core.Command{Action: "next"})
	if status := api.Player.Status(); status.State != "error" {
		t.Fatalf("setup: %s", status.State)
	}
	agent.unplug(stickA)
	usbSettle(t, api, false)
	if status := api.Player.Status(); status.State != "stopped" || status.Error != "" {
		t.Errorf("after removal: %s %q", status.State, status.Error)
	}
}
