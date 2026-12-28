package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"

	"mupibox/internal/core"
)

const (
	defaultAlarmSoundID = "alarm_morning_chime"
	// The alarm starts quietly and reaches its volume after alarmRamp.
	alarmRamp     = time.Minute
	alarmRampFrom = 0.3 // share of the target volume at the start
	// alarmFloor: the box may have been turned down for the night. The alarm
	// is at least this share of the permitted volume.
	alarmFloor      = 0.6
	alarmPause      = time.Second
	alarmKeyRelease = 2 * time.Second
)

type alarmSounder struct {
	mu     sync.Mutex
	id     string
	cancel context.CancelFunc
	done   chan struct{}

	// play is set by tests; nil uses mpv.
	play func(ctx context.Context, file, device string, volume int, fade time.Duration) error
}

// alarmVolume never exceeds the permitted volume.
func alarmVolume(current, maximum int, ringing time.Duration) int {
	maximum = clampVolumePercent(maximum)
	target := min(maximum, max(current, int(float64(maximum)*alarmFloor)))
	share := 1.0
	if ringing < alarmRamp {
		share = alarmRampFrom + (1-alarmRampFrom)*float64(max(ringing, 0))/float64(alarmRamp)
	}
	return int(float64(target)*share + 0.5)
}

// soundAlarm makes the box sound for the alarm id, or be silent for an empty
// id. Calling it again with the same id does nothing. It does not block.
func (a *API) soundAlarm(id, soundID, folder string) {
	s := &a.alarmSound
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == s.id {
		return
	}
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.id = id
	if id == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	done := make(chan struct{})
	s.done = done
	go func() {
		defer close(done)
		a.ringAlarm(ctx, soundID, folder)
	}()
}

// ringAlarm wakes the box, silences what is playing and repeats the alarm
// sound until ctx ends. It uses its own player: system sounds replace each
// other and can be switched off, an alarm must do neither. It releases no
// media, so it also rings during quiet time (the parental rules stay).
func (a *API) ringAlarm(ctx context.Context, soundID, folder string) {
	a.wakeForAlarm()
	a.pauseForAlarm(ctx)
	// With standby off the system switches the box off on a press. While it
	// rings the press belongs to the alarm. One goroutine, so that switching
	// over never delays the first tone and never overtakes switching back.
	if !a.standbySettings().Power.StandbyEnabled {
		done := make(chan struct{})
		defer close(done)
		go func() {
			a.applyPowerKeyMode(true)
			<-done
			time.Sleep(alarmKeyRelease) // the release of the stopping press
			a.applyPowerKeyMode(a.standbySettings().Power.StandbyEnabled)
		}()
	}

	asset, err := resolveSystemSoundForEvent(soundID, "alarm")
	if err != nil || soundID == "" {
		if asset, err = resolveSystemSound(defaultAlarmSoundID); err != nil {
			log.Printf("alarm: no alarm sound: %v", err)
			return
		}
	}
	play := a.alarmSound.play
	if play == nil {
		play = func(ctx context.Context, file, device string, volume int, fade time.Duration) error {
			return alarmCommand(ctx, file, volume, device, fade).Run()
		}
	}
	device := "" // the central audio bus
	started := time.Now()
	media := a.alarmFiles(folder)
	for next := 0; ctx.Err() == nil; {
		maximum := 100
		if a.Player != nil {
			_, maximum = a.Player.VolumeLevels()
		}
		a.wakeForAlarm() // again: something may have blanked the box meanwhile
		file, ringing, fade := asset.File, time.Since(started), time.Duration(0)
		if len(media) > 0 {
			// A title is too long to get louder from one start to the next:
			// the first one fades in, then all play at the alarm volume.
			file, ringing = media[next%len(media)], alarmRamp
			if next == 0 {
				fade = alarmRamp
			}
		}
		err := play(ctx, file, device, alarmVolume(a.currentBoxVolume(), maximum, ringing), fade)
		next++
		if err != nil && ctx.Err() == nil && device == "" {
			log.Printf("alarm: audio bus failed, using the default output: %v", err)
			device = "auto"
		} else if err != nil && ctx.Err() == nil && len(media) > 0 {
			log.Printf("alarm: cannot play the chosen media, using the alarm sound: %v", err)
			media = nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(alarmPause):
		}
	}
}

