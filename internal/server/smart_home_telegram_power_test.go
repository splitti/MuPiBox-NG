package server

import (
	"context"
	"encoding/json"
	"io"
	"mupibox/internal/store"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSmartHomeTelegramPowerEventDelivery(t *testing.T) {
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	a := &API{Store: db}
	token := "123456789:abcdefghijklmnopqrstuvwxyzABCDE"
	c := telegramSettings{Enabled: true, SystemAlerts: true, Token: &token, Chats: []string{"12345", "23456"}}
	raw, _ := json.Marshal(c)
	if e = db.SaveSmartHomeTelegram(string(raw)); e != nil {
		t.Fatal(e)
	}
	ev := telegramPowerEvent{At: time.Now(), Action: "poweroff", Reason: "battery", Config: telegramPowerConfigKey(c), Pending: c.Chats}
	save := func(ev telegramPowerEvent) {
		t.Helper()
		raw, _ := json.Marshal(ev)
		if e := db.SaveTelegramPowerEvent(string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	save(ev)
	old := telegramClient
	defer func() { telegramClient = old }()
	calls := map[string]int{}
	failed := true
	telegramClient = &http.Client{Transport: telegramTestTransport(func(r *http.Request) (*http.Response, error) {
		var in struct {
			ChatID int64  `json:"chat_id"`
			Text   string `json:"text"`
		}
		if e := json.NewDecoder(r.Body).Decode(&in); e != nil {
			t.Fatal(e)
		}
		if !strings.Contains(in.Text, "critical battery") || !strings.Contains(in.Text, "scheduled") {
			t.Fatal(in.Text)
		}
		key := "first"
		if in.ChatID == 23456 {
			key = "second"
		} else if in.ChatID != 12345 {
			t.Fatal("unapproved chat")
		}
		calls[key]++
		body := "{\"ok\":true,\"result\":true}"
		status := 200
		if key == "second" && failed {
			status = 503
			body = "{}"
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	a.deliverTelegramPowerEvent(context.Background(), c)
	rawText, _, _ := db.LoadTelegramPowerEvent()
	var pending telegramPowerEvent
	if json.Unmarshal([]byte(rawText), &pending) != nil || len(pending.Pending) != 1 || pending.Pending[0] != "23456" {
		t.Fatal(rawText)
	}
	failed = false
	// A new API instance models the next boot. It only retries undelivered recipients.
	(&API{Store: db}).deliverTelegramPowerEvent(context.Background(), c)
	rawText, _, _ = db.LoadTelegramPowerEvent()
	if rawText != "{}" || calls["first"] != 1 || calls["second"] != 2 {
		t.Fatal(rawText, calls)
	}
	// A changed chat list must not receive the previous event.
	save(ev)
	changed := c
	changed.Chats = []string{"12345"}
	raw, _ = json.Marshal(changed)
	if e = db.SaveSmartHomeTelegram(string(raw)); e != nil {
		t.Fatal(e)
	}
	a.deliverTelegramPowerEvent(context.Background(), changed)
	rawText, _, _ = db.LoadTelegramPowerEvent()
	if rawText != "{}" || calls["first"] != 1 {
		t.Fatal(rawText, calls)
	}
}
