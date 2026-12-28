package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/coder/websocket"
)

var errSoloistNotLoggedIn = errors.New("soloist: Spotify Connect session is not logged in")

type soloistCover struct {
	URL  string `json:"url"`
	Size string `json:"size"`
}

type soloistEntityRef struct {
	Entity *soloistEntity `json:"entity"`
}

type soloistEntity struct {
	URI         string `json:"uri"`
	EntityType  string `json:"entity_type"`
	Decorations struct {
		Identity struct {
			Name string `json:"name"`
		} `json:"identity"`
		VisualIdentity struct {
			Cover []soloistCover `json:"cover"`
		} `json:"visual_identity"`
		Parent   soloistEntityRef   `json:"parent"`
		Creators []soloistEntityRef `json:"creators"`
		Playback struct {
			DurationMS int64 `json:"duration_ms"`
		} `json:"playback"`
	} `json:"decorations"`
}

type soloistPosition struct {
	PositionMS  int64   `json:"position_ms"`
	TimestampMS int64   `json:"timestamp_ms"`
	Speed       float64 `json:"speed"`
}

type soloistEvent struct {
	Type       string           `json:"type"`
	LoggedIn   bool             `json:"logged_in"`
	IsActive   bool             `json:"is_active"`
	DeviceName string           `json:"device_name"`
	Status     string           `json:"status"`
	Item       *soloistEntity   `json:"item"`
	Position   *soloistPosition `json:"position"`
	Volume     int              `json:"volume"`
	Command    string           `json:"command"`
	Message    string           `json:"message"`
	Options    *soloistOptions  `json:"options"`
}

type soloistOptions struct {
	Shuffle bool   `json:"shuffle"`
	Repeat  string `json:"repeat"` // off, context or track
}

func (o *soloistOptions) apply(s *Status) {
	if o != nil {
		s.ShuffleContext, s.RepeatContext, s.RepeatTrack = o.Shuffle, o.Repeat == "context", o.Repeat == "track"
	}
}

func soloistTrack(entity *soloistEntity, position int64) *Track {
	if entity == nil || entity.URI == "" {
		return nil
	}
	track := &Track{
		URI:        entity.URI,
		Name:       entity.Decorations.Identity.Name,
		PositionMS: position,
		DurationMS: entity.Decorations.Playback.DurationMS,
	}
	if parent := entity.Decorations.Parent.Entity; parent != nil {
		track.AlbumName = parent.Decorations.Identity.Name
		track.AlbumURI = parent.URI
	}
	for _, creator := range entity.Decorations.Creators {
		if creator.Entity != nil && creator.Entity.Decorations.Identity.Name != "" {
			track.ArtistNames = append(track.ArtistNames, creator.Entity.Decorations.Identity.Name)
		}
	}
	track.AlbumCoverURL = preferredSoloistCover(entity.Decorations.VisualIdentity.Cover)
	if track.AlbumCoverURL == "" && entity.Decorations.Parent.Entity != nil {
		track.AlbumCoverURL = preferredSoloistCover(entity.Decorations.Parent.Entity.Decorations.VisualIdentity.Cover)
	}
	return track
}

func preferredSoloistCover(covers []soloistCover) string {
	for _, size := range []string{"large", "xlarge", "default", "small"} {
		for _, cover := range covers {
			if cover.Size == size && cover.URL != "" {
				return cover.URL
			}
		}
	}
	if len(covers) != 0 {
		return covers[0].URL
	}
	return ""
}

type SoloistClient struct {
	wsURL          string
	markLocalStart func()
	origin         func() string
	status         func() Status
}

func newSoloistClient(wsURL string, markLocalStart func(), origin func() string) *SoloistClient {
	return &SoloistClient{wsURL: wsURL, markLocalStart: markLocalStart, origin: origin}
}

