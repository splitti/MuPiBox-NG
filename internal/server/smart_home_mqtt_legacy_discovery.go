package server

import (
	"encoding/json"
	"os"
	"strings"
)

// These topic and unique-ID shapes match Classic 5.1.6. Migration is
// separately opt-in, because another running Classic box with this ID
// must never share discovery identity or command topics.
func mqttLegacyDiscoveryTopic(c mqttSettings, component, key string) string {
	return c.discoveryRoot() + "/" + component + "/" + c.ClientID + "_" + key + "/config"
}
func mqttLegacyDevice(c mqttSettings) map[string]any {
	name := c.DeviceName
	if name == "" {
		name, _ = os.Hostname()
	}
	if name == "" {
		name = "MuPiBox NG"
	}
	return map[string]any{"identifiers": []string{c.ClientID + "_mupibox"}, "name": name, "manufacturer": "MuPiBox.de", "model": "MuPiBox NG"}
}
func mqttLegacyDiscoveryConfigs(c mqttSettings) map[string][]byte {
	result := map[string][]byte{}
	if !c.ClassicDiscovery || !c.Classic {
		return result
	}
	base := c.classicBase()
	add := func(component, key, title string, fields map[string]any) {
		fields["name"] = title
		fields["unique_id"] = c.ClientID + "_mupibox_" + key
		fields["device"] = mqttLegacyDevice(c)
		if key != "state" {
			fields["availability_topic"] = c.availabilityTopic()
		}
		raw, _ := json.Marshal(fields)
		result[mqttLegacyDiscoveryTopic(c, component, key)] = raw
	}
	add("binary_sensor", "state", "State", map[string]any{"state_topic": base + "/state", "payload_on": "online", "payload_off": "offline", "device_class": "connectivity", "expire_after": max(c.Interval, c.idleSeconds()) * 3})
	for _, s := range []struct{ key, name, unit, class string }{
		{"play_text", "Current playback", "", ""}, {"version", "Version", "", ""}, {"os", "Operating system", "", ""}, {"raspi", "Raspberry Pi", "", ""}, {"temperature", "CPU temperature", "°C", "temperature"}, {"hostname", "Hostname", "", ""}, {"ip", "IP-Address", "", ""}, {"admininterface", "Admininterface", "", ""}, {"architecture", "Architecture", "", ""}, {"mac", "MAC-Address", "", ""}, {"ssid", "WIFI SSID", "", ""}, {"signal_strength", "WIFI signal strength", "dBm", "signal_strength"}, {"signal_quality", "WIFI signal quality", "%", ""}, {"bat_type", "HAT battery type", "", ""}, {"bat_stat", "HAT battery status", "", ""}, {"bat_soc", "HAT battery level", "%", "battery"}, {"hat_temp", "HAT temperature", "°C", "temperature"}, {"battery_connected", "HAT Battery connected", "", ""}, {"ibus", "HAT Ibus (charger)", "mA", "current"}, {"ibat", "HAT Ibat (charge to battery)", "mA", "current"}, {"vbus", "HAT Vbus (charger)", "mV", "voltage"}, {"vbat", "HAT Vbat (battery)", "mV", "voltage"}, {"charger_status", "HAT charger status", "", ""},
	} {
		if !c.TLS && (s.key == "mac" || s.key == "ssid") {
			continue
		}
		f := map[string]any{"state_topic": base + "/" + s.key, "expire_after": max(c.Interval, c.idleSeconds()) * 3}
		if s.unit != "" {
			f["unit_of_measurement"] = s.unit
		}
		if s.class != "" {
			f["device_class"] = s.class
		}
		add("sensor", s.key, s.name, f)
	}
	// Classic's fan declaration had no valid command topic. Publish a
	// read-only percentage sensor, not an unsafe writable fan entity.
	add("sensor", "fan", "Fan speed", map[string]any{"state_topic": base + "/fan", "unit_of_measurement": "%", "expire_after": max(c.Interval, c.idleSeconds()) * 3})
	if c.Control {
		for _, key := range []string{"play", "pause"} {
			add("button", key, key, map[string]any{"command_topic": base + "/" + key + "/set", "payload_press": key, "retain": false})
		}
		add("number", "volume", "Volume", map[string]any{"state_topic": base + "/volume", "command_topic": base + "/volume/set", "min": 0, "max": 100, "step": 1, "unit_of_measurement": "%", "retain": false})
	} else {
		add("sensor", "volume", "Volume", map[string]any{"state_topic": base + "/volume", "unit_of_measurement": "%", "expire_after": max(c.Interval, c.idleSeconds()) * 3})
	}
	if c.Power {
		add("button", "power", "Shutdown", map[string]any{"command_topic": base + "/power/set", "payload_press": "shutdown", "retain": false})
		add("button", "reboot", "Reboot", map[string]any{"command_topic": base + "/reboot/set", "payload_press": "reboot", "retain": false})
	}
	if c.Screenshot {
		add("button", "take_screenshot", "Take screenshot", map[string]any{"command_topic": base + "/take_screenshot/set", "payload_press": "take_screenshot", "retain": false})
		add("image", "screenshot", "Screenshot", map[string]any{"image_topic": base + "/screenshot", "content_type": "image/png", "image_encoding": "b64"})
		// Classic used _state as the discovery object ID for its image.
		result[mqttLegacyDiscoveryTopic(c, "image", "state")] = result[mqttLegacyDiscoveryTopic(c, "image", "screenshot")]
		delete(result, mqttLegacyDiscoveryTopic(c, "image", "screenshot"))
	}
	// Retire known Classic retained configurations that are not safe in
	// the selected permission set. Empty retained payloads are tombstones.
	for _, k := range []struct{ component, key string }{
		{"fan", "fan"}, {"number", "volume"}, {"sensor", "volume"}, {"button", "play"}, {"button", "pause"}, {"button", "power"}, {"button", "reboot"}, {"button", "take_screenshot"}, {"image", "state"}, {"sensor", "mac"}, {"sensor", "ssid"},
	} {
		topic := mqttLegacyDiscoveryTopic(c, k.component, k.key)
		if _, ok := result[topic]; !ok {
			result[topic] = nil
		}
	}
	return result
}
func mqttLegacyProfileDiscovery(c mqttSettings, profiles parentProfileList) (string, []byte) {
	topic := mqttLegacyDiscoveryTopic(c, "select", "user")
	if !c.ClassicDiscovery || !c.Classic || !c.Parental || len(profiles.Profiles) == 0 {
		return topic, nil
	}
	// Do not publish ambiguous or reserved names as commands.
	options := []string{"box"}
	seen := map[string]bool{"box": true}
	ids := map[string]bool{}
	for _, p := range profiles.Profiles {
		ids[strings.ToLower(p.ID)] = true
	}
	for _, p := range profiles.Profiles {
		name := strings.TrimSpace(p.Name)
		key := strings.ToLower(name)
		if name == "" || seen[key] || (ids[key] && key != p.ID) {
			return topic, nil
		}
		seen[key] = true
		options = append(options, name)
	}
	f := map[string]any{"name": "User", "state_topic": c.classicBase() + "/user", "command_topic": c.classicBase() + "/user/set", "availability_topic": c.availabilityTopic(), "options": options, "unique_id": c.ClientID + "_mupibox_user", "device": mqttLegacyDevice(c), "retain": false}
	raw, _ := json.Marshal(f)
	return topic, raw
}
