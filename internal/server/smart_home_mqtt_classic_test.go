package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestSmartHomeClassicTopics(t *testing.T) {
	c := mqttSettings{Classic: true, ClassicTopic: "MuPiBox/Boxname", ClientID: "MuPiBox", Prefix: "mupibox/ng", Interval: 5, IdleInterval: 60, KeepAlive: 90, DiscoveryPrefix: "ha-custom", DeviceName: "Boxname", Port: 8883, TLS: true, Control: true}
	if e := c.validate(); e != nil {
		t.Fatal(e)
	}
	if c.classicBase() != "MuPiBox/Boxname/MuPiBox/MuPiBox" || c.availabilityTopic() != c.classicBase()+"/state" || c.idleSeconds() != 60 || c.keepAliveSeconds() != 90 {
		t.Fatal(c)
	}
	d := mqttDiscoveryConfigs("id", c)
	raw := d["ha-custom/sensor/mupibox_id/battery/config"]
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc["availability_topic"] != c.availabilityTopic() || doc["expire_after"] != float64(180) {
		t.Fatal(string(raw))
	}
	for _, change := range []func(*mqttSettings){
		func(c *mqttSettings) { c.ClientID = "a/b" },
		func(c *mqttSettings) { c.ClassicTopic = "foo/#" },
		func(c *mqttSettings) { c.DiscoveryPrefix = "foo/+" },
		func(c *mqttSettings) { c.IdleInterval = 91 },
		func(c *mqttSettings) { c.KeepAlive = 181 },
		func(c *mqttSettings) { c.Prefix = c.classicBase() },
	} {
		bad := c
		change(&bad)
		if bad.validate() == nil {
			t.Fatalf("invalid config accepted: %#v", bad)
		}
	}
}
func TestSmartHomeClassicCommandValidation(t *testing.T) {
	for _, tc := range []struct{ topic, payload, want string }{
		{"play/set", "play", "control"}, {"pause/set", "pause", "control"}, {"volume/set", "30", "control"}, {"power/set", "shutdown", "power"}, {"reboot/set", "reboot", "power"}, {"take_screenshot/set", "take_screenshot", "screenshot"},
		{"volume/set", "NaN", ""}, {"volume/set", "Inf", ""}, {"volume/set", "100; reboot", ""}, {"volume/set", "-1", ""}, {"volume/set", "101", ""}, {"play/set", "pause", ""}, {"power/set", "reboot", ""}, {"user/set", "root", "profile_change"}, {"command/foo/set", "play", ""},
	} {
		name, data := mqttClassicCommand(tc.topic, tc.payload)
		if name != tc.want {
			t.Fatal(tc, name)
		}
		if name == "power" {
			status, _ := (&API{}).executeSmartHomeAction(context.Background(), name, data, mqttSettings{Control: true}.allows)
			if status != 403 {
				t.Fatal("power scope bypass")
			}
		}
	}
	a, folder := localTestAPI(t)
	if e := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folder}); e != nil {
		t.Fatal(e)
	}
	_, raw := mqttClassicCommand("volume/set", "30")
	status, _ := a.executeSmartHomeAction(context.Background(), "control", a.mqttClassicVolumePayload(raw), mqttSettings{Control: true}.allows)
	if status != 200 || a.Player.Status().Volume != min(30, a.Player.Status().MaxVolume) {
		t.Fatal("wrong Classic volume", status, a.Player.Status().Volume)
	}
}
func TestSmartHomeAlbumStopCancel(t *testing.T) {
	a := &API{}
	a.smartAlbumStop.armed = true
	status, _ := a.executeSmartHomeAction(context.Background(), "finish_album", []byte(`{"enabled":false}`), mqttSettings{Power: true}.allows)
	if status != 200 || a.smartAlbumStopActive() {
		t.Fatal("cancel failed", status)
	}
	status, _ = a.executeSmartHomeAction(context.Background(), "finish_album", []byte(`{"enabled":true}`), mqttSettings{Power: true}.allows)
	if status != 503 || a.smartAlbumStopActive() {
		t.Fatal("armed without player or power agent")
	}
	if !strings.Contains(smartCommandHelp(mqttSettings{Power: true}.allows, true), "/finishalbum") {
		t.Fatal("missing help")
	}
	a.checkSmartAlbumStop(context.Background())
}

