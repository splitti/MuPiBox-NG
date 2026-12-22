package updater

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSystemctlServicesStopsCriticalAndOptionalUnitsTogether(t *testing.T) {
	var calls [][]string
	s := SystemctlServices{
		Units:         []string{"mupibox-ng.service", "mupibox-system-agent.service"},
		OptionalUnits: []string{"mupibox-ui.service"},
		run: func(_ context.Context, args ...string) error {
			calls = append(calls, append([]string{}, args...))
			return nil
		},
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"stop", "mupibox-ng.service", "mupibox-system-agent.service", "mupibox-ui.service"}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls=%v want=%v", calls, want)
	}
}

func TestSystemctlServicesOptionalStartFailureIsNonFatal(t *testing.T) {
	var calls [][]string
	s := SystemctlServices{
		Units:         []string{"mupibox-ng.service", "mupibox-system-agent.service"},
		OptionalUnits: []string{"mupibox-ui.service"},
		run: func(_ context.Context, args ...string) error {
			calls = append(calls, append([]string{}, args...))
			if len(args) > 1 && args[1] == "mupibox-ui.service" {
				return errors.New("display unavailable")
			}
			return nil
		},
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("optional unit failure must not fail update: %v", err)
	}
	want := [][]string{
		{"start", "mupibox-ng.service", "mupibox-system-agent.service"},
		{"start", "mupibox-ui.service"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls=%v want=%v", calls, want)
	}
}

func TestSystemctlServicesCriticalStartFailureIsFatal(t *testing.T) {
	criticalErr := errors.New("backend failed")
	var calls [][]string
	s := SystemctlServices{
		Units:         []string{"mupibox-ng.service"},
		OptionalUnits: []string{"mupibox-ui.service"},
		run: func(_ context.Context, args ...string) error {
			calls = append(calls, append([]string{}, args...))
			return criticalErr
		},
	}
	if err := s.Start(context.Background()); !errors.Is(err, criticalErr) {
		t.Fatalf("expected critical error, got %v", err)
	}
	want := [][]string{{"start", "mupibox-ng.service"}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("optional units must not start after critical failure: calls=%v", calls)
	}
}

func TestSystemctlServicesQuiescesPort80BeforeBackingUpAndRestoresIt(t *testing.T) {
	var calls [][]string
	active := map[string]bool{"mupibox-web-port80.socket": true, "mupibox-web-port80.service": true}
	s := &SystemctlServices{
		Units:          []string{"mupibox-ng.service", "mupibox-system-agent.service"},
		OptionalUnits:  []string{"mupibox-spotify.service"},
		SocketUnits:    []string{"mupibox-web-port80.socket"},
		DependentUnits: []string{"mupibox-web-port80.service"},
		run: func(_ context.Context, args ...string) error {
			calls = append(calls, append([]string{}, args...))
			switch args[0] {
			case "is-active":
				if active[args[2]] {
					return nil
				}
				return errors.New("inactive or not installed")
			case "stop":
				for _, unit := range args[1:] {
					active[unit] = false
				}
			case "start":
				for _, unit := range args[1:] {
					active[unit] = true
				}
			}
			return nil
		},
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"is-active", "--quiet", "mupibox-web-port80.socket"},
		{"stop", "mupibox-web-port80.socket"},
		{"is-active", "--quiet", "mupibox-web-port80.socket"},
		{"is-active", "--quiet", "mupibox-web-port80.service"},
		{"stop", "mupibox-web-port80.service"},
		{"stop", "mupibox-ng.service", "mupibox-system-agent.service", "mupibox-spotify.service"},
		{"start", "mupibox-ng.service", "mupibox-system-agent.service"},
		{"start", "mupibox-spotify.service"},
		{"start", "mupibox-web-port80.socket"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls=%v want=%v", calls, want)
	}
}

func TestSystemctlServicesDoesNotEnableInactiveSocket(t *testing.T) {
	var calls [][]string
	s := &SystemctlServices{
		Units:          []string{"mupibox-ng.service"},
		SocketUnits:    []string{"mupibox-web-port80.socket"},
		DependentUnits: []string{"mupibox-web-port80.service"},
		run: func(_ context.Context, args ...string) error {
			calls = append(calls, append([]string{}, args...))
			if args[0] == "is-active" {
				return errors.New("inactive or missing")
			}
			return nil
		},
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"is-active", "--quiet", "mupibox-web-port80.socket"},
		{"is-active", "--quiet", "mupibox-web-port80.service"},
		{"stop", "mupibox-ng.service"},
		{"start", "mupibox-ng.service"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("inactive port80 socket must remain inactive: calls=%v want=%v", calls, want)
	}
}

func TestSystemctlServicesRefusesToStopBackendIfListenerRemainsActive(t *testing.T) {
	var calls [][]string
	s := &SystemctlServices{
		Units:       []string{"mupibox-ng.service"},
		SocketUnits: []string{"mupibox-web-port80.socket"},
		run: func(_ context.Context, args ...string) error {
			calls = append(calls, append([]string{}, args...))
			return nil // socket remains active despite a successful stop job
		},
	}
	if err := s.Stop(context.Background()); err == nil {
		t.Fatal("must refuse backup if the socket is still active")
	}
	want := [][]string{
		{"is-active", "--quiet", "mupibox-web-port80.socket"},
		{"stop", "mupibox-web-port80.socket"},
		{"is-active", "--quiet", "mupibox-web-port80.socket"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("must not stop backend after listener failure: calls=%v want=%v", calls, want)
	}
}

// A candidate whose critical start fails returns before the listeners are
// restored. The rollback's second Stop no longer sees the socket as active,
// yet the rollback's Start must still bring it back.
func TestSystemctlServicesRestoresListenerAfterFailedStartAndSecondStop(t *testing.T) {
	active := map[string]bool{"mupibox-web-port80.socket": true}
	failBackendStart := true
	s := &SystemctlServices{
		Units:       []string{"mupibox-ng.service"},
		SocketUnits: []string{"mupibox-web-port80.socket"},
		run: func(_ context.Context, args ...string) error {
			switch args[0] {
			case "is-active":
				if active[args[2]] {
					return nil
				}
				return errors.New("inactive")
			case "stop":
				for _, unit := range args[1:] {
					active[unit] = false
				}
			case "start":
				if args[1] == "mupibox-ng.service" && failBackendStart {
					return errors.New("candidate failed to start")
				}
				for _, unit := range args[1:] {
					active[unit] = true
				}
			}
			return nil
		},
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("expected the candidate start to fail")
	}
	failBackendStart = false
	if err := s.Stop(context.Background()); err != nil { // rollback stop
		t.Fatal(err)
	}
	if err := s.Start(context.Background()); err != nil { // previous release
		t.Fatal(err)
	}
	if !active["mupibox-web-port80.socket"] {
		t.Fatal("port-80 listener stayed disabled after the rollback")
	}
}

// A backend that accepts the connection but never answers must not block
// the caller beyond the per-request bound, even on an unbounded context.
func TestHTTPHealthCheckerEndsHungRequest(t *testing.T) {
	release := make(chan struct{})
	hung := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer hung.Close()
	defer close(release) // runs first: lets Close return even if a request is stuck
	done := make(chan error, 1)
	go func() { done <- (HTTPHealthChecker{URL: hung.URL}).Healthy(context.Background()) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a hung request must not count as healthy")
		}
	case <-time.After(8 * time.Second): // default per-request bound is 5 s
		t.Fatal("health request without per-request timeout hung")
	}
	start := time.Now()
	if err := (HTTPHealthChecker{URL: hung.URL, Timeout: 100 * time.Millisecond}).Healthy(context.Background()); err == nil {
		t.Fatal("a hung request must not count as healthy")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("explicit timeout ignored: %s", elapsed)
	}
}

// A failed stop job is checked unit by unit: units that are inactive or
// failed (or not installed, which systemd reports as inactive) count as
// stopped; anything else keeps the error, because the database must not be
// restored under a running process.
func TestSystemctlServicesStopFailureVerifiesUnitStates(t *testing.T) {
	cases := []struct {
		name    string
		states  map[string]string
		query   error
		wantErr string
	}{
		{name: "all stopped", states: map[string]string{"mupibox-ng.service": "inactive", "mupibox-ui.service": "failed"}},
		{name: "deactivating", states: map[string]string{"mupibox-ng.service": "deactivating", "mupibox-ui.service": "inactive"}, wantErr: "still running: mupibox-ng.service (deactivating)"},
		{name: "state unknown", query: errors.New("bus unavailable"), wantErr: "unit state unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := SystemctlServices{
				Units:         []string{"mupibox-ng.service"},
				OptionalUnits: []string{"mupibox-ui.service"},
				run: func(_ context.Context, args ...string) error {
					if args[0] == "stop" {
						return errors.New("job failed")
					}
					return nil
				},
				query: func(_ context.Context, args ...string) (string, error) {
					if tc.query != nil {
						return "", tc.query
					}
					want := []string{"show", "--property=ActiveState", "--value"}
					if !reflect.DeepEqual(args[:3], want) {
						t.Fatalf("query args=%v", args)
					}
					return tc.states[args[3]], nil
				},
			}
			err := s.Stop(context.Background())
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("units are stopped, got %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("err=%v, want %q", err, tc.wantErr)
			}
		})
	}
}

