package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type mqttSettings struct {
	ClassicDiscovery bool    `json:"classic_discovery"`
	Classic          bool    `json:"classic"`
	ClassicTopic     string  `json:"classic_topic"`
	ClientID         string  `json:"client_id"`
	DeviceName       string  `json:"device_name"`
	DiscoveryPrefix  string  `json:"discovery_prefix"`
	IdleInterval     int     `json:"idle_interval"`
	KeepAlive        int     `json:"keep_alive"`
	Screenshot       bool    `json:"screenshot"`
	Enabled          bool    `json:"enabled"`
	Host             string  `json:"host"`
	Port             int     `json:"port"`
	TLS              bool    `json:"tls"`
	Username         string  `json:"username"`
	Password         *string `json:"password,omitempty"`
	Prefix           string  `json:"prefix"`
	Interval         int     `json:"interval"`
	Discovery        bool    `json:"discovery"`
	Parental         bool    `json:"parental"`
	Control          bool    `json:"control"`
	Power            bool    `json:"power"`
	Notify           bool    `json:"notify"`
}
type mqttRuntime struct {
	mu    sync.Mutex
	phase string
	once  sync.Once
}

func (a *API) mqttPhase(phase string) {
	a.smartMQTT.mu.Lock()
	a.smartMQTT.phase = phase
	a.smartMQTT.mu.Unlock()
}
func (a *API) mqttConfig() (mqttSettings, error) {
	c := mqttSettings{Port: 8883, TLS: true, Interval: 10}
	if a.Store == nil {
		return c, errors.New("store unavailable")
	}
	raw, ok, err := a.Store.LoadSmartHomeMQTT()
	if err != nil {
		return c, err
	}
	if ok {
		if err = json.Unmarshal([]byte(raw), &c); err != nil {
			return c, err
		}
	}
	if c.Prefix == "" {
		id, e := a.Store.GetOrCreateBoxID()
		if e != nil {
			return c, e
		}
		c.Prefix = "mupibox/" + id
	}
	return c, nil
}
func (c mqttSettings) validate() error {
	if len(c.Host) > 253 || strings.ContainsAny(c.Host, " /\\@?#\r\n\t") || (strings.Contains(c.Host, ":") && net.ParseIP(c.Host) == nil) || (c.Enabled && c.Host == "") {
		return errors.New("invalid broker hostname")
	}
	if c.Port < 1 || c.Port > 65535 || c.Interval < 5 || c.Interval > 90 || (c.IdleInterval != 0 && (c.IdleInterval < 5 || c.IdleInterval > 90)) || (c.KeepAlive != 0 && (c.KeepAlive < 10 || c.KeepAlive > 180)) {
		return errors.New("invalid port or interval")
	}
	if c.Prefix == "" || len(c.Prefix) > 200 || strings.HasPrefix(c.Prefix, "/") || strings.HasSuffix(c.Prefix, "/") || strings.Contains(c.Prefix, "//") || strings.ContainsAny(c.Prefix, "+#\x00 \r\n\t") || strings.HasPrefix(c.Prefix, "$") {
		return errors.New("invalid topic prefix")
	}
	if len(c.DeviceName) > 100 || strings.ContainsAny(c.DeviceName, "\x00\r\n") {
		return errors.New("invalid device name")
	}
	if c.ClientID != "" && !mqttValidSegment(c.ClientID) {
		return errors.New("invalid client ID")
	}
	if c.DiscoveryPrefix != "" && !mqttValidTopic(c.DiscoveryPrefix) {
		return errors.New("invalid discovery prefix")
	}
	if c.ClassicDiscovery && (!c.Classic || !c.Discovery) {
		return errors.New("Classic discovery migration requires Classic mode and discovery")
	}
	if c.Classic && (!mqttValidTopic(c.ClassicTopic) || !mqttValidSegment(c.ClientID) || len(c.classicBase()) > 240 || mqttTopicOverlap(c.classicBase(), c.Prefix)) {
		return errors.New("Classic mode requires a distinct valid topic and client ID")
	}
	if c.Discovery && (mqttTopicOverlap(c.discoveryRoot(), c.Prefix) || (c.Classic && mqttTopicOverlap(c.discoveryRoot(), c.classicBase()))) {
		return errors.New("Discovery and state topics must not overlap")
	}
	if len(c.Username) > 256 || (c.Password != nil && len(*c.Password) > 512) {
		return errors.New("credentials too long")
	}
	if c.Enabled && !c.TLS && (c.Username != "" || (c.Password != nil && *c.Password != "")) {
		return errors.New("TLS is required for MQTT credentials")
	}
	if c.Enabled && !c.TLS && (c.Control || c.Power || c.Notify || c.Parental || c.Screenshot) {
		return errors.New("TLS is required for command permissions")
	}
	return nil
}
func (c mqttSettings) allows(scope string) bool {
	switch scope {
	case "read":
		return true
	case "control":
		return c.Control
	case "power":
		return c.Power
	case "notify":
		return c.Notify
	case "screenshot":
		return c.Screenshot
	case "parental_control", "parental_settings":
		return c.Parental
	}
	return false
}
func (a *API) registerSmartHomeMQTT(mux *http.ServeMux) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		c, err := a.mqttConfig()
		if err != nil {
			haV1Error(w, 503, "unavailable", "MQTT configuration unavailable")
			return
		}
		if r.Method == "PUT" {
			var next mqttSettings
			if !haV1Parse(w, r, &next) {
				return
			}
			if next.Password == nil {
				next.Password = c.Password
			}
			if err = next.validate(); err != nil {
				haV1Error(w, 400, "invalid_config", err.Error())
				return
			}
			data, _ := json.Marshal(next)
			if err = a.Store.SaveSmartHomeMQTT(string(data)); err != nil {
				haV1Error(w, 500, "save_failed", "MQTT configuration could not be saved")
				return
			}
			if !mqttSame(c, next) {
				a.mqttPhase("connecting")
			}
			c = next
		} else if r.Method != "GET" {
			w.Header().Set("Allow", "GET, PUT")
			w.WriteHeader(405)
			return
		}
		hasPassword := c.Password != nil && *c.Password != ""
		c.Password = nil
		a.smartMQTT.mu.Lock()
		phase := a.smartMQTT.phase
		a.smartMQTT.mu.Unlock()
		if !c.Enabled {
			phase = "disabled"
		} else if phase == "" {
			phase = "connecting"
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"settings": c, "password_set": hasPassword, "status": phase})
	}
	mux.HandleFunc("GET /api/admin/smart-home/mqtt", handler)
	mux.HandleFunc("PUT /api/admin/smart-home/mqtt", handler)
}