func (c *SoloistClient) authenticatedConn(ctx context.Context) (*websocket.Conn, error) {
	conn, _, err := websocket.Dial(ctx, c.wsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("soloist: websocket: %w", err)
	}
	for {
		_, raw, readErr := conn.Read(ctx)
		if readErr != nil {
			conn.CloseNow()
			return nil, fmt.Errorf("soloist: authentication state: %w", readErr)
		}
		var ev soloistEvent
		if json.Unmarshal(raw, &ev) != nil || ev.Type != "auth_state" {
			continue
		}
		if !ev.LoggedIn {
			conn.CloseNow()
			return nil, errSoloistNotLoggedIn
		}
		return conn, nil
	}
}

func (c *SoloistClient) command(ctx context.Context, command string, fields map[string]any) error {
	conn, err := c.authenticatedConn(ctx)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	msg := map[string]any{"type": "command", "command": command}
	for key, value := range fields {
		msg[key] = value
	}
	if err := conn.Write(ctx, websocket.MessageText, mustJSON(msg)); err != nil {
		return fmt.Errorf("soloist: %s: %w", command, err)
	}
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("soloist: %s result: %w", command, err)
		}
		var ev soloistEvent
		if json.Unmarshal(raw, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "command_result":
			if ev.Command == command {
				return nil
			}
		case "error":
			return fmt.Errorf("soloist: %s: %s", command, ev.Message)
		}
	}
}

func mustJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}

func (c *SoloistClient) FetchStatus(ctx context.Context) (Status, error) {
	conn, _, err := websocket.Dial(ctx, c.wsURL, nil)
	if err != nil {
		return Status{}, fmt.Errorf("soloist: websocket: %w", err)
	}
	defer conn.CloseNow()
	loggedIn := false
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return Status{}, fmt.Errorf("soloist: status: %w", err)
		}
		var ev soloistEvent
		if json.Unmarshal(raw, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "auth_state":
			if !ev.LoggedIn {
				return Status{UpdatedAt: time.Now()}, nil
			}
			if !loggedIn {
				loggedIn = true
				if err := conn.Write(ctx, websocket.MessageText, mustJSON(map[string]any{"type": "command", "command": "get_state"})); err != nil {
					return Status{}, err
				}
			}
		case "playback_state":
			origin := "connect"
			if c.origin != nil && c.origin() != "" {
				origin = c.origin()
			}
			return statusFromSoloistPlayback(ev, origin), nil
		case "error":
			return Status{}, fmt.Errorf("soloist: get_state: %s", ev.Message)
		}
	}
}

func (c *SoloistClient) Play(ctx context.Context, uri, skipToURI string) error {
	if c.markLocalStart != nil {
		c.markLocalStart()
	}
	if err := c.command(ctx, "activate", nil); err != nil {
		return err
	}
	if uri != "" && c.status != nil {
		StartInOrder(ctx, c.status(), c)
	}
	if skipToURI != "" {
		// Soloist currently has no skip_to_uri-in-context command. Starting
		// the requested track is the safe fallback; MuPiBox keeps the known
		// browser context separately for its own UI.
		uri = skipToURI
	}
	fields := map[string]any{}
	if uri != "" {
		fields["uri"] = uri
	}
	return c.command(ctx, "play", fields)
}

func (c *SoloistClient) Pause(ctx context.Context) error {
	return c.command(ctx, "pause", nil)
}
func (c *SoloistClient) Resume(ctx context.Context) error {
	if c.markLocalStart != nil {
		c.markLocalStart()
	}
	if err := c.command(ctx, "activate", nil); err != nil {
		return err
	}
	return c.command(ctx, "play", nil)
}
func (c *SoloistClient) Next(ctx context.Context) error {
	return c.command(ctx, "skip_next", nil)
}
func (c *SoloistClient) Previous(ctx context.Context) error {
	return c.command(ctx, "skip_prev", nil)
}
func (c *SoloistClient) Seek(ctx context.Context, positionMS int64) error {
	return c.command(ctx, "seek", map[string]any{"position_ms": positionMS})
}
func (c *SoloistClient) SetShuffle(ctx context.Context, on bool) error {
	return c.command(ctx, "set_shuffle", map[string]any{"enabled": on})
}
func (c *SoloistClient) SetRepeat(ctx context.Context, mode string) error {
	if err := validRepeat(mode); err != nil {
		return err
	}
	// Soloist's documentation asks for this order: off first, then on.
	first, second := "set_repeat_track", "set_repeat_context"
	if mode == "one" {
		first, second = second, first
	}
	if err := c.command(ctx, first, map[string]any{"enabled": false}); err != nil {
		return err
	}
	return c.command(ctx, second, map[string]any{"enabled": mode != "off"})
}
func (c *SoloistClient) SetVolume(ctx context.Context, volume int) error {
	return c.command(ctx, "set_volume", map[string]any{"volume": volume})
}

