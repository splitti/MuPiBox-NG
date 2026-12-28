package audio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mupibox/internal/debuglog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// MPV uses a private Unix socket. No network IPC or shell interpolation.
// A fresh process per track isolates late events from the preceding track.
// Device is the mpv --audio-device value (e.g. "alsa/hw:CARD=sndrpimax98357a,DEV=0"); empty means mpv picks its own default.
type MPV struct {
	NullOutput bool
	Device     string
	cmd        *exec.Cmd
	conn       net.Conn
	decoder    *json.Decoder
	dir        string
	seq        int
	loudness   string
}

// Loudness levels different recordings to about the same volume. The values
// are those of the classic MuPiBox: "soft" follows EBU R128 and leaves an
// audiobook its dynamics, "strong" evens out more. loudnorm works at 192 kHz
// internally, so its output is brought back to a rate every device takes.
var loudnessFilters = map[string]string{
	"":       "",
	"soft":   "lavfi=[loudnorm=I=-16:TP=-1.5:LRA=11,aresample=48000]",
	"strong": "lavfi=[dynaudnorm=f=250:g=15:p=0.9]",
}

// SetLoudness applies to the running title and to every later one.
func (m *MPV) SetLoudness(mode string) error {
	filter, ok := loudnessFilters[mode]
	if !ok {
		return fmt.Errorf("unknown loudness mode %q", mode)
	}
	m.loudness = mode
	if m.conn == nil {
		return nil
	}
	return m.call(nil, "set_property", "af", filter)
}

type reply struct {
	ID        int             `json:"request_id"`
	Error     string          `json:"error"`
	Event     string          `json:"event"`
	Reason    string          `json:"reason"`
	FileError string          `json:"file_error"`
	Data      json.RawMessage `json:"data"`
}

// cacheArgs bound mpv's network cache. Its defaults (150 MiB ahead, 50 MiB
// back, readahead limited only by size) let one long Audible or podcast
// stream fill RAM at download speed: on a 1 GB Pi 4 mpv reached ~267 MB and
// the box froze. Five minutes ahead and 8 MiB back (≈ 8 min at 128 kbit/s)
// still cover Wi-Fi dropouts and the skip-back buttons.
var cacheArgs = []string{"--cache-secs=300", "--demuxer-max-bytes=24MiB", "--demuxer-max-back-bytes=8MiB"}

// FloatOutput makes mpv apply its volume in floating point. With 16- and
// 24-bit sources (WAV, FLAC, CD) mpv otherwise rounds the gain to 1/256: up to
// 12 % that is zero, so the title plays in complete silence, and the next
// steps are uneven. Lossy formats are decoded to float anyway.
const FloatOutput = "--audio-format=float"

var opticalTrackPath = regexp.MustCompile("^cdda:///dev/(sr(?:0|[1-9][0-9]?))/track/([1-9][0-9]?)$")

func (*MPV) Name() string { return "mpv" }

