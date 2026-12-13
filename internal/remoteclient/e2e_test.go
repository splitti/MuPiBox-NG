package remoteclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"mupibox/internal/remotecrypto"
	"mupibox/internal/remoterelay"
	"mupibox/internal/store"
)

type e2eWire struct {
	Type     string   `json:"type"`
	Role     string   `json:"role,omitempty"`
	Channel  string   `json:"channel,omitempty"`
	Channels []string `json:"channels,omitempty"`
	Nonce    string   `json:"nonce,omitempty"`
	Seq      uint64   `json:"seq,omitempty"`
	Payload  string   `json:"payload,omitempty"`
}

func writeE2EWire(ctx context.Context, ws *websocket.Conn, msg e2eWire) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return ws.Write(ctx, websocket.MessageText, data)
}

func readE2EWire(ctx context.Context, ws *websocket.Conn) (e2eWire, error) {
	_, data, err := ws.Read(ctx)
	if err != nil {
		return e2eWire{}, err
	}
	var msg e2eWire
	err = json.Unmarshal(data, &msg)
	return msg, err
}

func TestEndToEndEncryptedRemoteRequest(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language:      "de",
		AdminLanguage: "en",
		Audio:         store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display:       store.DisplaySettings{Brightness: 80},
		Theme:         "modern-dark",
	})
	settings.RemoteAccess.Enabled = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}

	channel, err := remotecrypto.RandomToken(remotecrypto.SecretBytes)
	if err != nil {
		t.Fatal(err)
	}
	secretEncoded, err := remotecrypto.RandomToken(remotecrypto.SecretBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateScopedAppPairingWithRemote("e2e app", "local-bearer", "control", channel, secretEncoded); err != nil {
		t.Fatal(err)
	}

	relayHTTP := httptest.NewServer(remoterelay.New(10).Handler())
	defer relayHTTP.Close()
	relayWS := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/relay/v1"

	apiHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/status" {
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"state": "playing", "volume": 23})
	})

	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := New(db, apiHandler)
	client.RelayURL = relayWS
	go client.Run(parent)

	// Wait until the box has established its single outbound relay connection.
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := http.Get(relayHTTP.URL + "/health")
		if err == nil {
			var health struct {
				Boxes int `json:"box_connections"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&health)
			resp.Body.Close()
			if health.Boxes == 1 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("box relay client did not connect")
		}
		time.Sleep(20 * time.Millisecond)
	}

	ctx, appCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer appCancel()
	app, _, err := websocket.Dial(ctx, relayWS, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close(websocket.StatusNormalClosure, "")
	if err := writeE2EWire(ctx, app, e2eWire{Type: "register", Role: "app", Channel: channel}); err != nil {
		t.Fatal(err)
	}

	peerConnected := false
	for !peerConnected {
		msg, err := readE2EWire(ctx, app)
		if err != nil {
			t.Fatal(err)
		}
		peerConnected = msg.Type == "peer_connected"
	}

	appNonce, err := remotecrypto.RandomToken(remotecrypto.NonceBytes)
	if err != nil {
		t.Fatal(err)
	}
	appPrivate, appPublic, err := remotecrypto.GenerateEphemeral()
	if err != nil {
		t.Fatal(err)
	}
	initPayload, err := encodeHelloPayload(helloPayload{Version: 2, Step: "init", PublicKey: appPublic})
	if err != nil {
		t.Fatal(err)
	}
	if err := writeE2EWire(ctx, app, e2eWire{Type: "hello", Channel: channel, Nonce: appNonce, Payload: initPayload}); err != nil {
		t.Fatal(err)
	}

	var boxNonce string
	var helloResponse helloPayload
	for helloResponse.Step != "response" {
		msg, err := readE2EWire(ctx, app)
		if err != nil {
			t.Fatal(err)
		}
		if msg.Type != "hello" {
			continue
		}
		helloResponse, err = decodeHelloPayload(msg.Payload)
		if err != nil {
			continue
		}
		boxNonce = msg.Nonce
	}
	master, err := remotecrypto.DecodeSecret(secretEncoded)
	if err != nil {
		t.Fatal(err)
	}
	transcript, err := remotecrypto.Transcript(channel, appNonce, boxNonce, appPublic, helloResponse.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if !remotecrypto.VerifyProof(master, transcript, remotecrypto.ProofBox, helloResponse.Proof) {
		t.Fatal("box handshake proof rejected")
	}
	appToBox, boxToApp, err := remotecrypto.DeriveForwardSecureSession(master, appPrivate, helloResponse.PublicKey, transcript)
	if err != nil {
		t.Fatal(err)
	}
	appProof, err := remotecrypto.Proof(master, transcript, remotecrypto.ProofApp)
	if err != nil {
		t.Fatal(err)
	}
	proofPayload, _ := encodeHelloPayload(helloPayload{Version: 2, Step: "proof", Proof: appProof})
	if err := writeE2EWire(ctx, app, e2eWire{Type: "hello", Channel: channel, Nonce: appNonce, Payload: proofPayload}); err != nil {
		t.Fatal(err)
	}
	ready := false
	for !ready {
		msg, err := readE2EWire(ctx, app)
		if err != nil {
			t.Fatal(err)
		}
		if msg.Type != "hello" {
			continue
		}
		payload, err := decodeHelloPayload(msg.Payload)
		if err != nil || payload.Step != "ready" {
			continue
		}
		if !remotecrypto.VerifyProof(master, transcript, remotecrypto.ProofReady, payload.Proof) {
			t.Fatal("ready proof rejected")
		}
		ready = true
	}

	requestPlain, _ := json.Marshal(rpcRequest{ID: "req-1", Method: "GET", Path: "/api/status"})
	ciphertext, err := remotecrypto.Seal(appToBox, channel, remotecrypto.DirectionAppToBox, 1, requestPlain)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeE2EWire(ctx, app, e2eWire{Type: "data", Channel: channel, Seq: 1, Payload: ciphertext}); err != nil {
		t.Fatal(err)
	}

	var responseMsg e2eWire
	for responseMsg.Type != "data" {
		responseMsg, err = readE2EWire(ctx, app)
		if err != nil {
			t.Fatal(err)
		}
	}
	plain, err := remotecrypto.Open(boxToApp, channel, remotecrypto.DirectionBoxToApp, responseMsg.Seq, responseMsg.Payload)
	if err != nil {
		t.Fatal(err)
	}
	var response rpcResponse
	if err := json.Unmarshal(plain, &response); err != nil {
		t.Fatal(err)
	}
	if response.Status != 200 || response.ID != "req-1" {
		t.Fatalf("unexpected RPC response %#v", response)
	}
	var status map[string]any
	if err := json.Unmarshal(response.Body, &status); err != nil {
		t.Fatal(err)
	}
	if status["state"] != "playing" || status["volume"].(float64) != 23 {
		t.Fatalf("unexpected status body %#v", status)
	}
}
