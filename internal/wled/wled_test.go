package wled

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOnlyPrivateAddresses(t *testing.T) {
	for _, bad := range []string{"8.8.8.8", "127.0.0.1", "169.254.1.1", "wled.local", "", "192.168.1.2:0", "192.168.1.2/json", "user@192.168.1.2"} {
		if _, e := ParseAddress(bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	for _, good := range []string{"192.168.1.2", "10.0.0.5:8080", "fd00::1"} {
		if _, e := ParseAddress(good); e != nil {
			t.Fatal(good, e)
		}
	}
}

func TestReadAndSend(t *testing.T) {
	old := Allowed
	Allowed = func(net.IP) bool { return true }
	defer func() { Allowed = old }()
	var sent string
	brand := "WLED"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			io.WriteString(w, `{"state":{"on":true,"bri":40,"ps":2},"info":{"brand":"`+brand+`","name":"Shelf","mac":"aa","ver":"0.15"},"effects":["Solid","Blink"]}`)
		case "/presets.json":
			io.WriteString(w, `{"0":{},"2":{"n":"Night"},"1":{"n":"Party"}}`)
		case "/json/state":
			body, _ := io.ReadAll(r.Body)
			sent = string(body)
		default:
			http.Redirect(w, r, "/json", http.StatusFound)
		}
	}))
	defer srv.Close()
	address := strings.TrimPrefix(srv.URL, "http://")
	s, e := Read(context.Background(), address)
	if e != nil || s.Name != "Shelf" || len(s.Effects) != 2 || len(s.Presets) != 2 || s.Presets[0].Name != "Party" {
		t.Fatal(s, e)
	}
	on, fx := true, 1
	if e = Send(context.Background(), address, Command{On: &on, Brightness: 10, Color: &[3]uint8{255, 0, 8}, Effect: &fx}); e != nil {
		t.Fatal(e)
	}
	if sent != `{"bri":10,"on":true,"seg":{"col":[[255,0,8]],"fx":1}}` {
		t.Fatal(sent)
	}
	if Send(context.Background(), address, Command{}) == nil || Send(context.Background(), address, Command{Preset: 999}) == nil {
		t.Fatal("bad command sent")
	}
	brand = "other"
	if _, e = Read(context.Background(), address); e == nil {
		t.Fatal("foreign device accepted")
	}
	if call(context.Background(), address, http.MethodGet, "/elsewhere", nil, nil) == nil {
		t.Fatal("redirect followed")
	}
}

func TestEventOrder(t *testing.T) {
	idle, playing := Situation{}, Situation{Playing: true}
	for _, c := range []struct {
		before, now Situation
		want        string
	}{
		{idle, playing, EventPlay},
		{playing, idle, EventStop},
		{playing, playing, ""},
		{playing, Situation{Standby: true}, EventStandby},
		{Situation{Standby: true}, Situation{Standby: true, Playing: true}, ""},
		{Situation{Standby: true}, idle, EventStop},
		{playing, Situation{Playing: true, Quiet: true}, EventQuiet},
		{Situation{Quiet: true}, Situation{Quiet: true, Playing: true}, ""},
		{Situation{Quiet: true}, playing, EventPlay},
		{playing, Situation{TimerEnded: true}, EventTimer},
		{Situation{TimerEnded: true}, Situation{TimerEnded: true}, ""},
		{Situation{TimerEnded: true, Playing: true}, Situation{TimerEnded: true}, ""},
	} {
		if got := Next(c.before, c.now); got != c.want {
			t.Fatal(c.before, c.now, got, c.want)
		}
	}
	if _, e := (Action{Type: "preset"}).Command(); e == nil {
		t.Fatal("preset without number")
	}
}
