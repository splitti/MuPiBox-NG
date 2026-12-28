package server

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/skip2/go-qrcode"

	"mupibox/internal/oled"
	"mupibox/internal/store"
	"mupibox/internal/updater"
)

// The small status display on I2C. While it is off there is no goroutine and
// no bus access. It runs by itself: a missing display or a stuck bus delays
// nothing else.

type oledService struct {
	mu      sync.Mutex
	stop    context.CancelFunc
	done    chan struct{}
	root    context.Context
	problem string
	open    func(address int) (oled.Bus, error) // tests replace it
}

const (
	oledIdleTick    = 500 * time.Millisecond
	oledMovingTick  = 100 * time.Millisecond
	oledOverlay     = 1500 * time.Millisecond
	oledQRTime      = 30 * time.Second
	oledRetryFirst  = 3 * time.Second
	oledRetryLongst = time.Minute
)

// StartOLED runs the display if it is switched on.
func (a *API) StartOLED(ctx context.Context) {
	a.oled.mu.Lock()
	a.oled.root = ctx
	a.oled.mu.Unlock()
	a.applyOLED()
}

// stopOLED ends the display before the server goes, and keeps it ended.
func (a *API) stopOLED() {
	a.oled.mu.Lock()
	a.oled.root = nil
	a.oled.mu.Unlock()
	a.applyOLED()
}

// applyOLED stops a running display and starts it with the stored settings.
func (a *API) applyOLED() {
	a.oled.mu.Lock()
	defer a.oled.mu.Unlock()
	if a.oled.stop != nil {
		a.oled.stop()
		select {
		case <-a.oled.done:
		case <-time.After(2 * time.Second): // stuck bus: leave it behind
		}
		a.oled.stop, a.oled.problem = nil, ""
	}
	if a.oled.root == nil || a.Store == nil {
		return
	}
	settings, err := a.Store.OLED()
	if err != nil || !settings.Enabled {
		return
	}
	ctx, cancel := context.WithCancel(a.oled.root)
	done := make(chan struct{})
	a.oled.stop, a.oled.done = cancel, done
	open := a.oled.open
	if open == nil {
		open = oled.OpenI2C
	}
	go func() {
		defer close(done)
		a.runOLED(ctx, settings, open)
	}()
}

// noteOLEDProblem remembers why the display is dark and logs a change once.
func (a *API) noteOLEDProblem(done <-chan struct{}, text string) {
	// applyOLED holds the lock while it waits for this goroutine.
	if !a.oled.mu.TryLock() {
		return
	}
	defer a.oled.mu.Unlock()
	select {
	case <-done:
		return
	default:
	}
	if text != a.oled.problem && text != "" {
		log.Printf("oled: %s", text)
	}
	a.oled.problem = text
}

func (a *API) runOLED(ctx context.Context, settings store.OLEDSettings, open func(int) (oled.Bus, error)) {
	retry := oledRetryFirst
	view := &oledView{api: a, settings: settings, startedAt: time.Now()}
	for {
		err := a.driveOLED(ctx, view, open)
		if ctx.Err() != nil {
			return
		}
		a.noteOLEDProblem(ctx.Done(), err.Error())
		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
		retry = min(2*retry, oledRetryLongst)
	}
}

// driveOLED draws until the display stops answering or ctx ends.
func (a *API) driveOLED(ctx context.Context, view *oledView, open func(int) (oled.Bus, error)) error {
	s := view.settings
	bus, err := open(s.Address)
	if err != nil {
		return err
	}
	defer bus.Close()
	panel, err := oled.Open(bus, oled.Config{Controller: s.Controller, Height: s.Height, Rotate: s.Rotate, Contrast: uint8(s.Contrast)})
	if err != nil {
		return err
	}
	contrast := uint8(s.Contrast)
	for {
		state, scroll, dark, want := view.next(time.Now())
		tick := oledIdleTick
		if dark {
			err = panel.Off()
		} else {
			if want != contrast {
				if err = panel.SetContrast(want); err == nil {
					contrast = want
				}
			}
			if err == nil {
				frame, moving := oled.Render(state, s.Height, scroll)
				err = panel.Show(frame)
				if moving {
					tick = oledMovingTick
				}
			}
		}
		if err != nil {
			return errors.New("the display does not answer: " + err.Error())
		}
		a.noteOLEDProblem(ctx.Done(), "")
		select {
		case <-ctx.Done():
			// Going down, the goodbye picture stays; otherwise nothing burns in.
			if a.poweringOff.Load() {
				frame, _ := oled.Render(oled.State{View: oled.ViewMessage, Message: oledText(a.boxLanguage(), "bye")}, s.Height, oled.Scroll{})
				return panel.Show(frame)
			}
			// An update stops the box's service; its picture stays up.
			if view.updating(time.Now()) != "" {
				return nil
			}
			return panel.Off()
		case <-time.After(tick):
		}
	}
}

