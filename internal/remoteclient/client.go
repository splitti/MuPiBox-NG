package remoteclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"mupibox/internal/remoteconfig"
	"mupibox/internal/remotecrypto"
	"mupibox/internal/server"
	"mupibox/internal/store"
)

const (
	maxRPCBodyBytes     = 12 * 1024
	maxRPCResponseBytes = 12 * 1024
)

type wireMessage struct {
	Type     string   `json:"type"`
	Role     string   `json:"role,omitempty"`
	Channel  string   `json:"channel,omitempty"`
	Channels []string `json:"channels,omitempty"`
	Nonce    string   `json:"nonce,omitempty"`
	Seq      uint64   `json:"seq,omitempty"`
	Payload  string   `json:"payload,omitempty"`
	Error    string   `json:"error,omitempty"`
}

type rpcRequest struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
}

type rpcResponse struct {
	ID     string          `json:"id"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type helloPayload struct {
	Version   int    `json:"v"`
	Step      string `json:"step"`
	PublicKey string `json:"pub,omitempty"`
	Proof     string `json:"proof,omitempty"`
}

type session struct {
	pairing          store.RemoteAppPairing
	rxKey            []byte
	txKey            []byte
	recvSeq          uint64
	sendSeq          uint64
	appNonce         string
	boxNonce         string
	transcript       []byte
	expectedAppProof string
	readyProof       string
	authenticated    bool
	createdAt        time.Time
}

type Client struct {
	Store    *store.Store
	Handler  http.Handler
	RelayURL string
}

func New(stateStore *store.Store, handler http.Handler) *Client {
	return &Client{Store: stateStore, Handler: handler, RelayURL: remoteconfig.RelayURL()}
}

func (c *Client) Run(ctx context.Context) {
	if c == nil || c.Store == nil || c.Handler == nil {
		return
	}
	backoff := time.Second
	for ctx.Err() == nil {
		enabled, pairings, fingerprint, err := c.configuration()
		if err != nil {
			log.Printf("remote access: configuration unavailable: %v", err)
			sleepContext(ctx, 5*time.Second)
			continue
		}
		if !enabled || len(pairings) == 0 {
			backoff = time.Second
			sleepContext(ctx, 4*time.Second)
			continue
		}
		if err := c.runConnection(ctx, pairings, fingerprint); err != nil && ctx.Err() == nil {
			log.Printf("remote access: relay disconnected: %v", err)
		}
		sleepContext(ctx, backoff)
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func sleepContext(ctx context.Context, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (c *Client) configuration() (bool, []store.RemoteAppPairing, string, error) {
	settings, ok, err := c.Store.LoadBoxSettings()
	if err != nil {
		return false, nil, "", err
	}
	if !ok || !settings.RemoteAccess.Enabled {
		return false, nil, "", nil
	}
	pairings, err := c.Store.ListRemoteAppPairings()
	if err != nil {
		return false, nil, "", err
	}
	sort.Slice(pairings, func(i, j int) bool { return pairings[i].Channel < pairings[j].Channel })
	hash := sha256.New()
	for _, pairing := range pairings {
		io.WriteString(hash, pairing.Channel)
		io.WriteString(hash, "\x00")
		io.WriteString(hash, pairing.Key)
		io.WriteString(hash, "\x00")
		io.WriteString(hash, pairing.Scope)
		io.WriteString(hash, "\x00")
	}
	return true, pairings, hex.EncodeToString(hash.Sum(nil)), nil
}

func (c *Client) runConnection(parent context.Context, pairings []store.RemoteAppPairing, fingerprint string) error {
	relayURL := strings.TrimSpace(c.RelayURL)
	if relayURL == "" {
		return errors.New("relay URL is empty")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	dialCtx, dialCancel := context.WithTimeout(ctx, 10*time.Second)
	ws, _, err := websocket.Dial(dialCtx, relayURL, nil)
	dialCancel()
	if err != nil {
		return err
	}
	defer ws.Close(websocket.StatusNormalClosure, "")
	ws.SetReadLimit(24 * 1024)

	channels := make([]string, 0, len(pairings))
	pairingByChannel := make(map[string]store.RemoteAppPairing, len(pairings))
	for _, pairing := range pairings {
		channels = append(channels, pairing.Channel)
		pairingByChannel[pairing.Channel] = pairing
	}
	if err := writeWire(ctx, ws, wireMessage{Type: "register", Role: "box", Channels: channels}); err != nil {
		return err
	}

	var writeMu sync.Mutex
	write := func(msg wireMessage) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		writeCtx, writeCancel := context.WithTimeout(ctx, 3*time.Second)
		defer writeCancel()
		return writeWire(writeCtx, ws, msg)
	}

	go c.watchConfiguration(ctx, ws, fingerprint)
	go keepAlive(ctx, ws)

	sessions := map[string]*session{}
	for {
		msg, err := readWire(ctx, ws)
		if err != nil {
			return err
		}
		switch msg.Type {
		case "hello":
			pairing, ok := pairingByChannel[msg.Channel]
			if !ok {
				continue
			}
			payload, err := decodeHelloPayload(msg.Payload)
			if err != nil || payload.Version != 2 {
				continue
			}
			switch payload.Step {
			case "init":
				if _, err := remotecrypto.DecodeNonce(msg.Nonce); err != nil {
					continue
				}
				if strings.TrimSpace(payload.PublicKey) == "" {
					continue
				}
				boxNonce, err := remotecrypto.RandomToken(remotecrypto.NonceBytes)
				if err != nil {
					continue
				}
				boxPrivate, boxPublic, err := remotecrypto.GenerateEphemeral()
				if err != nil {
					continue
				}
				master, err := remotecrypto.DecodeSecret(pairing.Key)
				if err != nil {
					continue
				}
				transcript, err := remotecrypto.Transcript(pairing.Channel, msg.Nonce, boxNonce, payload.PublicKey, boxPublic)
				if err != nil {
					continue
				}
				appToBox, boxToApp, err := remotecrypto.DeriveForwardSecureSession(master, boxPrivate, payload.PublicKey, transcript)
				if err != nil {
					continue
				}
				boxProof, err := remotecrypto.Proof(master, transcript, remotecrypto.ProofBox)
				if err != nil {
					continue
				}
				expectedAppProof, err := remotecrypto.Proof(master, transcript, remotecrypto.ProofApp)
				if err != nil {
					continue
				}
				readyProof, err := remotecrypto.Proof(master, transcript, remotecrypto.ProofReady)
				if err != nil {
					continue
				}
				sessions[pairing.Channel] = &session{
					pairing: pairing, rxKey: appToBox, txKey: boxToApp,
					appNonce: msg.Nonce, boxNonce: boxNonce, transcript: transcript,
					expectedAppProof: expectedAppProof, readyProof: readyProof, createdAt: time.Now(),
				}
				responsePayload, err := encodeHelloPayload(helloPayload{Version: 2, Step: "response", PublicKey: boxPublic, Proof: boxProof})
				if err == nil {
					_ = write(wireMessage{Type: "hello", Channel: pairing.Channel, Nonce: boxNonce, Payload: responsePayload})
				}
			case "proof":
				sess := sessions[msg.Channel]
				if sess == nil || sess.authenticated || time.Since(sess.createdAt) > 10*time.Second || msg.Nonce != sess.appNonce {
					continue
				}
				if subtle.ConstantTimeCompare([]byte(payload.Proof), []byte(sess.expectedAppProof)) != 1 {
					delete(sessions, msg.Channel)
					continue
				}
				sess.authenticated = true
				readyPayload, err := encodeHelloPayload(helloPayload{Version: 2, Step: "ready", Proof: sess.readyProof})
				if err == nil {
					_ = write(wireMessage{Type: "hello", Channel: msg.Channel, Nonce: sess.boxNonce, Payload: readyPayload})
				}
			}
		case "data":
			sess := sessions[msg.Channel]
			if sess == nil || !sess.authenticated || msg.Seq == 0 || msg.Seq <= sess.recvSeq {
				continue
			}
			plain, err := remotecrypto.Open(sess.rxKey, msg.Channel, remotecrypto.DirectionAppToBox, msg.Seq, msg.Payload)
			if err != nil {
				continue
			}
			sess.recvSeq = msg.Seq
			if len(plain) > maxRPCBodyBytes {
				continue
			}
			var req rpcRequest
			if err := json.Unmarshal(plain, &req); err != nil {
				continue
			}
			resp := c.execute(ctx, sess.pairing.Scope, req)
			encoded, err := json.Marshal(resp)
			if err != nil {
				continue
			}
			sess.sendSeq++
			ciphertext, err := remotecrypto.Seal(sess.txKey, msg.Channel, remotecrypto.DirectionBoxToApp, sess.sendSeq, encoded)
			if err != nil {
				continue
			}
			if err := write(wireMessage{Type: "data", Channel: msg.Channel, Seq: sess.sendSeq, Payload: ciphertext}); err != nil {
				return err
			}
		case "replaced":
			return errors.New("relay connection replaced")
		}
	}
}

func encodeHelloPayload(payload helloPayload) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	if len(raw) > 2048 {
		return "", errors.New("remote handshake payload too large")
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeHelloPayload(encoded string) (helloPayload, error) {
	var payload helloPayload
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return payload, err
	}
	if len(raw) == 0 || len(raw) > 2048 {
		return payload, errors.New("invalid remote handshake payload")
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return payload, err
	}
	return payload, nil
}

func (c *Client) watchConfiguration(ctx context.Context, ws *websocket.Conn, fingerprint string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			enabled, _, current, err := c.configuration()
			if err != nil || !enabled || current != fingerprint {
				_ = ws.Close(websocket.StatusNormalClosure, "remote configuration changed")
				return
			}
		}
	}
}

func keepAlive(ctx context.Context, ws *websocket.Conn) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := ws.Ping(pingCtx)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

func remoteAllowed(scope, method, path string) bool {
	method = strings.ToUpper(strings.TrimSpace(method))
	switch method + " " + path {
	case "GET /api/app/actions", "POST /api/app/actions/run":
		return true
	case "GET /api/health", "GET /api/app/info", "GET /api/status", "GET /api/now-playing", "GET /api/audio/output":
		return true
	case "POST /api/command", "POST /api/transport", "POST /api/speak", "POST /api/admin/system/power":
		return true
	case "GET /api/app/parent/profiles", "POST /api/app/parent/profile", "POST /api/app/parent/policy", "POST /api/app/screenshot/start", "POST /api/app/screenshot/chunk", "GET /api/parental-control/parent", "POST /api/parental-control/action":
		return store.NormalizeAppPairingScope(scope) == "parent"
	default:
		return false
	}
}

func (c *Client) execute(ctx context.Context, scope string, req rpcRequest) rpcResponse {
	resp := rpcResponse{ID: req.ID, Status: http.StatusForbidden}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	path := strings.TrimSpace(req.Path)
	if req.ID == "" || !remoteAllowed(scope, method, path) {
		resp.Error = "remote operation is not allowed"
		return resp
	}
	body := []byte(req.Body)
	if len(body) > maxRPCBodyBytes {
		resp.Status = http.StatusRequestEntityTooLarge
		resp.Error = "remote request is too large"
		return resp
	}
	httpReq, err := http.NewRequestWithContext(server.WithRemoteAppScope(ctx, scope), method, "http://127.0.0.1"+path, bytes.NewReader(body))
	if err != nil {
		resp.Status = http.StatusBadRequest
		resp.Error = "invalid remote request"
		return resp
	}
	httpReq.RemoteAddr = "127.0.0.1:1"
	if len(body) > 0 {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	rec := newMemoryResponse()
	c.Handler.ServeHTTP(rec, httpReq)
	resp.Status = rec.statusCode()
	if rec.body.Len() > maxRPCResponseBytes {
		resp.Status = http.StatusBadGateway
		resp.Error = "remote response is too large"
		return resp
	}
	raw := bytes.TrimSpace(rec.body.Bytes())
	if len(raw) > 0 && json.Valid(raw) {
		resp.Body = append(json.RawMessage(nil), raw...)
	} else if resp.Status >= 400 {
		resp.Error = http.StatusText(resp.Status)
	}
	return resp
}

type memoryResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newMemoryResponse() *memoryResponse {
	return &memoryResponse{header: make(http.Header)}
}

func (r *memoryResponse) Header() http.Header { return r.header }
func (r *memoryResponse) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}
func (r *memoryResponse) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if r.body.Len()+len(p) > maxRPCResponseBytes+1 {
		return 0, errors.New("response too large")
	}
	return r.body.Write(p)
}
func (r *memoryResponse) statusCode() int {
	if r.status == 0 {
		return http.StatusOK
	}
	return r.status
}

func readWire(ctx context.Context, ws *websocket.Conn) (wireMessage, error) {
	_, data, err := ws.Read(ctx)
	if err != nil {
		return wireMessage{}, err
	}
	var msg wireMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		return wireMessage{}, err
	}
	return msg, nil
}

func writeWire(ctx context.Context, ws *websocket.Conn, msg wireMessage) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return ws.Write(ctx, websocket.MessageText, data)
}
