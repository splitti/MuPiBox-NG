package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestResolvePowerStatePriority(t *testing.T) {
	cases := []struct {
		standby, playing bool
		stage, want      string
	}{
		{true, true, "awake", powerStateStandby},
		{false, true, "off", powerStateDisplayOff},
		{false, true, "screensaver", powerStateIdle},
		{false, false, "dimmed", powerStateIdle},
		{false, true, "awake", powerStatePlaying},
		{false, true, "", powerStatePlaying},
		{false, false, "awake", powerStateInUse},
		{false, false, "", ""},
	}
	for _, tc := range cases {
		if got := resolvePowerState(tc.standby, tc.playing, tc.stage); got != tc.want {
			t.Errorf("resolvePowerState(%v,%v,%q)=%q want %q", tc.standby, tc.playing, tc.stage, got, tc.want)
		}
	}
}

func TestPowerStateDominantPerMinute(t *testing.T) {
	var tr powerStateTracker
	for _, s := range []string{powerStatePlaying, powerStatePlaying, powerStateIdle, ""} {
		tr.observe(s)
	}
	if got := tr.takeDominant(); got != powerStatePlaying {
		t.Fatalf("dominant=%q", got)
	}
	if got := tr.takeDominant(); got != "" {
		t.Fatalf("counts not reset: %q", got)
	}
	tr.observe(powerStateInUse)
	tr.observe(powerStateStandby)
	if got := tr.takeDominant(); got != powerStateStandby {
		t.Fatalf("tie must go to the higher-priority state, got %q", got)
	}
}

func TestPowerStateCPUAverage(t *testing.T) {
	var tr powerStateTracker
	now := time.Date(2026, 10, 14, 8, 0, 0, 0, time.UTC)
	if v := tr.takeCPUPercent(now, 1000, 800, true); v != nil {
		t.Fatalf("first call must have no average, got %v", *v)
	}
	v := tr.takeCPUPercent(now.Add(time.Minute), 2000, 1550, true)
	if v == nil || *v != 25 {
		t.Fatalf("cpu=%v want 25", v)
	}
	if v := tr.takeCPUPercent(now.Add(10*time.Minute), 3000, 2000, true); v != nil {
		t.Fatalf("average across a long pause must be dropped, got %v", *v)
	}
}

func TestIdleStateEndpointIsLocalAndValidated(t *testing.T) {
	a := &API{}
	h := a.Handler()
	post := func(remote, body string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/ui/idle-state", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if code := post("192.168.249.50:4000", `{"stage":"off"}`); code != http.StatusForbidden {
		t.Fatalf("remote caller status=%d", code)
	}
	if code := post("127.0.0.1:4000", `{"stage":"sleepy"}`); code != http.StatusBadRequest {
		t.Fatalf("invalid stage status=%d", code)
	}
	if code := post("127.0.0.1:4000", `{"stage":"screensaver"}`); code != http.StatusOK {
		t.Fatalf("valid stage status=%d", code)
	}
	if got := a.powerState.stage(); got != "screensaver" {
		t.Fatalf("stage=%q", got)
	}
}

func TestBatteryStateSummaries(t *testing.T) {
	start := time.Date(2026, 10, 14, 0, 0, 0, 0, time.UTC)
	rows := []store.BatterySample{}
	add := func(minute, percent, current int, state string, cpu float64) {
		p, c, u := percent, current, cpu
		rows = append(rows, store.BatterySample{Timestamp: start.Add(time.Duration(minute) * time.Minute), Percent: &p, CurrentMA: &c,
			BatteryPresent: true, PowerState: state, CPUPercent: &u})
	}
	// 60 minutes playing: 80 -> 70 % at -600 mA, 20 % CPU.
	for m := 0; m <= 60; m++ {
		add(m, 80-m/6, -600, powerStatePlaying, 20)
	}
	// 60 minutes standby: 70 -> 69 %, -100 mA.
	for m := 61; m <= 120; m++ {
		add(m, 70-(m-61)/59, -100, powerStateStandby, 2)
	}
	rows = append(rows, store.BatterySample{Timestamp: start.Add(121 * time.Minute), BatteryPresent: true})

	summaries := batteryStateSummaries(rows)
	byState := map[string]batteryStateSummary{}
	for _, s := range summaries {
		byState[s.State] = s
	}
	play, standby := byState[powerStatePlaying], byState[powerStateStandby]
	if play.Minutes != 61 || play.AvgDischargeMA == nil || *play.AvgDischargeMA != 600 || play.AvgCPUPercent == nil || *play.AvgCPUPercent != 20 {
		t.Fatalf("playing summary=%+v", play)
	}
	if play.DropPerHour == nil || *play.DropPerHour != 10 || play.FullRuntimeHours == nil || *play.FullRuntimeHours != 10 {
		t.Fatalf("playing rate=%v runtime=%v", play.DropPerHour, play.FullRuntimeHours)
	}
	if standby.AvgDischargeMA == nil || *standby.AvgDischargeMA != 100 || standby.DropPerHour == nil || *standby.DropPerHour >= 2 {
		t.Fatalf("standby summary=%+v", standby)
	}
	if byState["unknown"].Minutes != 1 {
		t.Fatalf("unknown samples must be counted: %+v", summaries)
	}
	if summaries[0].State != powerStateStandby {
		t.Fatalf("summaries must follow the state priority order: %+v", summaries)
	}
}

func TestBatterySamplePowerStateRoundTrip(t *testing.T) {
	s, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Minute)
	sample := batteryTestSample(now, 50, false, false)
	sample.PowerState = powerStateIdle
	cpu := 12.5
	sample.CPUPercent = &cpu
	if err := s.RecordBatterySample(sample); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordBatterySample(batteryTestSample(now.Add(time.Minute), 49, false, false)); err != nil {
		t.Fatal(err)
	}
	rows, err := s.BatterySamplesSince(now.Add(-time.Minute))
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	if rows[0].PowerState != powerStateIdle || rows[0].CPUPercent == nil || *rows[0].CPUPercent != 12.5 {
		t.Fatalf("first row=%+v", rows[0])
	}
	if rows[1].PowerState != "" || rows[1].CPUPercent != nil {
		t.Fatalf("unknown state and cpu must stay empty: %+v", rows[1])
	}
}

func TestHAV1WebURL(t *testing.T) {
	cases := map[string]string{
		"192.168.249.110:8443":  "http://192.168.249.110:8090/",
		"felixbox.local:8443": "http://felixbox.local:8090/",
		"[fd00::1]:8443":      "http://[fd00::1]:8090/",
		"mupibox":             "http://mupibox:8090/",
		"":                    "",
	}
	for in, want := range cases {
		if got := haV1WebURL(in); got != want {
			t.Errorf("haV1WebURL(%q)=%q want %q", in, got, want)
		}
	}
}
