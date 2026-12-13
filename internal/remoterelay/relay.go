package remoterelay

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	maxMessageBytes   = 24 * 1024
	maxBoxChannels    = 16
	writeTimeout      = 3 * time.Second
	registerTimeout   = 8 * time.Second
	maxMessagesSecond = 60
)

type wireMessage struct {
	Type     string   `json:"type"`
	Role     string   `json:"role,omitempty"`
	Channel  string   `json:"channel,omitempty"`
	Channels []string `json:"channels,omitempty"`
	Nonce    string   `json:"nonce,omitempty"`
	Seq      uint64   `json:"seq,omitempty"`
	Payload  string   `json:"payload,omitempty"`
	Error    string   `json:"error,omitempty"`
}

type connection struct {
	ws       *websocket.Conn
	writeMu  sync.Mutex
	role     string
	channels map[string]struct{}
	closed   atomic.Bool

	rateMu    sync.Mutex
	rateAt    time.Time
	rateCount int
}

func (c *connection) write(msg wireMessage) error {
	if c == nil || c.closed.Load() {
		return errors.New("connection closed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return wsjsonWrite(ctx, c.ws, msg)
}

func (c *connection) allowMessage() bool {
	c.rateMu.Lock()
	defer c.rateMu.Unlock()
	now := time.Now()
	if c.rateAt.IsZero() || now.Sub(c.rateAt) >= time.Second {
		c.rateAt = now
		c.rateCount = 0
	}
	c.rateCount++
	return c.rateCount <= maxMessagesSecond
}

type Server struct {
	mu       sync.RWMutex
	boxes    map[string]*connection
	apps     map[string]*connection
	maxConns int64
	active   atomic.Int64
}

func New(maxConnections int) *Server {
	if maxConnections <= 0 {
		maxConnections = 2000
	}
	return &Server{
		boxes:    map[string]*connection{},
		apps:     map[string]*connection{},
		maxConns: int64(maxConnections),
	}
}

func validChannel(channel string) bool {
	if len(channel) < 32 || len(channel) > 96 {
		return false
	}
	for _, r := range channel {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		boxCount := uniqueConnections(s.boxes)
		appCount := uniqueConnections(s.apps)
		s.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":                 true,
			"active_connections": s.active.Load(),
			"box_connections":    boxCount,
			"app_connections":    appCount,
		})
	})
	mux.HandleFunc("GET /relay/v1", s.handleRelay)
	return mux
}

func uniqueConnections(items map[string]*connection) int {
	seen := map[*connection]struct{}{}
	for _, conn := range items {
		if conn != nil {
			seen[conn] = struct{}{}
		}
	}
	return len(seen)
}

func originAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true // native/box client
	}
	return origin == "https://app.mupibox.de" ||
		strings.HasPrefix(origin, "http://127.0.0.1:") ||
		strings.HasPrefix(origin, "http://localhost:")
}

func (s *Server) acquireConnection() bool {
	for {
		current := s.active.Load()
		if current >= s.maxConns {
			return false
		}
		if s.active.CompareAndSwap(current, current+1) {
			return true
		}
	}
}

func (s *Server) handleRelay(w http.ResponseWriter, r *http.Request) {
	if !originAllowed(r) {
		http.Error(w, "origin denied", http.StatusForbidden)
		return
	}
	if !s.acquireConnection() {
		http.Error(w, "relay capacity reached", http.StatusServiceUnavailable)
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // origin is validated above; box clients send no Origin.
	})
	if err != nil {
		s.active.Add(-1)
		return
	}
	ws.SetReadLimit(maxMessageBytes)
	conn := &connection{ws: ws, channels: map[string]struct{}{}}
	defer func() {
		conn.closed.Store(true)
		s.unregister(conn)
		s.active.Add(-1)
		_ = ws.Close(websocket.StatusNormalClosure, "")
	}()

	ctx, cancel := context.WithTimeout(r.Context(), registerTimeout)
	msg, err := wsjsonRead(ctx, ws)
	cancel()
	if err != nil {
		_ = ws.Close(websocket.StatusPolicyViolation, "registration required")
		return
	}
	if err := s.register(conn, msg); err != nil {
		_ = conn.write(wireMessage{Type: "error", Error: err.Error()})
		_ = ws.Close(websocket.StatusPolicyViolation, "invalid registration")
		return
	}
	_ = conn.write(wireMessage{Type: "registered", Role: conn.role})

	for {
		msg, err := wsjsonRead(r.Context(), ws)
		if err != nil {
			return
		}
		if !conn.allowMessage() {
			_ = conn.write(wireMessage{Type: "error", Error: "rate limit exceeded"})
			_ = ws.Close(websocket.StatusPolicyViolation, "rate limit exceeded")
			return
		}
		if msg.Type != "hello" && msg.Type != "data" {
			continue
		}
		if msg.Type == "hello" && (len(msg.Nonce) < 16 || len(msg.Nonce) > 128) {
			continue
		}
		if msg.Type == "data" && (msg.Seq == 0 || len(msg.Payload) == 0 || len(msg.Payload) > maxMessageBytes) {
			continue
		}
		s.forward(conn, msg)
	}
}