func TestClassicDiscoveryMigrationIdentitiesAndScopes(t *testing.T) {
	c := mqttSettings{Classic: true, ClassicDiscovery: true, Discovery: true, ClassicTopic: "MuPiBox/Boxname", ClientID: "oldbox", Prefix: "mupibox/ng", Port: 8883, TLS: true, Interval: 10, Control: true, Screenshot: true, Parental: true}
	if e := c.validate(); e != nil {
		t.Fatal(e)
	}
	configs := mqttLegacyDiscoveryConfigs(c)
	for _, tc := range []struct{ component, key, unique string }{
		{"sensor", "temperature", "temperature"}, {"binary_sensor", "state", "state"}, {"number", "volume", "volume"}, {"button", "play", "play"}, {"image", "state", "screenshot"}, {"sensor", "battery_connected", "battery_connected"},
	} {
		topic := "homeassistant/" + tc.component + "/oldbox_" + tc.key + "/config"
		var d map[string]any
		if e := json.Unmarshal(configs[topic], &d); e != nil {
			t.Fatal(topic, e)
		}
		if d["unique_id"] != "oldbox_mupibox_"+tc.unique {
			t.Fatal(d)
		}
		dev := d["device"].(map[string]any)
		if dev["identifiers"].([]any)[0] != "oldbox_mupibox" {
			t.Fatal(dev)
		}
		if tc.key != "state" && d["availability_topic"] != c.availabilityTopic() {
			t.Fatal(d)
		}
		if tc.component == "image" && d["image_topic"] != c.classicBase()+"/screenshot" {
			t.Fatal(d)
		}
	}
	for _, key := range []string{"power", "reboot"} {
		if len(configs[mqttLegacyDiscoveryTopic(c, "button", key)]) != 0 {
			t.Fatal("ungranted power", key)
		}
	}
	topic, raw := mqttLegacyProfileDiscovery(c, parentProfileList{Profiles: []parentProfileView{{ID: "one", Name: "Kind 1"}, {ID: "two", Name: "Kind 2"}}})
	var d map[string]any
	if json.Unmarshal(raw, &d) != nil || topic != "homeassistant/select/oldbox_user/config" || d["unique_id"] != "oldbox_mupibox_user" {
		t.Fatal(topic, string(raw))
	}
	_, raw = mqttLegacyProfileDiscovery(c, parentProfileList{Profiles: []parentProfileView{{ID: "one", Name: "two"}, {ID: "two", Name: "Kind 2"}}})
	if len(raw) != 0 {
		t.Fatal("ambiguous profile name")
	}
	c.Parental = false
	c.Control = false
	c.Screenshot = false
	configs = mqttLegacyDiscoveryConfigs(c)
	for _, x := range []struct{ component, key string }{{"button", "play"}, {"button", "take_screenshot"}, {"number", "volume"}, {"image", "state"}, {"fan", "fan"}} {
		if len(configs[mqttLegacyDiscoveryTopic(c, x.component, x.key)]) != 0 {
			t.Fatal("old unsafe config", x)
		}
	}
	if _, raw = mqttLegacyProfileDiscovery(c, parentProfileList{Profiles: []parentProfileView{{ID: "one", Name: "Kind 1"}}}); len(raw) != 0 {
		t.Fatal("parental data leaked")
	}
	c.Classic = false
	if c.validate() == nil {
		t.Fatal("migration without classic accepted")
	}
	c.Classic = true
	c.Prefix = c.classicBase() + "/child"
	if c.validate() == nil {
		t.Fatal("overlapping prefixes accepted")
	}
}
