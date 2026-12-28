package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestInputSettings(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	empty, err := s.LoadInputSettings()
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(empty); strings.Contains(string(raw), "null") {
		t.Fatalf("lists expected: %s", raw)
	}
	good := InputSettings{
		Keys:       []InputKey{{Name: " Red ", Pin: 5, Short: InputAction{Do: "volume_up", Step: 3}, Long: InputAction{Do: "play", TargetType: "spotify-album", Target: "abc"}, Repeat: true}},
		DoubleKeys: []InputDoubleKey{{PinA: 6, PinB: 13, ShortBoth: InputAction{Do: "poweroff"}, HoldMS: 500}},
		Dials:      []InputDial{{PinA: 20, PinB: 21, PinPress: 26, Right: InputAction{Do: "next"}, Press: InputAction{Do: "title_select"}}},
		Profiles:   []ProfileKey{{Profile: "p123456", Pin: 12, AskPIN: true}},
	}
	if err := s.SaveInputSettings(good); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadInputSettings()
	if err != nil {
		t.Fatal(err)
	}
	if k := got.Keys[0]; k.Name != "Red" || k.HoldMS != 1000 || k.Short.Step != 3 || k.Long.Target != "abc" || got.Dials[0].Left.Do != "none" || len(got.Pins()) != 7 {
		t.Fatalf("%+v", got)
	}
	for name, bad := range map[string]InputSettings{
		"pin twice":        {Keys: []InputKey{{Pin: 5}, {Pin: 5}}},
		"pin outside":      {Keys: []InputKey{{Pin: 40}}},
		"unknown action":   {Keys: []InputKey{{Pin: 5, Short: InputAction{Do: "reboot"}}}},
		"no medium":        {Keys: []InputKey{{Pin: 5, Short: InputAction{Do: "play", TargetType: "spotify-album"}}}},
		"reward":           {Keys: []InputKey{{Pin: 5, Short: InputAction{Do: "play", TargetType: "reward-daily-time", Target: "daily-time"}}}},
		"step":             {Keys: []InputKey{{Pin: 5, Short: InputAction{Do: "volume_up", Step: 50}}}},
		"hold":             {Keys: []InputKey{{Pin: 5, HoldMS: 10}}},
		"too many":         {Keys: make([]InputKey, 7)},
		"dial turn":        {Dials: []InputDial{{Right: InputAction{Do: "poweroff"}}}},
		"key title select": {Keys: []InputKey{{Pin: 5, Short: InputAction{Do: "title_select"}}}},
		"profile twice":    {Profiles: []ProfileKey{{Profile: "p123456", Pin: 5}, {Profile: "p123456", Pin: 6}}},
		"line in the name": {Keys: []InputKey{{Name: "a\nb"}}},
	} {
		if _, err := bad.Normalize(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// A release before 1.2.1 must still read the remote it knows.
func TestNewRemoteActionsStayApart(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SaveRemoteSettings(RemoteSettings{Address: "02:11:22:33:44:55", Keys: map[string]string{"163": "volume_up", "165": "restart"}}); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, remoteSettingKey).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var old struct {
		Keys map[string]string `json:"keys"`
	}
	if err := json.Unmarshal([]byte(raw), &old); err != nil || len(old.Keys) != 1 || old.Keys["163"] != "volume_up" {
		t.Fatalf("%s", raw)
	}
	got, err := s.LoadRemoteSettings()
	if err != nil || got.Keys["165"] != "restart" || got.Keys["163"] != "volume_up" || got.NewKeys != nil {
		t.Fatalf("%+v %v", got, err)
	}
}