// StartIssues reports what Start left out without failing, and is reset
// by the next Start.
func TestSystemctlServicesStartIssues(t *testing.T) {
	failOptional := true
	socketActive := true
	s := &SystemctlServices{
		Units:         []string{"mupibox-ng.service"},
		OptionalUnits: []string{"mupibox-ui.service"},
		SocketUnits:   []string{"mupibox-web-port80.socket"},
		run: func(_ context.Context, args ...string) error {
			switch {
			case args[0] == "is-active" && socketActive:
				return nil
			case args[0] == "is-active":
				return errors.New("inactive")
			case args[0] == "stop" && args[1] == "mupibox-web-port80.socket":
				socketActive = false
			case args[0] == "start" && args[1] == "mupibox-ui.service" && failOptional:
				return errors.New("display unavailable")
			case args[0] == "start" && args[1] == "mupibox-web-port80.socket" && failOptional:
				return errors.New("address already in use")
			case args[0] == "start" && args[1] == "mupibox-web-port80.socket":
				socketActive = true
			}
			return nil
		},
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	issues := strings.Join(s.StartIssues(), "; ")
	if !strings.Contains(issues, "optional services") || !strings.Contains(issues, "mupibox-web-port80.socket") {
		t.Fatalf("issues=%q", issues)
	}
	failOptional = false
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := s.StartIssues(); len(got) != 0 {
		t.Fatalf("a complete start must clear the issues, got %v", got)
	}
}
