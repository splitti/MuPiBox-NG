package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mupibox/internal/pluginapps"
)

// Plugin sound playback shares the existing, explicitly routed PipeWire PCM
// stream. It never enables QtWebEngine's unrestricted browser audio output.
const (
	pluginAudioSampleRate       = 48000
	pluginAudioMaxAssetBytes    = 2 << 20
	// Lossless original 118s soundtrack (~5.7 MB as WAV), music only.
	pluginAudioMaxMusicAssetBytes = 6 << 20
	pluginAudioMaxEffectSeconds = 5
	// Native game's original level loop lasts about 118.5 seconds.
	// Preserve a hard upper bound of 125s (12 MB of mono 48kHz PCM).
	pluginAudioMaxMusicSeconds  = 125
	pluginAudioMusicLifetime    = 90 * time.Minute
)

type pluginAudioVoice struct {
	owner    string
	pcm      []int16
	position int
	level    float64 // target linear gain 0..1, limited by pluginAudioGain
	gain     float64 // smoothed 0..1 gain, avoids discontinuities
	fadeOut  bool
	paused   bool
	loop     bool
	expires  time.Time
}

var pluginVolumeSmoothing = 1 - math.Exp(-1/(float64(pluginAudioSampleRate)*0.012))

const pluginLoopCrossfadeFrames = 480 // 10 ms tail-to-head to avoid loop-boundary clicks

func (v *pluginAudioVoice) next() int32 {
	if v.paused { return 0 }
	if len(v.pcm) == 0 {
		return 0
	}
	if v.position >= len(v.pcm) {
		if !v.loop {
			return 0
		}
		if len(v.pcm) > 2*pluginLoopCrossfadeFrames {
			v.position = pluginLoopCrossfadeFrames
		} else {
			v.position = 0
		}
	}
	target := v.level
	v.gain += (target - v.gain) * pluginVolumeSmoothing
	value := float64(v.pcm[v.position])
	// Crossfade the last 10 ms of long loops into their first 10 ms, then
	// continue at the point already blended in. This avoids a seam click.
	if v.loop && len(v.pcm) > 2*pluginLoopCrossfadeFrames && v.position >= len(v.pcm)-pluginLoopCrossfadeFrames {
		offset := v.position - (len(v.pcm) - pluginLoopCrossfadeFrames)
		alpha := float64(offset+1) / float64(pluginLoopCrossfadeFrames)
		value = value*(1-alpha) + float64(v.pcm[offset])*alpha
	}
	if !v.loop && len(v.pcm)-v.position < pluginLoopCrossfadeFrames {
		value *= float64(len(v.pcm)-v.position) / float64(pluginLoopCrossfadeFrames)
	}
	v.position++
	return int32(math.Round(value * v.gain))
}
func (v *pluginAudioVoice) active() bool {
	return v != nil && len(v.pcm) > 0 && (v.loop || v.position < len(v.pcm)) &&
		(!v.fadeOut || v.gain > 0.0005)
}

var pluginAudioPlayers sync.Map // owner -> *pianoStreamPlayer, revoked with touch session

// One global, owner-scoped checkpoint for the original level loop while
// a controller-disconnect title scene replaces it. The mixer can play only
// one Community music stream at a time; this adds at most ONE retained voice,
// never a per-session unbounded list of PCM buffers.
var heldPluginMusic struct {
 mu sync.Mutex
 owner string
 voice *pluginAudioVoice
}

func forgetHeldPluginMusic(owner string) {
 heldPluginMusic.mu.Lock()
 defer heldPluginMusic.mu.Unlock()
 if heldPluginMusic.owner==owner {
  heldPluginMusic.owner=""
  heldPluginMusic.voice=nil
 }
}

func stopPluginAudioOwner(owner string) {
 pluginEffects.forget(owner)
 pluginMusicCache.forget(owner)
 forgetHeldPluginMusic(owner)
 stopPluginAudioPlayback(owner)
}

func stopPluginAudioPlayback(owner string) {
 forgetHeldPluginMusic(owner)
 if v, ok := pluginAudioPlayers.LoadAndDelete(owner); ok {
		v.(*pianoStreamPlayer).stopPluginAudio(owner)
	}
}

func (p *pianoStreamPlayer) stopPluginAudio(owner string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pluginMusic != nil && p.pluginMusic.owner == owner {
		p.pluginMusic = nil
	}
	kept := p.pluginClips[:0]
	for _, v := range p.pluginClips {
		if v.owner != owner {
			kept = append(kept, v)
		}
	}
	p.pluginClips = kept
}

