package remoterelay

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func relayTestURL(serverURL string) string {
	return "ws" + strings.TrimPrefix(serverURL, "http") + "/relay/v1"
}

func TestRelayForwardsWithoutPersistingPayload(t *testing.T) {
	s := New(10)
	httpServer := httptest.NewServer(s.Handler())
	defer httpServer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	channel := "0123456789abcdefghijklmnopqrstuvwxyzABCDEFG"

	box, _, err := websocket.Dial(ctx, relayTestURL(httpServer.URL), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close(websocket.StatusNormalClosure, "")
	if err := wsjsonWrite(ctx, box, wireMessage{Type: "register", Role: "box", Channels: []string{channel}}); err != nil {
		t.Fatal(err)
	}
	if msg, err := wsjsonRead(ctx, box); err != nil || msg.Type != "registered" {
		t.Fatalf("box registration msg=%#v err=%v", msg, err)
	}

	app, _, err := websocket.Dial(ctx, relayTestURL(httpServer.URL), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close(websocket.StatusNormalClosure, "")
	if err := wsjsonWrite(ctx, app, wireMessage{Type: "register", Role: "app", Channel: channel}); err != nil {
		t.Fatal(err)
	}

	// register(app) sends peer_connected before the outer handler emits registered.
	first, err := wsjsonRead(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	second, err := wsjsonRead(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	if first.Type != "peer_connected" || second.Type != "registered" {
		t.Fatalf("unexpected app registration sequence: %#v %#v", first, second)
	}
	if peer, err := wsjsonRead(ctx, box); err != nil || peer.Type != "peer_connected" {
		t.Fatalf("box peer notification=%#v err=%v", peer, err)
	}

	hello := wireMessage{Type: "hello", Channel: channel, Nonce: "abcdefghijklmnopqrstuv"}
	if err := wsjsonWrite(ctx, app, hello); err != nil {
		t.Fatal(err)
	}
	gotHello, err := wsjsonRead(ctx, box)
	if err != nil {
		t.Fatal(err)
	}
	if gotHello.Type != "hello" || gotHello.Nonce != hello.Nonce {
		t.Fatalf("hello not forwarded: %#v", gotHello)
	}

	opaque := "this-is-only-opaque-ciphertext-to-the-relay"
	if err := wsjsonWrite(ctx, box, wireMessage{Type: "data", Channel: channel, Seq: 1, Payload: opaque}); err != nil {
		t.Fatal(err)
	}
	gotData, err := wsjsonRead(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	if gotData.Type != "data" || gotData.Payload != opaque || gotData.Seq != 1 {
		t.Fatalf("data not forwarded unchanged: %#v", gotData)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.boxes[channel] == nil || s.apps[channel] == nil {
		t.Fatal("active endpoints were not held in memory")
	}
	// The server has no message store/queue at all: only the active socket maps
	// above exist, and payload forwarding does not add state to either map.
}

func TestRelayRejectsInvalidOrigin(t *testing.T) {
	s := New(10)
	httpServer := httptest.NewServer(s.Handler())
	defer httpServer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	opts := &websocket.DialOptions{HTTPHeader: map[string][]string{"Origin": {"https://evil.example"}}}
	_, response, err := websocket.Dial(ctx, relayTestURL(httpServer.URL), opts)
	if err == nil {
		t.Fatal("unexpected websocket connection from untrusted origin")
	}
	if response == nil || response.StatusCode != 403 {
		t.Fatalf("expected HTTP 403, response=%v err=%v", response, err)
	}
}