type SoloistManager struct {
	wsURL string

	mu                 sync.RWMutex
	status             Status
	position           soloistPosition
	loggedIn           bool
	active             bool
	handler            func(string, Status)
	localStartDeadline time.Time
	client             *SoloistClient
	login              soloistLoginState
	recovery           *SoloistLoginRecovery
}

func NewSoloistManager(wsURL string) *SoloistManager {
	m := &SoloistManager{wsURL: wsURL}
	m.client = newSoloistClient(wsURL, m.markLocalStart, m.currentOrigin)
	m.client.status = m.Status
	return m
}

func (m *SoloistManager) Client() PlaybackClient { return m.client }

// MarkLocalStart identifies an explicit MuPiBox Web-API playback request
// as local for the event-driven source arbitration, not as a phone takeover.
func (m *SoloistManager) MarkLocalStart() { m.markLocalStart() }

func (m *SoloistManager) markLocalStart() {
	m.mu.Lock()
	m.localStartDeadline = time.Now().Add(4 * time.Second)
	m.mu.Unlock()
}

func (m *SoloistManager) currentOrigin() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.status.PlayOrigin != "" {
		return m.status.PlayOrigin
	}
	return "connect"
}

func (m *SoloistManager) originForStartLocked() string {
	if time.Now().Before(m.localStartDeadline) {
		return "mupibox"
	}
	return "connect"
}

func (m *SoloistManager) OnEvent(handler func(string, Status)) {
	m.mu.Lock()
	m.handler = handler
	m.mu.Unlock()
}

func (m *SoloistManager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.statusLocked()
}

// statusLocked returns the cached status with the track position
// interpolated to now. Callers hold m.mu (read or write).
func (m *SoloistManager) statusLocked() Status {
	status := m.status
	position := m.position
	if status.Track != nil {
		copyTrack := *status.Track
		if position.TimestampMS != 0 {
			pos := float64(position.PositionMS)
			if position.Speed != 0 {
				pos += float64(time.Now().UnixMilli()-position.TimestampMS) * position.Speed
			}
			if pos < 0 {
				pos = 0
			}
			if copyTrack.DurationMS > 0 && pos > float64(copyTrack.DurationMS) {
				pos = float64(copyTrack.DurationMS)
			}
			copyTrack.PositionMS = int64(math.Round(pos))
		}
		status.Track = &copyTrack
	}
	status.UpdatedAt = time.Now()
	return status
}

func (m *SoloistManager) Run(ctx context.Context) {
	defer m.markDisconnected()
	if recovery := m.loginRecovery(); recovery != nil {
		done := make(chan struct{})
		go func() { defer close(done); m.recoverLogin(ctx, *recovery, soloistRecoveryTick) }()
		defer func() { <-done }()
	}
	backoff := time.Second
	for ctx.Err() == nil {
		connected, err := m.runOnce(ctx)
		if connected {
			// A connection that worked was lost, e.g. because Soloist
			// restarted: reconnect quickly instead of continuing an old
			// backoff.
			backoff = time.Second
			if ctx.Err() == nil {
				m.markDisconnected()
			}
		}
		if err != nil && ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(2*backoff, soloistMaxReconnectDelay)
			continue
		}
		backoff = time.Second
	}
}

func (m *SoloistManager) runOnce(ctx context.Context) (connected bool, err error) {
	conn, _, err := websocket.Dial(ctx, m.wsURL, nil)
	if err != nil {
		return false, err
	}
	defer conn.CloseNow()
	m.resetLoginState()
	defer m.resetLoginState()
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return true, err
		}
		var ev soloistEvent
		if json.Unmarshal(raw, &ev) != nil {
			continue
		}
		m.applyEvent(ev)
	}
}

