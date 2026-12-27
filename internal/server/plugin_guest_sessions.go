package server

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"sync"

	"mupibox/internal/qtguest"
)

// guestSessions lets the touch interface end an app guest explicitly. Aborting
// a request in Qt leaves its connection open, so the backend would never learn
// that the page is gone and the guest would run on unseen.
type guestSessions struct {
	mu     sync.Mutex
	open   map[string]context.CancelFunc
	closed string // the last one closed, in case its request arrives later
}

// begin registers a session. It reports false when it was closed already or
// the name is in use.
func (s *guestSessions) begin(parent context.Context, id string) (context.Context, func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, used := s.open[id]; used || s.closed == id {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(parent)
	if s.open == nil {
		s.open = map[string]context.CancelFunc{}
	}
	s.open[id] = cancel
	return ctx, func() {
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.open, id)
	}, true
}

func (s *guestSessions) close(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = id
	if cancel := s.open[id]; cancel != nil {
		cancel()
	}
}

func (a *API) serveGuestClose(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !linksNativeRequest(r) {
		linksProblem(w, http.StatusForbidden, "local_host_required")
		return
	}
	var in struct {
		Socket string `json:"socket"`
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256))
	d.DisallowUnknownFields()
	if err != nil || contentType != "application/json" || d.Decode(&in) != nil || qtguest.LinksDisplay(in.Socket) == "" {
		linksProblem(w, http.StatusBadRequest, "invalid_request")
		return
	}
	a.guests.close(in.Socket)
	w.WriteHeader(http.StatusNoContent)
}
