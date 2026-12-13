package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mupibox/internal/store"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type telegramTestTransport func(*http.Request) (*http.Response, error)

func (f telegramTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestSmartHomeTelegramPollingIntegration(t *testing.T) {
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	a, folder := localTestAPI(t)
	a.Store = db
	if e = a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folder}); e != nil {
		t.Fatal(e)
	}
	generated, e := randomAppToken()
	if e != nil {
		t.Fatal(e)
	}
	token := "123456789:" + generated
	c := telegramSettings{Enabled: true, Token: &token, Chats: []string{"12345"}, Control: true}
	raw, _ := json.Marshal(c)
	if e = db.SaveSmartHomeTelegram(string(raw)); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var mu sync.Mutex
	polls := 0
	sent := []string{}
	menus := 0
	old := telegramClient
	defer func() { telegramClient = old }()
	telegramClient = &http.Client{Transport: telegramTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.telegram.org" || r.URL.Scheme != "https" {
			return nil, fmt.Errorf("unexpected host")
		}
		var body map[string]any
		if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
			return nil, e
		}
		mu.Lock()
		defer mu.Unlock()
		result := any(true)
		switch {
		case strings.HasSuffix(r.URL.Path, "/setMyCommands"):
			menus++
			list, _ := json.Marshal(body)
			if strings.Contains(string(list), "shutdown") || !strings.Contains(string(list), "pause") {
				t.Error("menu scope mismatch")
			}
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			polls++
			result = []any{}
			if polls == 2 {
				now := time.Now().Unix()
				msg := func(id, chat, date int64, kind, text string) any {
					return map[string]any{"update_id": id, "message": map[string]any{"date": date, "text": text, "chat": map[string]any{"id": chat, "type": kind}, "from": map[string]any{"id": chat}}}
				}
				result = []any{msg(1, 12345, now, "private", "/help"), msg(2, 999, now, "private", "/play"), msg(3, 12345, now, "group", "/play"), msg(4, 12345, now, "private", "/pause"), msg(5, 12345, now-90, "private", "/play"), msg(6, 12345, now, "private", "/shutdown")}
			} else if polls > 2 {
				cancel()
				return nil, context.Canceled
			}
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			if body["chat_id"] != float64(12345) {
				t.Error("wrong recipient")
			}
			message, _ := body["text"].(string)
			sent = append(sent, message)
		default:
			return nil, fmt.Errorf("unexpected method")
		}
		response, _ := json.Marshal(map[string]any{"ok": true, "result": result})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(response))), Header: make(http.Header)}, nil
	})}
	a.telegramSession(ctx, c)
	if menus != 1 || len(sent) != 3 || !strings.Contains(sent[0], "/pause") || strings.Contains(sent[0], "/shutdown") || sent[1] != "OK" || sent[2] != "Permission denied." {
		t.Fatal(menus, sent)
	}
	if a.Player.Status().State != "paused" {
		t.Fatal("command or stale-message handling failed")
	}
}