func (p *pianoStreamPlayer) playPluginAudio(owner string, pcm []int16, volume int, music bool) error {
 if volume < 0 || volume > 100 {
		return errors.New("invalid plugin audio")
	}
 return p.playPluginAudioWithLoop(owner,pcm,float64(volume)/100,music,true)
}

// A requested one-shot stays within the same size/time/permission limits as
// looping music. Omitted loop values keep every legacy plugin unchanged.
func (p *pianoStreamPlayer) playPluginAudioWithLoop(owner string, pcm []int16, level float64, music bool, loop bool) error {
 if owner == "" || len(pcm) == 0 || math.IsNaN(level) || level < 0 || level > 1 {
		return errors.New("invalid plugin audio")
	}
	if err := p.prepare(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running {
		return errors.New("PipeWire stream not available")
	}
	voice := pluginAudioVoice{owner: owner, pcm: pcm, level: level, loop: music && loop}
	if music {
		voice.expires = time.Now().Add(pluginAudioMusicLifetime)
		if p.pluginMusic != nil && p.pluginMusic.owner != owner {
			return errors.New("another app music stream is active")
		}
		p.pluginMusic = &voice
	} else {
		if len(p.pluginClips) >= 4 {
			return errors.New("too many simultaneous sound effects")
		}
		p.pluginClips = append(p.pluginClips, voice)
	}
	pluginAudioPlayers.Store(owner, p)
	return nil
}

// Changing a stream's volume does not decode or restart an audio file.
// Applied immediately to the existing voice's *target*; each PCM sample
// smoothly approaches that level without clicks.
func (p *pianoStreamPlayer) setPluginVolume(owner string, level float64, music bool) bool {
	if math.IsNaN(level) || level < 0 {
		level = 0
	}
	level = math.Min(level, 1)
	p.mu.Lock()
	defer p.mu.Unlock()
	found := false
	if music {
		if p.pluginMusic != nil && p.pluginMusic.owner == owner && !p.pluginMusic.fadeOut {
			p.pluginMusic.level = level
			found = true
		}
	} else {
		for i := range p.pluginClips {
			if p.pluginClips[i].owner == owner {
				p.pluginClips[i].level = level
				found = true
			}
		}
	}
	return found
}
// Hold a complete player voice so that a temporary menu soundtrack can
// be played after controller removal, then restore the previous frame
// position without redecoding or exposing raw PCM to the sandbox.
func (p *pianoStreamPlayer) holdPluginMusic(owner string) bool {
 p.mu.Lock()
 defer p.mu.Unlock()
 if p.pluginMusic==nil || p.pluginMusic.owner!=owner || p.pluginMusic.fadeOut {
  return false
 }
 heldPluginMusic.mu.Lock()
 heldPluginMusic.owner=owner
 heldPluginMusic.voice=p.pluginMusic
 heldPluginMusic.mu.Unlock()
 p.pluginMusic=nil
 return true
}
func (p *pianoStreamPlayer) restorePluginMusic(owner string) bool {
 p.mu.Lock()
 defer p.mu.Unlock()
 // Never preempt music from a different app.
 if p.pluginMusic!=nil && p.pluginMusic.owner!=owner {return false}
 heldPluginMusic.mu.Lock()
 defer heldPluginMusic.mu.Unlock()
 if heldPluginMusic.owner!=owner || heldPluginMusic.voice==nil {return false}
 if time.Now().After(heldPluginMusic.voice.expires) {
  heldPluginMusic.voice=nil
  heldPluginMusic.owner=""
  return false
 }
 p.pluginMusic=heldPluginMusic.voice
 heldPluginMusic.voice=nil
 heldPluginMusic.owner=""
 return true
}

// Pause retains the exact PCM position without filling app memory with
// a second audio copy. A different plugin cannot resume another owner.
func (p *pianoStreamPlayer) setPluginMusicPaused(owner string, paused bool) bool {
 p.mu.Lock()
 defer p.mu.Unlock()
 if p.pluginMusic == nil || p.pluginMusic.owner != owner || p.pluginMusic.fadeOut {
  return false
 }
 p.pluginMusic.paused=paused
 return true
}

func (p *pianoStreamPlayer) stopPluginMusic(owner string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pluginMusic != nil && p.pluginMusic.owner == owner {
  // A paused voice must unpause for its final click-free fade to progress.
  p.pluginMusic.paused = false
  p.pluginMusic.level = 0
  p.pluginMusic.fadeOut = true
 }
}

func (p *pianoStreamPlayer) mixPluginAudio() int32 {
	var sample int32
	if p.pluginMusic != nil {
		if p.pluginMusic.active() {
			// The music steps back under an effect. A jump in one sample
			// would click, so the level glides.
			target := 1.0
			if len(p.pluginClips) > 0 {
				target = 2.0 / 3
			}
			if p.clipDuckGain <= 0 || p.clipDuckGain > 1 {
				p.clipDuckGain = 1
			}
			p.clipDuckGain += (target - p.clipDuckGain) * pluginVolumeSmoothing
			sample += int32(math.Round(float64(p.pluginMusic.next()) * p.clipDuckGain))
		} else {
			p.pluginMusic = nil
		}
	}
	for i := range p.pluginClips {
		v := &p.pluginClips[i]
		if v.active() {
			sample += v.next()
		}
	}
	return sample
}

// softLimit keeps the sum of all sounds below full scale without the run of
// flat values that hard clipping makes (audible rasp).
func softLimit(sample int32) int32 {
	if sample > 26000 {
		return int32(26000 + 6000*math.Tanh(float64(sample-26000)/6000))
	}
	if sample < -26000 {
		return int32(-26000 + 6000*math.Tanh(float64(sample+26000)/6000))
	}
	return sample
}
func (p *pianoStreamPlayer) prunePluginAudio() {
	active := p.pluginClips[:0]
	for _, v := range p.pluginClips {
		if v.active() {
			active = append(active, v)
		}
	}
	p.pluginClips = active
}

// Decode only bounded, app-owned local files. ffmpeg cannot resolve remote
// protocols or interpret playlists; the PCM output is capped independently
// of the compressed file size to prevent a decompression bomb.
func decodePluginAudio(ctx context.Context, file string, music bool) ([]int16, error) {
	maxSeconds := pluginAudioMaxEffectSeconds
	if music {
		maxSeconds = pluginAudioMaxMusicSeconds
	}
	maxBytes := maxSeconds * pluginAudioSampleRate * 2
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if strings.EqualFold(filepath.Ext(file), ".wav") {
		assetLimit := pluginAudioMaxAssetBytes
        if music { assetLimit = pluginAudioMaxMusicAssetBytes }
        if pcm, handled, err := readMixerWAV(ctx, file, maxBytes, assetLimit); handled {
			return pcm, err
		}
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin",
		"-protocol_whitelist", "file,pipe", "-i", file, "-vn", "-sn", "-dn",
		"-f", "s16le", "-acodec", "pcm_s16le", "-ac", "1", "-ar", "48000", "pipe:1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	output, readErr := io.ReadAll(io.LimitReader(stdout, int64(maxBytes+2)))
	if readErr != nil || len(output) > maxBytes {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.New("audio decode exceeds safety limit")
	}
	if err = cmd.Wait(); err != nil {
		return nil, fmt.Errorf("audio decode failed: %w", err)
	}
	if len(output) < 96 || len(output)%2 != 0 {
		return nil, errors.New("empty or malformed audio")
	}
	pcm := make([]int16, len(output)/2)
	for i := range pcm {
		pcm[i] = int16(binary.LittleEndian.Uint16(output[i*2 : i*2+2]))
	}
	return pcm, nil
}

type pluginAudioRequest struct {
	Asset    string `json:"asset"`
	Volume   int    `json:"volume"`
	Relative bool   `json:"relative"`
    Loop     *bool  `json:"loop,omitempty"`
	Action   string `json:"action"`
}

func pluginAudioAsset(manager *pluginapps.Manager, id, asset string) (string, error) {
	return pluginAudioAssetWithLimit(manager, id, asset, pluginAudioMaxAssetBytes)
}

// The larger music allowance is only for a single active, length-bounded
// stream. Effects stay at the original 2MiB limit.
func pluginAudioMusicAsset(manager *pluginapps.Manager, id, asset string) (string, error) {
	return pluginAudioAssetWithLimit(manager, id, asset, pluginAudioMaxMusicAssetBytes)
}
func pluginAudioAssetWithLimit(manager *pluginapps.Manager, id, asset string, maxBytes int64) (string, error) {
	if len(asset) < 8 || len(asset) > 180 || !strings.HasPrefix(asset, "assets/") {
		return "", errors.New("audio must be an app asset")
	}
	switch strings.ToLower(filepath.Ext(asset)) {
	case ".ogg", ".wav", ".mp3":
	default:
		return "", errors.New("unsupported audio format")
	}
	file, err := manager.File(id, asset)
	if err != nil {
		return "", err
	}
	stat, err := os.Lstat(file)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() < 1024 || stat.Size() > maxBytes {
		return "", errors.New("invalid audio asset")
	}
	return file, nil
}

func (a *API) handlePluginAudioSample(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id, method string, raw json.RawMessage) {
	var in pluginAudioRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		problem(w, http.StatusBadRequest, errors.New("invalid audio payload"))
		return
	}
	owner := pluginSpeechOwner(r, id)
 if method == "audio.music.hold" || method == "audio.music.restore" {
  active:=false
  if method=="audio.music.hold" {active=a.pianoPlayer().holdPluginMusic(owner)}
  if method=="audio.music.restore" {active=a.pianoPlayer().restorePluginMusic(owner)}
  jsonResponse(w,200,map[string]bool{"active":active})
  return
 }
 if method == "audio.music.pause" || method == "audio.music.resume" {
  active:=a.pianoPlayer().setPluginMusicPaused(owner,method=="audio.music.pause")
  jsonResponse(w,200,map[string]bool{"active":active,"paused":active && method=="audio.music.pause"})
  return
 }
 if method == "audio.music.stop" {
		a.pianoPlayer().stopPluginMusic(owner)
		jsonResponse(w, 200, map[string]bool{"ok": true})
		return
	}
	if method == "audio.sample.stop" {
		if strings.HasPrefix(owner, "touch:") {
			stopPluginAudioPlayback(owner)
		} else {
			stopPluginAudioOwner(owner)
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
		return
	}
	if in.Volume < 0 || in.Volume > 100 {
		problem(w, http.StatusBadRequest, errors.New("invalid audio volume"))
		return
	}
	if method == "audio.music.volume" || method == "audio.sample.volume" {
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		active := a.pianoPlayer().setPluginVolume(owner, pluginAudioGain(in.Volume, in.Relative, settings), method == "audio.music.volume")
		jsonResponse(w, 200, map[string]bool{"ok": true, "active": active})
		return
	}
	if in.Asset == "" {
		problem(w, http.StatusBadRequest, errors.New("invalid volume or asset"))
		return
	}
	var file string
	var err error
	if method == "audio.music.play" || method == "audio.music.prepare" {
  file, err = pluginAudioMusicAsset(manager, id, in.Asset)
	} else {
		file, err = pluginAudioAsset(manager, id, in.Asset)
	}
	if err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	settings, err := a.currentSettings()
	if err != nil {
		problem(w, 500, err)
		return
	}
	// Respect startup and max volume. Never let a plugin exceed box limits.
	actual := pluginAudioGain(in.Volume, in.Relative, settings)
	prepare := method == "audio.sample.prepare" || method == "audio.music.prepare"
	if actual <= 0 && !prepare {
		jsonResponse(w, 200, map[string]bool{"ok": true})
		return
	}
	// Short effect flood gate, shared with the existing native note endpoint.
	if !pluginAudioNotes.allow(id) {
		problem(w, http.StatusTooManyRequests, errors.New("audio effect rate limit"))
		return
	}
	music := method == "audio.music.play" || method == "audio.music.prepare"
 var pcm []int16
 if music {
  pcm, err = pluginMusicCache.loadMusic(r.Context(), owner, file, decodePluginAudio)
	} else {
		pcm, err = pluginEffects.load(r.Context(), owner, file, decodePluginAudio)
	}
	if err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	if token := r.Header.Get("X-MuPiBox-Touch-Session"); token != "" && !pluginTouchTokens.valid(id, token) {
		pluginEffects.forget(owner)
  pluginMusicCache.forget(owner)
  problem(w, http.StatusForbidden, errors.New("audio session expired"))
		return
	}
	if prepare {
		jsonResponse(w, http.StatusOK, map[string]bool{"prepared": true})
		return
	}
	loop := true
 if in.Loop != nil {
  // Explicitly rejecting sample.loop=false avoids silently granting the
  // longer music playback limit to a short effect with mismatched semantics.
  if !music {
   problem(w,http.StatusBadRequest,errors.New("loop option is only supported by music"))
   return
  }
  loop = *in.Loop
 }
 if err = a.pianoPlayer().playPluginAudioWithLoop(owner, pcm, actual, music, loop); err != nil {
		problem(w, http.StatusTooManyRequests, err)
		return
	}
	jsonResponse(w, 200, map[string]bool{"playing": true})
}