func (s *Server) register(conn *connection, msg wireMessage) error {
	role := strings.ToLower(strings.TrimSpace(msg.Role))
	switch role {
	case "box":
		if len(msg.Channels) == 0 || len(msg.Channels) > maxBoxChannels {
			return errors.New("box registration requires 1..16 channels")
		}
		seen := map[string]struct{}{}
		for _, channel := range msg.Channels {
			if !validChannel(channel) {
				return errors.New("invalid channel")
			}
			if _, exists := seen[channel]; exists {
				continue
			}
			seen[channel] = struct{}{}
		}
		if len(seen) == 0 {
			return errors.New("no valid channels")
		}
		conn.role = role
		conn.channels = seen
		s.mu.Lock()
		for channel := range seen {
			if old := s.boxes[channel]; old != nil && old != conn {
				go old.write(wireMessage{Type: "replaced", Channel: channel})
			}
			s.boxes[channel] = conn
		}
		apps := make(map[string]*connection, len(seen))
		for channel := range seen {
			if app := s.apps[channel]; app != nil {
				apps[channel] = app
			}
		}
		s.mu.Unlock()
		for channel, app := range apps {
			_ = app.write(wireMessage{Type: "peer_connected", Channel: channel})
			_ = conn.write(wireMessage{Type: "peer_connected", Channel: channel})
		}
		return nil
	case "app":
		channel := strings.TrimSpace(msg.Channel)
		if !validChannel(channel) {
			return errors.New("invalid channel")
		}
		conn.role = role
		conn.channels = map[string]struct{}{channel: {}}
		s.mu.Lock()
		old := s.apps[channel]
		s.apps[channel] = conn
		box := s.boxes[channel]
		s.mu.Unlock()
		if old != nil && old != conn {
			go func() {
				_ = old.write(wireMessage{Type: "replaced", Channel: channel})
				_ = old.ws.Close(websocket.StatusNormalClosure, "replaced")
			}()
		}
		if box != nil {
			_ = conn.write(wireMessage{Type: "peer_connected", Channel: channel})
			_ = box.write(wireMessage{Type: "peer_connected", Channel: channel})
		} else {
			_ = conn.write(wireMessage{Type: "peer_offline", Channel: channel})
		}
		return nil
	default:
		return errors.New("role must be box or app")
	}
}

func (s *Server) unregister(conn *connection) {
	if conn == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for channel := range conn.channels {
		if conn.role == "box" {
			if s.boxes[channel] == conn {
				delete(s.boxes, channel)
				if app := s.apps[channel]; app != nil {
					go app.write(wireMessage{Type: "peer_offline", Channel: channel})
				}
			}
		} else if conn.role == "app" {
			if s.apps[channel] == conn {
				delete(s.apps, channel)
			}
		}
	}
}

func (s *Server) forward(from *connection, msg wireMessage) {
	channel := strings.TrimSpace(msg.Channel)
	if channel == "" && from.role == "app" {
		for c := range from.channels {
			channel = c
			break
		}
	}
	if _, ok := from.channels[channel]; !ok {
		return
	}
	msg.Channel = channel

	s.mu.RLock()
	var target *connection
	if from.role == "app" {
		if s.apps[channel] != from {
			s.mu.RUnlock()
			return
		}
		target = s.boxes[channel]
	} else {
		if s.boxes[channel] != from {
			s.mu.RUnlock()
			return
		}
		target = s.apps[channel]
	}
	s.mu.RUnlock()
	if target == nil {
		if from.role == "app" {
			_ = from.write(wireMessage{Type: "peer_offline", Channel: channel})
		}
		return
	}
	if err := target.write(msg); err != nil {
		log.Printf("remote relay: peer write failed")
	}
}

func wsjsonRead(ctx context.Context, ws *websocket.Conn) (wireMessage, error) {
	_, data, err := ws.Read(ctx)
	if err != nil {
		return wireMessage{}, err
	}
	var msg wireMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		return wireMessage{}, err
	}
	return msg, nil
}

func wsjsonWrite(ctx context.Context, ws *websocket.Conn, msg wireMessage) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return ws.Write(ctx, websocket.MessageText, data)
}
