package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"mupibox/internal/store"
)

func TestSmartHomeMQTTDiscovery(t *testing.T) {
	c := mqttSettings{Prefix: "mupibox/unit", Interval: 10, Control: true}
	configs := mqttDiscoveryConfigs("id", c)
	for _, topic := range []string{"homeassistant/sensor/mupibox_id/battery/config", "homeassistant/button/mupibox_id/pause/config", "homeassistant/number/mupibox_id/volume/config"} {
		var d map[string]any
		if json.Unmarshal(configs[topic], &d) != nil || d["availability_topic"] != "mupibox/unit/availability" {
			t.Fatalf("bad discovery %s: %s", topic, configs[topic])
		}
	}
	c.Control = false
	if _, ok := mqttDiscoveryConfigs("id", c)["homeassistant/button/mupibox_id/pause/config"]; ok {
		t.Fatal("read-only exposes control")
	}
}
func TestSmartHomeMQTTBrokerTLS(t *testing.T)                 { testSmartHomeMQTTBroker(t, false, false) }
func TestSmartHomeMQTTClassicBrokerTLS(t *testing.T)          { testSmartHomeMQTTBroker(t, true, false) }
func TestSmartHomeMQTTClassicMigrationBrokerTLS(t *testing.T) { testSmartHomeMQTTBroker(t, true, true) }
func testSmartHomeMQTTBroker(t *testing.T, classic, migration bool) {
	port, err := strconv.Atoi(os.Getenv("MUPIBOX_MQTT_TEST_PORT"))
	if err != nil {
		t.Skip("requires isolated TLS broker and trusted CA")
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, folder := localTestAPI(t)
	a.Store = db
	if err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folder}); err != nil {
		t.Fatal(err)
	}
	c := mqttSettings{Enabled: true, Host: "localhost", Port: port, TLS: true, Prefix: "mupibox/integrationtest", Interval: 5, Control: true, Discovery: true}
	if classic {
		c.Classic = true
		c.ClassicTopic = "MuPiBox/integration"
		c.ClientID = "classic-test"
		c.DiscoveryPrefix = "ha-integration"
		c.Prefix = "mupibox/classic-integration"
		c.IdleInterval = 15
		c.KeepAlive = 60
		c.Parental = true
		for _, u := range []parentProfileInput{{Action: "upsert", ID: "one", Name: "Kind 1"}, {Action: "upsert", ID: "two", Name: "Kind 2"}, {Action: "select", ID: "one"}} {
			if _, e := a.changeParentProfile(u); e != nil {
				t.Fatal(e)
			}
		}
	}
	if migration {
		c.ClassicDiscovery = true
		c.ClientID = "classic-migration-test"
		c.Prefix = "mupibox/classic-migration-test"
		c.DiscoveryPrefix = "ha-migration-test"
	}
	pauseTopic, pausePayload := c.Prefix+"/command/control", `{"command":"pause"}`
	powerTopic, powerPayload := c.Prefix+"/command/power", `{"action":"poweroff"}`
	if classic {
		pauseTopic, pausePayload = c.classicBase()+"/pause/set", "pause"
		powerTopic, powerPayload = c.classicBase()+"/power/set", "shutdown"
	}
	save := func(c mqttSettings) {
		raw, _ := json.Marshal(c)
		if err := db.SaveSmartHomeMQTT(string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	save(c)
	opts := mqtt.NewClientOptions().AddBroker("ssl://localhost:" + strconv.Itoa(port)).SetClientID("mupibox-test-observer-" + strconv.FormatBool(classic)).SetConnectTimeout(5 * time.Second).SetAutoReconnect(false)
	observer := mqtt.NewClient(opts)
	if !mqttWait(observer.Connect()) {
		t.Fatal("observer TLS connection failed")
	}
	defer observer.Disconnect(100)
	type msg struct{ topic, body string }
	received := make(chan msg, 128)
	topics := []string{c.Prefix + "/#", c.discoveryRoot() + "/#"}
	if classic {
		topics = append(topics, c.classicBase()+"/#")
	}
	for _, topic := range topics {
		if !mqttWait(observer.Subscribe(topic, 0, func(_ mqtt.Client, m mqtt.Message) {
			select {
			case received <- msg{m.Topic(), string(m.Payload())}:
			default:
			}
		})) {
			t.Fatal("subscribe")
		}
	}
	// Retained command already at the broker must not execute upon subscribe.
	if !mqttWait(observer.Publish(pauseTopic, 1, true, pausePayload)) {
		t.Fatal("publish")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); a.mqttSession(ctx, c) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("session did not stop")
		}
	}()
	wait := func(predicate func(msg) bool) {
		t.Helper()
		timer := time.NewTimer(15 * time.Second)
		defer timer.Stop()
		for {
			select {
			case m := <-received:
				if predicate(m) {
					return
				}
			case <-timer.C:
				t.Fatal("expected broker message not received")
			}
		}
	}
	wait(func(m msg) bool { return m.topic == c.availabilityTopic() && m.body == "online" })
	wait(func(m msg) bool {
		return (strings.HasSuffix(m.topic, "/volume/config") || migration && m.topic == mqttLegacyDiscoveryTopic(c, "number", "volume")) && m.body != ""
	})
	if a.Player.Status().State != "playing" {
		t.Fatal("retained pause executed")
	}
	if !mqttWait(observer.Publish(pauseTopic, 0, false, pausePayload)) {
		t.Fatal("publish command")
	}
	wait(func(m msg) bool {
		return m.topic == c.Prefix+"/result/control" && strings.Contains(m.body, `"status":200`)
	})
	if a.Player.Status().State != "paused" {
		t.Fatal("pause did not execute")
	}
	if !mqttWait(observer.Publish(powerTopic, 0, false, powerPayload)) {
		t.Fatal("publish forbidden command")
	}
	wait(func(m msg) bool {
		return m.topic == c.Prefix+"/result/power" && strings.Contains(m.body, `"status":403`)
	})
	if classic {
		if !mqttWait(observer.Publish(c.classicBase()+"/user/set", 0, false, "Kind 2")) {
			t.Fatal("publish user")
		}
		wait(func(m msg) bool {
			return m.topic == c.Prefix+"/result/profile_change" && strings.Contains(m.body, `"status":200`)
		})
		wait(func(m msg) bool { return m.topic == c.classicBase()+"/user" && m.body == "Kind 2" })
		if a.parentalRuntimeSnapshot().ActiveProfile != "two" {
			t.Fatal("wrong active profile")
		}
	}
	c.Enabled = false
	save(c)
	wait(func(m msg) bool { return m.topic == c.availabilityTopic() && m.body == "offline" })
	if !mqttWait(observer.Publish(pauseTopic, 1, true, "")) {
		t.Fatal("clear retained test command")
	}
}
func TestSmartHomeTelegramSecurity(t *testing.T) {
	token := "123456789:abcdefghijklmnopqrstuvwxyzABCDE"
	c := telegramSettings{Enabled: true, Token: &token, Chats: []string{"12345"}, Control: true}
	if e := c.validate(); e != nil {
		t.Fatal(e)
	}
	if !c.chatAllowed(12345, "private", 12345) || c.chatAllowed(12345, "group", 12345) || c.chatAllowed(12345, "private", 999) || c.chatAllowed(999, "private", 999) {
		t.Fatal("chat authorization failure")
	}
	if c.allows("power") || c.allows("parental_control") || !c.allows("control") {
		t.Fatal("permission failure")
	}
	a := &API{}
	if got := a.telegramCommand(context.Background(), c, "/shutdown"); got != "Permission denied." {
		t.Fatal(got)
	}
	if name, _ := telegramAction("/vol 101"); name != "" {
		t.Fatal("invalid volume")
	}
	if name, _ := telegramAction("/sleep -1"); name != "" {
		t.Fatal("invalid timer")
	}
	mux := http.NewServeMux()
	a.registerSmartHomeTelegram(mux)
	for _, method := range []string{"GET", "PUT"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/admin/smart-home/telegram", nil))
		if w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
}