// cancelAware reports ctx's own error instead of a raw IPC error (typically
// "use of closed network connection" from the cancellation hook below) once
// ctx has been cancelled, so Controller.load can tell a superseded load
// (context.Canceled, never a visible playback error) apart from a genuine
// mpv failure -- see HW-001.
func cancelAware(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
func (m *MPV) Load(ctx context.Context, path string, volume int) (err error) {
	if err = m.Stop(); err != nil {
		return err
	}
	m.dir, err = os.MkdirTemp("", "mupibox-mpv-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = m.Stop()
		}
	}()
	socket := filepath.Join(m.dir, "ipc")
	args := []string{"--no-config", "--no-video", "--no-terminal", "--input-default-bindings=no", "--input-vo-keyboard=no", "--idle=yes", "--keep-open=yes", "--pause=yes", "--volume=" + fmt.Sprint(volume), FloatOutput, "--input-ipc-server=" + socket}
	args = append(args, cacheArgs...)
	if filter := loudnessFilters[m.loudness]; filter != "" {
		args = append(args, "--af="+filter)
	}
	if debuglog.Enabled() {
		// mpv's own messages (stream, demuxer, audio output) on stderr, i.e.
		// in the journal, without the status line and without reading stdin.
		args[2] = "--no-input-terminal"
		args = append(args, "--msg-level=all=v,statusline=no", "--term-osd=no")
	}
	if m.NullOutput {
		args = append(args, "--ao=null")
	}
	if m.Device != "" {
		args = append(args, "--audio-device="+m.Device)
	}
	// Convert the private, host-validated CD track URI to mpv CDDA options.
	// Only /dev/srN and a 1..99 track number can become process arguments.
	if optical := opticalTrackPath.FindStringSubmatch(path); optical != nil {
		track, _ := strconv.Atoi(optical[2])
		args = append(args, "--cdda-device=/dev/"+optical[1],
			"--start=#"+strconv.Itoa(track), "--end=#"+strconv.Itoa(track+1))
		path = "cdda://"
	}
	m.cmd = exec.Command("mpv", args...)
	m.cmd.Stderr = os.Stderr
	if debuglog.Enabled() {
		m.cmd.Stderr = debuglog.NewWriter(os.Stderr)
	}
	if err = m.cmd.Start(); err != nil {
		m.cmd = nil
		return fmt.Errorf("start mpv: %w", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.conn, err = net.DialTimeout("unix", socket, 100*time.Millisecond)
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err != nil {
		return fmt.Errorf("mpv IPC: %w", err)
	}
	// HW-001: capture the connection in a local variable, not m.conn, for the
	// cancellation hook below. m.conn can be reassigned by a *later* Load()
	// call once this one has returned (e.g. a superseding Play B, serialized
	// by the controller's backendMu, reusing the same *MPV); a hook that read
	// m.conn at fire time could then close that unrelated newer connection
	// instead of this one. stop() (the AfterFunc canceller) only prevents a
	// not-yet-started firing -- it does not wait for an in-flight one -- so
	// this local capture is the only way to guarantee the hook only ever
	// touches the connection it was registered for.
	conn := m.conn
	stopCancelHook := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCancelHook()
	m.decoder = json.NewDecoder(m.conn)
	if m.Device != "" {
		if err = m.checkDeviceAvailable(); err != nil {
			return cancelAware(ctx, err)
		}
	}
	// Send load without discarding file-loaded events that can precede its reply.
	m.seq++
	request := m.seq
	_ = m.conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err = json.NewEncoder(m.conn).Encode(map[string]any{"command": []any{"loadfile", path, "replace"}, "request_id": request}); err != nil {
		return cancelAware(ctx, err)
	}
	// "file-loaded" only means the demuxer/codec resolved -- mpv still opens
	// the audio device afterwards (even while --pause=yes) and that can fail
	// on its own, observed for real with a busy exclusive ALSA device (two
	// mpv processes racing for the same plughw handle): file-loaded fires,
	// then later a separate "end-file"/error arrives.
	endFile := func(r reply) error {
		reason := r.Reason
		if reason == "" {
			reason = "unknown"
		}
		detail := r.FileError
		if detail == "" {
			detail = reason
		}
		return fmt.Errorf("mpv could not play audio (%s): %s", reason, detail)
	}
	accepted, started := false, false
	for !started || !accepted {
		var r reply
		if err = m.decoder.Decode(&r); err != nil {
			return cancelAware(ctx, fmt.Errorf("load audio: %w", err))
		}
		if r.Event == "end-file" {
			return endFile(r)
		}
		if r.Event == "playback-restart" {
			started = true
		}
		if r.ID == request {
			if r.Error != "success" {
				return errors.New(r.Error)
			}
			accepted = true
		}
	}
	// Even "playback-restart" can fire optimistically just before mpv's own
	// ALSA open call fails (observed for real on the exclusive-device-busy
	// case above): give it a short grace window to reveal a trailing
	// end-file/error before trusting that audio is actually coming out.
	// json.Decoder caches the first read error it ever sees and keeps
	// returning it forever after (encoding/json's refill() sets dec.err),
	// so a deliberately provoked read-deadline timeout permanently poisons
	// m.decoder for every later call unless replaced -- safe to replace here
	// because a timeout only fires once the decoder's internal buffer is
	// fully drained, so no buffered-but-unread bytes are lost.
	_ = m.conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	for {
		var r reply
		if err = m.decoder.Decode(&r); err != nil {
			if os.IsTimeout(err) {
				err = nil
				break
			}
			return cancelAware(ctx, fmt.Errorf("load audio: %w", err))
		}
		if r.Event == "end-file" {
			_ = m.conn.SetReadDeadline(time.Time{})
			return endFile(r)
		}
	}
	_ = m.conn.SetReadDeadline(time.Time{})
	m.decoder = json.NewDecoder(m.conn)
	if err = ctx.Err(); err != nil {
		return err
	}
	return cancelAware(ctx, m.Pause(false))
}

// checkDeviceAvailable rejects a configured device that mpv's own live
// enumeration no longer lists (e.g. the MuPiHAT card vanished after being
// selected) instead of silently letting mpv fall back to its own default
// output -- see docs/mupihat.md's "known gap".
func (m *MPV) checkDeviceAvailable() error {
	var devices []struct {
		Name string `json:"name"`
	}
	if err := m.call(&devices, "get_property", "audio-device-list"); err != nil {
		return fmt.Errorf("mpv audio-device-list: %w", err)
	}
	for _, d := range devices {
		if d.Name == m.Device {
			return nil
		}
	}
	return fmt.Errorf("configured audio device %q is not available", m.Device)
}
func (m *MPV) call(out any, args ...any) error {
	if m.conn == nil {
		return errors.New("mpv is not running")
	}
	_ = m.conn.SetDeadline(time.Now().Add(2 * time.Second))
	m.seq++
	if err := json.NewEncoder(m.conn).Encode(map[string]any{"command": args, "request_id": m.seq}); err != nil {
		return err
	}
	for {
		var r reply
		if err := m.decoder.Decode(&r); err != nil {
			return err
		}
		if r.ID != m.seq {
			continue
		}
		if r.Error != "success" {
			return errors.New(r.Error)
		}
		if out != nil {
			return json.Unmarshal(r.Data, out)
		}
		return nil
	}
}
func (m *MPV) Pause(v bool) error { return m.call(nil, "set_property", "pause", v) }
func (m *MPV) Volume(v int) error {
	if m.conn == nil {
		return nil
	}
	return m.call(nil, "set_property", "volume", v)
}

// Speed keeps the pitch (mpv's audio-pitch-correction). Every Load starts a
// new process at normal speed.
func (m *MPV) Speed(v float64) error { return m.call(nil, "set_property", "speed", v) }
func (m *MPV) Seek(v float64) error  { return m.call(nil, "seek", v, "absolute+exact") }

// batchReq is one pending get_property query within a callBatch call: its
// mpv command, where to decode a successful reply's data.
type batchReq struct {
	args []any
	out  any
}

// callBatch pipelines multiple get_property commands into a single Write
// (HW-OPT-001: Snapshot() previously ran 5-7 separate encode+write+wait
// cycles through call(), one per property) instead of one write+wait per
// property. request IDs are still unique per request (m.seq, same
// counter call() uses), so replies are matched back to their request
// purely by ID -- mpv events and any reply that arrives out of order
// relative to the write order are both handled by the same "discard
// anything whose ID we are not waiting for" idiom call() already uses for
// a single request, generalized here to a set of pending IDs. A single
// deadline covers the whole batch, matching the same 2s ceiling call()
// already applies per request (not a per-property deadline: in the
// overwhelmingly common case the whole batch resolves in well under a
// millisecond anyway, see internal/audio/mpv_batch_test.go's baseline).
// Returns one error per request (nil for a cleanly resolved one) plus a
// transport-level error if the batch itself could not be completed (conn
// gone, write failed, or the read deadline fired with replies still
// outstanding) -- per-index errors are only ever an mpv-level
// property-unavailable or JSON-unmarshal error, never a transport error.
func (m *MPV) callBatch(reqs []batchReq) ([]error, error) {
	errs := make([]error, len(reqs))
	if m.conn == nil {
		return errs, errors.New("mpv is not running")
	}
	pending := make(map[int]int, len(reqs))
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for i, r := range reqs {
		m.seq++
		pending[m.seq] = i
		if err := enc.Encode(map[string]any{"command": r.args, "request_id": m.seq}); err != nil {
			return errs, err
		}
	}
	_ = m.conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := m.conn.Write(buf.Bytes()); err != nil {
		return errs, err
	}
	for len(pending) > 0 {
		var r reply
		if err := m.decoder.Decode(&r); err != nil {
			return errs, err
		}
		idx, ok := pending[r.ID]
		if !ok {
			continue
		} // event, or a reply for an ID we're not (or no longer) waiting for
		delete(pending, r.ID)
		if r.Error != "success" {
			errs[idx] = errors.New(r.Error)
			continue
		}
		if reqs[idx].out != nil {
			errs[idx] = json.Unmarshal(r.Data, reqs[idx].out)
		}
	}
	return errs, nil
}
func (m *MPV) Snapshot() (Snapshot, error) {
	var s Snapshot
	var icy1, icy2, icy3 string
	var cacheWait bool
	names := []string{"time-pos", "duration", "pause", "eof-reached"}
	reqs := []batchReq{
		{[]any{"get_property", "time-pos"}, &s.Position},
		{[]any{"get_property", "duration"}, &s.Duration},
		{[]any{"get_property", "pause"}, &s.Paused},
		{[]any{"get_property", "eof-reached"}, &s.Ended},
		// icy-title / metadata fallback chain (Phase 11 round, §2): best-effort
		// ICY "StreamTitle" for a live internet-radio stream -- mpv exposes
		// this as the dedicated "icy-title" property for a stream that sends
		// ICY metadata (Shoutcast/Icecast); a local file or a station without
		// ICY metadata simply has no such property, which mpv reports as a
		// normal property-unavailable error, not a real failure, so none of
		// these three ever abort the snapshot (unlike the four mandatory
		// queries above). Still queried unconditionally as part of the same
		// batch (even once a prior one already succeeded) rather than stopping
		// early like the old sequential icyTitle() did -- that early-return
		// saved one IPC call in the single best case (a stream whose top-level
		// icy-title succeeds right away) but cost extra round trips in every
		// other case; batching trades that micro-optimization for one write
		// covering the whole snapshot. The final NowPlaying value is identical
		// either way: first non-empty result in this same priority order wins.
		{[]any{"get_property", "icy-title"}, &icy1},
		{[]any{"get_property", "metadata/by-key/icy-title"}, &icy2},
		{[]any{"get_property", "metadata/by-key/StreamTitle"}, &icy3},
		// Best-effort too: true while a stream waits for data, which lets
		// the server check the internet at once instead of at its next
		// periodic check.
		{[]any{"get_property", "paused-for-cache"}, &cacheWait},
	}
	errs, batchErr := m.callBatch(reqs)
	for i, name := range names {
		if errs[i] != nil {
			return s, fmt.Errorf("mpv %s: %w", name, errs[i])
		}
		if batchErr != nil && errs[i] == nil {
			// This mandatory property never got a definitive reply before the
			// batch itself failed (dead connection, malformed stream, or the
			// shared deadline firing) -- attribute the failure to the first
			// still-undetermined mandatory property in declared order, exactly
			// the property a sequential call() loop would have been blocked on
			// first under the same transport condition.
			return s, fmt.Errorf("mpv %s: %w", name, batchErr)
		}
	}
	s.Buffering = cacheWait
	switch {
	case icy1 != "":
		s.NowPlaying = icy1
	case icy2 != "":
		s.NowPlaying = icy2
	case icy3 != "":
		s.NowPlaying = icy3
	}
	return s, nil
}
func (m *MPV) Stop() error {
	if m.conn != nil {
		_ = m.conn.Close()
		m.conn = nil
	}
	if m.cmd != nil {
		if m.cmd.Process != nil {
			_ = m.cmd.Process.Kill()
			_ = m.cmd.Wait()
		}
		m.cmd = nil
	}
	if m.dir != "" {
		err := os.RemoveAll(m.dir)
		m.dir = ""
		return err
	}
	return nil
}
func (m *MPV) Close() error { return m.Stop() }
