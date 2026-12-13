package server

import (
	"encoding/json"
	"os"
)

// Discovery is opt-in. The unique IDs are independent of hostname and topic prefix.
func mqttDiscoveryConfigs(id string, c mqttSettings) map[string][]byte {
	name, _ := os.Hostname()
	if c.DeviceName != "" {
		name = c.DeviceName
	}
	if name == "" {
		name = "MuPiBox NG"
	}
	device := map[string]any{"identifiers": []string{"mupibox_ng_mqtt_" + id}, "name": name + " (MQTT)", "manufacturer": "MuPiBox", "model": "MuPiBox NG"}
	result := make(map[string][]byte)
	add := func(component, key, title string, fields map[string]any) {
		fields["name"] = title
		fields["unique_id"] = "mupibox_ng_" + id + "_" + key
		fields["device"] = device
		fields["availability_topic"] = c.availabilityTopic()
		data, _ := json.Marshal(fields)
		result[c.discoveryRoot()+"/"+component+"/mupibox_"+id+"/"+key+"/config"] = data
	}
	sensor := func(key, title, expr, unit, class string) {
		fields := map[string]any{"state_topic": c.Prefix + "/state", "value_template": "{{ " + expr + " | default(none, true) if " + expr + " is not number else " + expr + " }}", "expire_after": max(c.Interval, c.idleSeconds()) * 3}
		// Preserve false/zero and render absent values as unknown.
		fields["value_template"] = "{{ " + expr + " if " + expr + " is defined and " + expr + " is not none else 'unknown' }}"
		if unit != "" {
			fields["unit_of_measurement"] = unit
		}
		if class != "" {
			fields["device_class"] = class
		}
		add("sensor", key, title, fields)
	}
	sensor("playback", "Playback", "value_json.playback.state", "", "")
	sensor("title", "Title", "value_json.playback.title", "", "")
	sensor("artist", "Artist", "value_json.playback.artist", "", "")
	sensor("battery", "Battery", "value_json.device.battery_percent", "%", "battery")
	sensor("wifi", "Wi-Fi signal", "value_json.device.wifi_signal_dbm", "dBm", "signal_strength")
	sensor("cpu", "CPU load", "value_json.metrics.cpu_percent", "%", "")
	sensor("temperature", "CPU temperature", "value_json.metrics.temperature_c", "°C", "temperature")
	sensor("ram", "RAM usage", "value_json.metrics.ram_percent", "%", "")
	sensor("disk", "Disk usage", "value_json.metrics.disk_percent", "%", "")
	sensor("sleep_timer", "Sleep timer", "value_json.sleep_timer.remaining_s", "s", "duration")
	if c.Parental {
		sensor("app_time", "Remaining app time", "value_json.parental_app_time.remaining_seconds_today", "s", "duration")
		sensor("listening_time", "Listening time remaining", "value_json.parental.remaining_seconds_today", "s", "duration")
		sensor("photo_time", "Photo time today", "value_json.parental.photos.used_seconds_today", "s", "duration")
		add("sensor", "photo_remaining", "Photo time remaining", map[string]any{"state_topic": c.Prefix + "/state", "value_template": "{{ value_json.parental.photos.remaining_seconds if value_json.parental.photos.limited else 'unknown' }}", "unit_of_measurement": "s", "device_class": "duration", "expire_after": max(c.Interval, c.idleSeconds()) * 3})
	}
	if c.Screenshot {
		add("image", "screenshot", "Screenshot", map[string]any{"image_topic": c.Prefix + "/image/screenshot", "content_type": "image/jpeg", "image_encoding": "b64"})
	}
	if c.Screenshot {
		add("button", "screen", "Screen capture", map[string]any{"command_topic": c.Prefix + "/command/screenshot", "payload_press": "{}", "retain": false})
	}
	if c.Power {
		add("binary_sensor", "finish_album", "Power off at queue end", map[string]any{"state_topic": c.Prefix + "/state", "value_template": "{{ 'ON' if value_json.finish_album_active else 'OFF' }}"})
		for _, action := range []string{"reboot", "poweroff"} {
			add("button", action, action, map[string]any{"command_topic": c.Prefix + "/command/power", "payload_press": `{"action":"` + action + `"}`, "retain": false})
		}
	}
	if c.Control {
		for _, key := range []string{"play", "pause", "stop", "next", "previous"} {
			add("button", key, key, map[string]any{"command_topic": c.Prefix + "/command/control", "payload_press": `{"command":"` + key + `"}`, "retain": false})
		}
		add("number", "volume", "Volume", map[string]any{"state_topic": c.Prefix + "/state", "value_template": "{{ value_json.playback.volume }}", "command_topic": c.Prefix + "/command/control", "command_template": `{"command":"set_volume","value":{{ value | int }}}`, "min": 0, "max": 100, "step": 1, "retain": false})
	} else {
		sensor("volume", "Volume", "value_json.playback.volume", "%", "")
	}
	return result
}

// Profile names are disclosed only to a broker explicitly granted parental access.
// The selector is refreshed when the profile list changes, not on every state tick.
func mqttProfileDiscovery(id string, c mqttSettings, profiles parentProfileList) (string, []byte) {
	topic := c.discoveryRoot() + "/select/mupibox_" + id + "/user/config"
	if !c.Parental || len(profiles.Profiles) == 0 {
		return topic, nil
	}
	name, _ := os.Hostname()
	if c.DeviceName != "" {
		name = c.DeviceName
	}
	if name == "" {
		name = "MuPiBox NG"
	}
	options := []string{"box"}
	for _, p := range profiles.Profiles {
		options = append(options, p.ID)
	}
	d := map[string]any{
		"name": "Active profile (ID)", "unique_id": "mupibox_ng_" + id + "_user",
		"device":             map[string]any{"identifiers": []string{"mupibox_ng_mqtt_" + id}, "name": name + " (MQTT)", "manufacturer": "MuPiBox", "model": "MuPiBox NG"},
		"availability_topic": c.availabilityTopic(), "options": options, "retain": false,
		"state_topic": c.Prefix + "/state", "value_template": "{{ value_json.parental.active_profile }}",
		"command_topic":    c.Prefix + "/command/profile_change",
		"command_template": `{"action":"select","id":{{ ("" if value == "box" else value) | tojson }}}`,
	}
	raw, _ := json.Marshal(d)
	return topic, raw
}