// oledView remembers what changed, for the short overlays and the sleeping.
type oledView struct {
	api      *API
	settings store.OLEDSettings

	volume      int
	state       string
	known       bool
	overlay     string
	overlayTill time.Time
	activeAt    time.Time
	line        string
	lineAt      time.Time
	indicators  uiSystemIndicators
	indicatedAt time.Time
	startedAt   time.Time
	card        string
	cardPicture *oled.Frame
	cardAt      time.Time
	pictures    map[string]oledPicture
	update      string // "" or the text while an update is installed
	updateAt    time.Time
}

type oledPicture struct {
	changed time.Time
	frame   *oled.Frame
}

// picture is the own picture of a slot, read again when it was replaced.
func (v *oledView) picture(slot string) *oled.Frame {
	path := v.api.oledPicturePath(slot)
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if kept, ok := v.pictures[slot]; ok && kept.changed.Equal(info.ModTime()) {
		return kept.frame
	}
	var frame *oled.Frame
	if file, err := os.Open(path); err == nil {
		if img, err := png.Decode(file); err == nil {
			frame = oled.FromImage(img, 64)
		}
		_ = file.Close()
	}
	if v.pictures == nil {
		v.pictures = map[string]oledPicture{}
	}
	v.pictures[slot] = oledPicture{info.ModTime(), frame}
	return frame
}

// cardImage is the small picture of the card that plays, if it has one.
func (v *oledView) cardImage(now time.Time) *oled.Frame {
	tag := v.api.oledCardTag()
	if tag == "" || v.api.Store == nil {
		v.card, v.cardPicture = "", nil
		return nil
	}
	if tag != v.card || now.Sub(v.cardAt) >= 5*time.Second {
		v.card, v.cardAt, v.cardPicture = tag, now, nil
		if data, err := v.api.Store.RFIDOLEDImage(tag); err == nil {
			v.cardPicture, _ = oled.FromBytes(50, data)
		}
	}
	return v.cardPicture
}

// updating is what the display says while an update is installed.
func (v *oledView) updating(now time.Time) string {
	if now.Sub(v.updateAt) >= 3*time.Second {
		v.update, v.updateAt = "", now
		if status, err := updater.NewStatusStore(updateStatusPath).Read(); err == nil &&
			staleUpdateStatus(status, updateStatusPath, now).State == updater.StateRunning {
			v.update = "Update"
			if status.Progress != nil {
				v.update = fmt.Sprintf("Update %d %%", int(*status.Progress))
			}
		}
	}
	return v.update
}

const oledBootTime = 3 * time.Second