// alarmFiles lists the local files of the folder; streams never wake, they
// fail without network.
func (a *API) alarmFiles(folder string) []string {
	lib := a.librarySnapshot()
	if folder == "" || lib == nil {
		return nil
	}
	var files []string
	for _, f := range lib.Folders {
		if f.ID != folder {
			continue
		}
		for _, track := range f.Tracks {
			if track.Provider != "" && track.Provider != "local" {
				continue
			}
			if info, err := os.Stat(track.Path); err == nil && info.Mode().IsRegular() {
				files = append(files, track.Path)
			}
		}
	}
	return files
}

func alarmCommand(ctx context.Context, file string, volume int, device string, fade time.Duration) *exec.Cmd {
	cmd := systemSoundCommandForDevice(ctx, file, volume, device)
	if fade > 0 {
		end := len(cmd.Args) - 2 // before "--" and the file
		cmd.Args = append(cmd.Args[:end:end], fmt.Sprintf("--af=lavfi=[afade=t=in:d=%d]", int(fade.Seconds())), "--", file)
	}
	return cmd
}

func (a *API) wakeForAlarm() {
	if a.StandbyActive() {
		if err := a.ExitStandby("alarm"); err != nil {
			log.Printf("alarm: standby exit incomplete: %v", err)
		}
	}
	a.wakeDisplaySignal("alarm")
	a.noteUIActivity()
}

func (a *API) pauseForAlarm(ctx context.Context) {
	a.phoneStream().Yield()
	if a.Player != nil && a.Player.Status().State == "playing" {
		_ = a.Player.Execute(core.Command{Action: "pause"})
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if a.Spotify != nil && a.Spotify.Status().Playing() {
		_ = a.Spotify.Client().Pause(ctx)
	}
	if state, _, active := a.sendspinPlaybackSnapshot(); active && (state == "playing" || state == "buffering") {
		_ = a.controlLocalMusicAssistant(ctx, "pause")
	}
}

// endAlarm stops or snoozes the alarm. It reports whether one was there.
func (a *API) endAlarm(snooze bool, now time.Time) (bool, error) {
	r := &a.alarms
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := a.loadAlarmsLocked(); err != nil {
		return false, err
	}
	if r.state.Ringing == "" && (snooze || r.state.Snoozed == "") {
		return false, nil
	}
	state := r.state.Stop()
	if snooze {
		state = r.state.Snooze(now)
	}
	a.commitAlarmsLocked(r.list, state)
	a.soundAlarm("", "", "")
	return true, nil
}

// stopRingingAlarm is for physical buttons: a press that ends an alarm does
// nothing else.
func (a *API) stopRingingAlarm() bool {
	r := &a.alarms
	r.mu.Lock()
	ringing := r.loaded && r.state.Ringing != ""
	r.mu.Unlock()
	if !ringing {
		return false
	}
	stopped, err := a.endAlarm(false, time.Now())
	if err != nil {
		log.Printf("alarm: cannot stop: %v", err)
	}
	return stopped
}

// registerAlarmControlRoutes: whoever stands at the box may silence it, no PIN.
func (a *API) registerAlarmControlRoutes(mux *http.ServeMux) {
	for path, snooze := range map[string]bool{"POST /api/alarms/stop": false, "POST /api/alarms/snooze": true} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if !trustedTouchSleepRequest(r) && !a.parentActionAuthorized(r) {
				problem(w, http.StatusForbidden, errors.New("parent scope or local display required"))
				return
			}
			done, err := a.endAlarm(snooze, time.Now())
			if err != nil {
				problem(w, http.StatusServiceUnavailable, errors.New("alarms unavailable"))
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			jsonResponse(w, http.StatusOK, map[string]any{"done": done})
		})
	}
}