// markDisconnected drops the cached playback state once the Soloist event
// stream is lost. Otherwise a crashed or restarting Soloist stayed "playing"
// in the cache and every local play request failed with 409 while trying to
// pause it first. The interpolated position is frozen into the last track so
// resume progress stays correct; the next auth_state/playback_state after a
// reconnect rebuilds the real state.
func (m *SoloistManager) markDisconnected() {
	m.mu.Lock()
	if !m.status.Connected && !m.loggedIn && !m.active {
		m.mu.Unlock()
		return
	}
	m.status = disconnectedStatus(m.statusLocked())
	m.loggedIn, m.active = false, false
	m.position = soloistPosition{}
	handler := m.handler
	status := m.status
	m.mu.Unlock()
	if handler != nil {
		handler("disconnected", status)
	}
}

func (m *SoloistManager) applyEvent(ev soloistEvent) {
	m.mu.Lock()
	wasPlaying := m.status.Playing()
	switch ev.Type {
	case "auth_state":
		m.loggedIn, m.active = ev.LoggedIn, ev.IsActive
		if ev.LoggedIn {
			m.login.loggedOutSince = time.Time{}
		} else if !m.login.known || m.login.loggedIn {
			m.login.loggedOutSince = time.Now()
		}
		m.login.known, m.login.loggedIn = true, ev.LoggedIn
		m.status.Connected = m.loggedIn && m.active
		// auth_state does not describe playback. Until the playback_state
		// snapshot that Soloist sends next arrives, never infer "playing"
		// from Go's zero values for Stopped/Paused.
		m.status.Stopped, m.status.Paused, m.status.Buffering = true, false, false
		if !ev.LoggedIn {
			m.status.Track = nil
		}
	case "device_changed":
		m.active = ev.IsActive
		m.status.Connected = m.loggedIn && m.active
	case "playback_state":
		origin := m.status.PlayOrigin
		next := statusFromSoloistPlayback(ev, origin)
		m.active = ev.IsActive
		next.Connected = m.loggedIn && m.active
		if next.Playing() && !wasPlaying {
			next.PlayOrigin = m.originForStartLocked()
		} else if next.PlayOrigin == "" {
			next.PlayOrigin = "connect"
		}
		m.status = next
		if ev.Position != nil {
			m.position = *ev.Position
		}
	case "track_changed":
		position := int64(0)
		if m.status.Track != nil {
			position = m.status.Track.PositionMS
		}
		m.status.Track = soloistTrack(ev.Item, position)
	case "playback_changed":
		m.status.Stopped = ev.Status == "idle"
		m.status.Paused = ev.Status == "paused"
		m.status.Buffering = ev.Status == "buffering"
		if ev.Status == "playing" && !wasPlaying {
			m.status.PlayOrigin = m.originForStartLocked()
		}
	case "options_changed":
		ev.Options.apply(&m.status)
	case "volume_changed":
		m.status.Volume = ev.Volume
		m.status.VolumeSteps = 100
	case "position_sync":
		if ev.Position != nil {
			m.position = *ev.Position
			if m.status.Track != nil {
				m.status.Track.PositionMS = ev.Position.PositionMS
			}
		}
	}
	m.status.UpdatedAt = time.Now()
	handler := m.handler
	status := m.status
	m.mu.Unlock()
	if handler != nil {
		handler(ev.Type, status)
	}
}

func statusFromSoloistPlayback(ev soloistEvent, origin string) Status {
	position := int64(0)
	if ev.Position != nil {
		position = ev.Position.PositionMS
	}
	status := Status{
		Connected:   ev.IsActive,
		Stopped:     ev.Status == "idle",
		Paused:      ev.Status == "paused",
		Buffering:   ev.Status == "buffering",
		Volume:      ev.Volume,
		VolumeSteps: 100,
		Track:       soloistTrack(ev.Item, position),
		PlayOrigin:  origin,
		UpdatedAt:   time.Now(),
	}
	ev.Options.apply(&status)
	return status
}