type mqttCommand struct {
	name    string
	data    []byte
	classic bool
}

func mqttSame(a, b mqttSettings) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
func mqttWait(t mqtt.Token) bool { return t.WaitTimeout(5*time.Second) && t.Error() == nil }
func (a *API) StartSmartHomeMQTT() {
	a.smartMQTT.once.Do(func() {
		a.runBackground(func(ctx context.Context) {
			for ctx.Err() == nil {
				c, err := a.mqttConfig()
				if err != nil {
					a.mqttPhase("configuration_error")
				} else if !c.Enabled {
					a.mqttPhase("disabled")
				} else if c.validate() != nil {
					a.mqttPhase("configuration_error")
				} else {
					a.mqttSession(ctx, c)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(5 * time.Second):
				}
			}
		})
	})
}
func (a *API) mqttSession(ctx context.Context, c mqttSettings) {
	a.mqttPhase("connecting")
	id, err := a.Store.GetOrCreateBoxID()
	if err != nil {
		a.mqttPhase("configuration_error")
		return
	}
	scheme := "tcp"
	if c.TLS {
		scheme = "ssl"
	}
	clientID := "mupibox-" + id
	if c.ClientID != "" {
		clientID = c.ClientID
	}
	opts := mqtt.NewClientOptions().AddBroker(scheme+"://"+net.JoinHostPort(c.Host, strconv.Itoa(c.Port))).SetClientID(clientID).SetCleanSession(true).SetAutoReconnect(false).SetConnectTimeout(5*time.Second).SetWriteTimeout(5*time.Second).SetKeepAlive(time.Duration(c.keepAliveSeconds())*time.Second).SetPingTimeout(5*time.Second).SetProtocolVersion(4).SetUsername(c.Username).SetWill(c.availabilityTopic(), "offline", 1, true)
	if c.TLS {
		opts.SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: c.Host})
	}
	if c.Password != nil {
		opts.SetPassword(*c.Password)
	}
	client := mqtt.NewClient(opts)
	defer client.Disconnect(250)
	if !mqttWait(client.Connect()) {
		a.mqttPhase("connection_error")
		return
	}
	discovery := mqttDiscoveryConfigs(id, c)
	if c.ClassicDiscovery {
		discovery = mqttLegacyDiscoveryConfigs(c)
	}
	profileConfig := func(profiles parentProfileList) (string, []byte) {
		if c.ClassicDiscovery {
			return mqttLegacyProfileDiscovery(c, profiles)
		}
		return mqttProfileDiscovery(id, c, profiles)
	}
	profileTopic, _ := profileConfig(parentProfileList{})
	var profileDiscovery []byte
	profileInitialized := false
	defer func() {
		if client.IsConnectionOpen() {
			if current, err := a.mqttConfig(); ctx.Err() == nil && err == nil && !mqttSame(c, current) && c.Discovery {
				mqttWait(client.Publish(profileTopic, 1, true, ""))
				for topic := range discovery {
					mqttWait(client.Publish(topic, 1, true, ""))
				}
			}
			mqttWait(client.Publish(c.availabilityTopic(), 1, true, "offline"))
		}
		a.mqttPhase("disconnected")
	}()
	queue := make(chan mqttCommand, 8)
	if c.Control || c.Power || c.Notify || c.Parental || c.Screenshot {
		if !mqttWait(client.Subscribe(c.Prefix+"/command/+", 0, func(_ mqtt.Client, m mqtt.Message) {
			if m.Retained() || m.Duplicate() || len(m.Payload()) > 4096 {
				return
			}
			name := strings.TrimPrefix(m.Topic(), c.Prefix+"/command/")
			if action, ok := a.smartHomeActionFor(name); name == m.Topic() || !ok || action.handler == nil || action.scope == "read" {
				return
			}
			select {
			case queue <- mqttCommand{name: name, data: append([]byte(nil), m.Payload()...)}:
			default:
			}
		})) {
			return
		}
	}
	if c.Classic && (c.Control || c.Power || c.Screenshot || c.Parental) {
		if !mqttWait(client.Subscribe(c.classicBase()+"/+/set", 0, func(_ mqtt.Client, m mqtt.Message) {
			if m.Retained() || m.Duplicate() || len(m.Payload()) > 160 {
				return
			}
			name, data := mqttClassicCommand(strings.TrimPrefix(m.Topic(), c.classicBase()+"/"), string(m.Payload()))
			if name == "" {
				return
			}
			select {
			case queue <- mqttCommand{name: name, data: data, classic: true}:
			default:
			}
		})) {
			return
		}
	}
	publishState := func() bool {
		status, raw := a.executeSmartHomeAction(ctx, "state", nil, c.allows)
		if status != 200 {
			return false
		}
		var snapshot map[string]any
		if json.Unmarshal(raw, &snapshot) != nil {
			return false
		}
		// Do not transmit signed media URLs, paths, or detailed parental settings.
		if playback, ok := snapshot["playback"].(map[string]any); ok {
			delete(playback, "cover_url")
			delete(playback, "media_id")
		}
		delete(snapshot, "parental_app_time_settings")
		delete(snapshot, "maintenance")
		if !c.Parental {
			if c.Discovery && !profileInitialized {
				if !mqttWait(client.Publish(profileTopic, 1, true, "")) {
					return false
				}
				profileInitialized = true
			}
			delete(snapshot, "parental_app_time")
		} else {
			p := a.parentalStatusAt(time.Now())
			r := a.parentalRuntimeSnapshot()
			active := r.ActiveProfile
			if active == "" {
				active = "box"
			}
			if c.Discovery {
				_, next := profileConfig(profileList(r))
				if !profileInitialized || !bytes.Equal(next, profileDiscovery) {
					if !mqttWait(client.Publish(profileTopic, 1, true, next)) {
						return false
					}
					profileDiscovery = next
					profileInitialized = true
				}
			}
			snapshot["parental"] = map[string]any{"active_profile": active, "photos": p.Photos, "locked": p.Locked, "listening_seconds_today": p.ListeningSecondsToday, "remaining_seconds_today": p.RemainingSecondsToday, "game_seconds_today": p.GameSecondsToday, "game_remaining_seconds_today": p.GameRemainingSeconds}
		}
		if c.Classic {
			if c.Parental {
				profile, _ := a.parentalRuntimeSnapshot().CurrentProfile()
				name := profile.Name
				if name == "" && c.ClassicDiscovery {
					name = "box"
				}
				if !mqttWait(client.Publish(c.classicBase()+"/user", 0, false, name)) {
					return false
				}
			}
			if !mqttWait(client.Publish(c.availabilityTopic(), 0, false, "online")) {
				return false
			}
			for key, value := range a.mqttClassicValues(ctx, snapshot, c.TLS) {
				if !mqttWait(client.Publish(c.classicBase()+"/"+key, 0, false, value)) {
					return false
				}
			}
		}
		data, err := json.Marshal(snapshot)
		return err == nil && mqttWait(client.Publish(c.Prefix+"/state", 0, false, data))
	}
	if !publishState() || !mqttWait(client.Publish(c.availabilityTopic(), 1, true, "online")) {
		return
	}
	if c.Discovery {
		for topic, data := range discovery {
			if !mqttWait(client.Publish(topic, 1, true, data)) {
				return
			}
		}
	}
	a.mqttPhase("connected")
	interval := func() time.Duration {
		if a.parentalPlaybackActive() {
			return time.Duration(c.Interval) * time.Second
		}
		return time.Duration(c.idleSeconds()) * time.Second
	}
	state := time.NewTimer(interval())
	defer state.Stop()
	config := time.NewTicker(2 * time.Second)
	defer config.Stop()
	valid := func() bool {
		current, err := a.mqttConfig()
		return err == nil && mqttSame(c, current) && ctx.Err() == nil && client.IsConnectionOpen()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-config.C:
			if !valid() {
				return
			}
		case <-state.C:
			if !valid() || !publishState() {
				return
			}
			state.Reset(interval())
		case command := <-queue:
			if !valid() {
				return
			}
			callCtx, cancel := context.WithTimeout(ctx, 50*time.Second)
			if command.classic && command.name == "control" {
				command.data = a.mqttClassicVolumePayload(command.data)
			}
			status, data := a.executeSmartHomeAction(callCtx, command.name, command.data, func(scope string) bool { return scope != "read" && c.allows(scope) })
			cancel()
			response := map[string]any{"status": status}
			if command.name == "screenshot" && status == 200 {
				response["mime_type"] = "image/jpeg"
				response["data_base64"] = base64.StdEncoding.EncodeToString(data)
				if !mqttWait(client.Publish(c.Prefix+"/image/screenshot", 0, false, response["data_base64"])) {
					return
				}
				if c.Classic {
					if png, err := mqttClassicPNG(data); err == nil {
						if !mqttWait(client.Publish(c.classicBase()+"/screenshot", 0, false, base64.StdEncoding.EncodeToString(png))) {
							return
						}
					}
				}
			} else if json.Valid(data) {
				response["data"] = json.RawMessage(data)
			}
			encoded, _ := json.Marshal(response)
			if !mqttWait(client.Publish(c.Prefix+"/result/"+command.name, 0, false, encoded)) || !publishState() {
				return
			}
		}
	}
}