func (v *oledView) next(now time.Time) (state oled.State, scroll oled.Scroll, dark bool, contrast uint8) {
	a, s := v.api, v.settings
	playing := a.nowPlaying()
	volume := a.currentBoxVolume()
	if v.indicatedAt.IsZero() || now.Sub(v.indicatedAt) >= 10*time.Second {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		v.indicators, v.indicatedAt = a.uiIndicators(ctx), now
		cancel()
	}
	state = oled.State{Mode: s.Mode, Title: playing.Title, Artist: playing.Artist, Album: playing.Album,
		Elapsed: int(playing.PositionMS / 1000), Duration: int(playing.DurationMS / 1000), Countdown: s.Countdown,
		Stream: playing.Live || playing.DurationMS == 0, Volume: volume, WiFi: -1, Battery: -1, Clock: now.Format("15:04")}
	if v.indicators.WiFi.Visible {
		state.WiFi = 0
		if v.indicators.WiFi.Connected {
			state.WiFi = min(4, 1+v.indicators.WiFi.QualityPercent/26)
		}
	}
	if p := v.indicators.Battery.Percent; p != nil {
		state.Battery = *p
	}
	if playing.Source == "local" && a.Player != nil {
		status := a.Player.Status()
		if status.Index >= 0 && status.Index < len(status.Queue) && len(status.Queue) > 1 {
			state.Track, state.Tracks = status.Index+1, len(status.Queue)
		}
		state.Shuffle, state.Repeat = status.Shuffle, status.Repeat != ""
	}

	if state.Title != "" {
		state.Picture = v.cardImage(now)
		switch playing.Provider {
		case "radio", "podcast", "ard-sounds":
			if s.Broadcast == "clock" || state.Picture == nil {
				state.Picture, state.TitleClock = nil, true
			}
		}
	}

	// What just happened.
	if v.known && volume != v.volume && s.VolumeOverlay {
		v.overlay, v.overlayTill, v.activeAt = oled.ViewVolume, now.Add(oledOverlay), now
	}
	if v.known && playing.State != v.state && s.PlayOverlay && playing.State != "stopped" {
		v.overlay, v.overlayTill = oled.ViewPlay, now.Add(oledOverlay)
		if playing.State == "paused" {
			v.overlay = oled.ViewPause
		}
	}
	if !v.known || volume != v.volume || playing.State != v.state || playing.State == "playing" {
		v.activeAt = now
	}
	v.volume, v.state, v.known = volume, playing.State, true

	contrast = uint8(s.Contrast)
	if s.NightDim && a.Store != nil {
		if box, ok, err := a.Store.LoadBoxSettings(); err == nil && ok {
			if _, night := store.EffectiveDisplayBrightnessAt(box.Display, now); night {
				contrast = uint8(min(s.Contrast, s.NightContrast))
			}
		}
	}

	qrUntil := a.oledQRUntil.Load()
	language := a.boxLanguage()
	switch {
	case a.poweringOff.Load():
		state.View, state.Message = oled.ViewMessage, oledText(language, "bye")
	case v.updating(now) != "":
		state.View, state.Message = oled.ViewMessage, v.update
		if f := v.picture("update"); f != nil {
			state.View, state.Picture = oled.ViewPicture, f
		}
	case now.Sub(v.startedAt) < oledBootTime && v.picture("boot") != nil:
		state.View, state.Picture = oled.ViewPicture, v.picture("boot")
	case now.UnixNano() < qrUntil:
		state.View, state.Message = oled.ViewQR, oledText(language, "offline")
		if host := a.boxIPv4(); host != "" {
			state.Message = adminLinkURL(host)
			if code, err := qrcode.New(state.Message, qrcode.Low); err == nil {
				code.DisableBorder = true
				state.Code = code.Bitmap()
			}
		}
	case now.Before(v.overlayTill):
		state.View = v.overlay
	case playing.State == "playing" || playing.State == "paused" && (s.SleepMinutes == 0 || now.Sub(v.activeAt) < time.Duration(s.SleepMinutes)*time.Minute):
		state.View = oled.ViewPlaying
	case s.SleepMinutes > 0 && now.Sub(v.activeAt) >= time.Duration(s.SleepMinutes)*time.Minute:
		dark = true
	case a.parentalStatusAt(now).Locked:
		state.View, state.Message = oled.ViewMessage, oledText(language, "rest")
		if f := v.picture("rest"); f != nil {
			state.View, state.Picture = oled.ViewPicture, f
		}
	case s.Idle == "picture" && v.picture("idle") != nil:
		state.View, state.Picture = oled.ViewPicture, v.picture("idle")
	case s.Idle == "card":
		state.View, state.Message = oled.ViewMessage, oledText(language, "card")
	default:
		state.View = oled.ViewClock
	}
	if line := state.View + state.Title + state.Artist + state.Album + state.Message; line != v.line {
		v.line, v.lineAt = line, now
	}
	return state, oled.Scroll{Mode: s.Scroll, Seconds: now.Sub(v.lineAt).Seconds()}, dark, contrast
}

var oledTexts = map[string]map[string]string{
	"de": {"bye": "Tschüss!", "rest": "Ruhezeit", "card": "Karte auflegen", "offline": "Kein Netzwerk"},
	"en": {"bye": "Bye!", "rest": "Quiet time", "card": "Tap a card", "offline": "No network"},
	"es": {"bye": "¡Adiós!", "rest": "Hora tranquila", "card": "Pon una tarjeta", "offline": "Sin red"},
	"fr": {"bye": "Au revoir !", "rest": "Temps calme", "card": "Pose une carte", "offline": "Pas de réseau"},
	"it": {"bye": "Ciao!", "rest": "Ora di riposo", "card": "Appoggia una carta", "offline": "Nessuna rete"},
	"nl": {"bye": "Doei!", "rest": "Rusttijd", "card": "Leg een kaart", "offline": "Geen netwerk"},
	"sv": {"bye": "Hej då!", "rest": "Vilotid", "card": "Lägg på ett kort", "offline": "Inget nätverk"},
}

func oledText(language, key string) string {
	if t, ok := oledTexts[language[:min(2, len(language))]]; ok {
		return t[key]
	}
	return oledTexts["en"][key]
}

func (a *API) registerOLEDRoutes(mux *http.ServeMux) {
	answer := func(w http.ResponseWriter) {
		settings, err := a.Store.OLED()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		a.oled.mu.Lock()
		text := a.oled.problem
		a.oled.mu.Unlock()
		jsonResponse(w, http.StatusOK, map[string]any{"settings": settings, "problem": text})
	}
	mux.HandleFunc("GET /api/admin/oled", func(w http.ResponseWriter, _ *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		answer(w)
	})
	mux.HandleFunc("PUT /api/admin/oled", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		settings := store.DefaultOLEDSettings()
		if err := decode(w, r, &settings); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.Store.SaveOLED(settings); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		a.applyOLED()
		answer(w)
	})
}
