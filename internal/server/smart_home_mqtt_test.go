package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSmartHomeMQTTValidation(t *testing.T) {
	p := "secret"
	base := mqttSettings{Enabled: true, Host: "broker.local", Port: 8883, TLS: true, Prefix: "mupibox/test", Interval: 10, Password: &p}
	if err := base.validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*mqttSettings)
	}{
		{"plaintext credentials", func(c *mqttSettings) { c.TLS = false }},
		{"plaintext control", func(c *mqttSettings) { c.Password = nil; c.TLS = false; c.Control = true }},
		{"wildcard", func(c *mqttSettings) { c.Prefix = "mupibox/#" }},
		{"URL as host", func(c *mqttSettings) { c.Host = "https://broker.local" }},
		{"zero port", func(c *mqttSettings) { c.Port = 0 }},
		{"busy polling", func(c *mqttSettings) { c.Interval = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.change(&c)
			if c.validate() == nil {
				t.Fatal("invalid settings accepted")
			}
		})
	}
}
func TestSmartHomeMQTTReadOnlyScopes(t *testing.T) {
	c := mqttSettings{}
	for _, s := range []string{"control", "power", "notify", "screenshot", "unknown"} {
		if c.allows(s) {
			t.Fatalf("scope %s allowed", s)
		}
	}
	if !c.allows("read") {
		t.Fatal("read denied")
	}
	a := &API{}
	for _, name := range []string{"power", "control", "speak", "screenshot", "select_output", "sleep_timer"} {
		status, _ := a.executeSmartHomeAction(context.Background(), name, nil, c.allows)
		if status != 403 {
			t.Fatalf("%s: %d", name, status)
		}
	}
	status, _ := a.executeSmartHomeAction(context.Background(), "unknown", nil, c.allows)
	if status != 422 {
		t.Fatal(status)
	}
}
func TestSmartHomeMQTTAdminAuthentication(t *testing.T) {
	a := &API{}
	mux := http.NewServeMux()
	a.registerSmartHomeMQTT(mux)
	for _, method := range []string{"GET", "PUT"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/admin/smart-home/mqtt", nil))
		if w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
}
