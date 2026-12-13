package server

// The app-bound bridge dispatches permission-checked SDK methods through the
// sandbox's private IPC stream. It never gives the guest a native HTTP token.
import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mupibox/internal/pluginapps"
)

const maxQtGuestMessageBytes = 64 << 10
const maxQtGuestResponseBytes = 256 << 10
const maxQtGuestRequestsPerSecond = 80

type qtGuestOwnerContextKey struct{}

// serveQtGuestIPC is an isolated-protocol building block, not a sandbox.
// The trusted future supervisor binds appID to a single OS-isolated process,
// and supplies ONLY a private already-connected IPC descriptor. Never use it
// on a remotely reachable listener or send this descriptor to another app.
func (a *API) serveQtGuestIPC(ctx context.Context, input io.Reader, output io.Writer, manager *pluginapps.Manager, appID string) error {
	if !pluginapps.CheckID(appID) || manager == nil {
		return errors.New("invalid Qt guest identity")
	}
	originalApp, err := manager.Lookup(appID)
	if err != nil {
		return fmt.Errorf("Qt guest app lookup: %w", err)
	}
	versionAtStart := originalApp.Version
	effectiveStart := originalApp.Permissions
	if originalApp.Enabled {
		effectiveStart, err = manager.EffectivePermissions(appID)
		if err != nil {
			return err
		}
	}
	if originalApp.Runtime == "qtquick" && !manager.QtRuntimeApproved(appID) {
		return errors.New("Qt guest runtime requires explicit per-version Admin approval")
	}
	permissionsAtStart := qtGuestPermissionFingerprint(effectiveStart)
	manifestFile := filepath.Join(manager.Root, "installed", appID, "manifest.json")
	manifestAtStart, err := os.Lstat(manifestFile)
	if err != nil || !manifestAtStart.Mode().IsRegular() {
		return errors.New("Qt guest manifest is not a regular installed file")
	}
	// Every request is already checked, but a stalled or malicious guest
	// could stop requesting and keep its Wayland window/resources alive after
	// app deletion, revocation or a new parental lock. Independently recheck
	// the authorization snapshot even when the IPC input is completely idle.
	// The future process supervisor must additionally kill the systemd unit
	// on cancellation in case untrusted QML stops processing its event loop.
	sessionCtx, cancelSession := context.WithCancel(ctx)
	monitorDone := make(chan struct{})
	defer func() {
		cancelSession()
		<-monitorDone
	}()
	validSession := func() (pluginapps.App, []string, bool) {
		app, lookupErr := manager.Lookup(appID)
		manifestNow, manifestErr := os.Lstat(manifestFile)
		manifestChanged := manifestErr != nil || !manifestNow.Mode().IsRegular() ||
			!os.SameFile(manifestNow, manifestAtStart) ||
			!manifestNow.ModTime().Equal(manifestAtStart.ModTime()) ||
			manifestNow.Size() != manifestAtStart.Size()
		if originalApp.Runtime == "qtquick" && !manager.QtRuntimeApproved(appID) {
			return app, nil, false
		}
		if lookupErr != nil || manifestChanged || !app.Enabled || app.Version != versionAtStart ||
			!a.communityAppsEnabled() || a.parentalGameAllowed(appID) != nil {
			return app, nil, false
		}
		effective, permissionErr := manager.EffectivePermissions(appID)
		if permissionErr != nil || qtGuestPermissionFingerprint(effective) != permissionsAtStart {
			return app, nil, false
		}
		return app, effective, true
	}
	if _, _, ok := validSession(); !ok {
		cancelSession()
		close(monitorDone)
		// Preserve the existing fail-closed protocol for a disabled app.
		// No app privileges or session credentials are ever returned.
		writer := bufio.NewWriter(output)
		_ = writeQtGuestResponse(writer, http.StatusForbidden, []byte(`{"error":"guest session revoked"}`))
		return errors.New("Qt guest session not authorized")
	}
	go func() {
		defer close(monitorDone)
		ticker := time.NewTicker(600 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-sessionCtx.Done():
				return
			case <-ticker.C:
				if _, _, ok := validSession(); !ok {
					cancelSession()
					return
				}
			}
		}
	}()
	if closer, ok := input.(io.Closer); ok {
		// Both parent cancellation AND independent authorization revocation
		// interrupt a blocking Scan, including an idle guest.
		stopClose := context.AfterFunc(sessionCtx, func() { _ = closer.Close() })
		defer stopClose()
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	// Neither this key nor the random owner is emitted to the guest.
	owner := "qml-guest:" + hex.EncodeToString(nonce)
	defer func() {
		stopPluginAudioOwner(owner)
		communitySpeechGate.stop(owner)
		pluginEffects.forget(owner)
		pluginMusicCache.forget(owner)
	}()

	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), maxQtGuestMessageBytes)
	writer := bufio.NewWriter(output)
	defer writer.Flush()
	windowStart := time.Now()
	windowCalls := 0
	var lastController time.Time
	for scanner.Scan() {
		if err := sessionCtx.Err(); err != nil {
			return err
		}
		if time.Since(windowStart) >= time.Second {
			windowStart = time.Now()
			windowCalls = 0
		}
		windowCalls++
		if windowCalls > maxQtGuestRequestsPerSecond {
			_ = writeQtGuestResponse(writer, http.StatusTooManyRequests, []byte(`{"error":"guest IPC rate exceeded"}`))
			return errors.New("Qt guest IPC rate exceeded")
		}
		message := scanner.Bytes()
		var request struct {
			Method  string          `json:"method"`
			Payload json.RawMessage `json:"payload"`
		}
		d := json.NewDecoder(bytes.NewReader(message))
		d.DisallowUnknownFields()
		err := d.Decode(&request)
		var extra any
		if err == nil && d.Decode(&extra) != io.EOF {
			err = errors.New("trailing JSON")
		}
		if err != nil || len(request.Method) == 0 || len(request.Method) > 80 {
			if e := writeQtGuestResponse(writer, http.StatusBadRequest, []byte(`{"error":"invalid request"}`)); e != nil {
				return e
			}
			continue
		}
		_, effectivePermissions, authorized := validSession()
		if !authorized {
			if e := writeQtGuestResponse(writer, http.StatusForbidden, []byte(`{"error":"guest session revoked"}`)); e != nil {
				return e
			}
			return errors.New("Qt guest app disabled, removed, changed version or permissions")
		}
		if request.Method == "guest.controller.snapshot" {
			// Controller input is read only by the trusted host. A guest gets
			// only button booleans, not evdev handles or the device name.
			if !hasPluginGuestPermission(effectivePermissions, "controller") || !a.communityAppsEnabled() || a.parentalGameAllowed(appID) != nil {
				if e := writeQtGuestResponse(writer, http.StatusForbidden, []byte(`{"error":"controller permission or parental gate denied"}`)); e != nil {
					return e
				}
				continue
			}
			if time.Since(lastController) < 25*time.Millisecond {
				if e := writeQtGuestResponse(writer, http.StatusTooManyRequests, []byte(`{"error":"controller rate limit"}`)); e != nil {
					return e
				}
				continue
			}
			snapshot := localGamepad.snapshot()
			lastController = time.Now()
			snapshot.Name = "" // no hardware identifiers in community apps
			body, _ := json.Marshal(snapshot)
			if e := writeQtGuestResponse(writer, http.StatusOK, body); e != nil {
				return e
			}
			continue
		}
		if request.Method == "app.exit" {
			if e := writeQtGuestResponse(writer, http.StatusOK, []byte(`{"ok":true}`)); e != nil {
				return e
			}
			return nil
		}
		capability, exists := qtGuestCapability(request.Method)
		if !exists || capability.TouchOnly {
			if e := writeQtGuestResponse(writer, http.StatusForbidden, []byte(`{"error":"method not available to sandbox"}`)); e != nil {
				return e
			}
			continue
		}
		if capability.Permission != "" && !hasPluginGuestPermission(effectivePermissions, capability.Permission) {
			if e := writeQtGuestResponse(writer, http.StatusForbidden, []byte(`{"error":"permission not granted"}`)); e != nil {
				return e
			}
			continue
		}
		raw, _ := json.Marshal(request)
		r := httptest.NewRequest(http.MethodPost, "/internal/qt-guest-bridge", bytes.NewReader(raw))
		r = r.WithContext(context.WithValue(sessionCtx, qtGuestOwnerContextKey{}, owner))
		// It must NOT look like loopback nor carry any touch/admin token.
		r.RemoteAddr = "qt-guest-ipc"
		r.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		a.handlePluginAppBridge(recorder, r, manager, appID)
		response := recorder.Body.Bytes()
		if recorder.Code < 200 || recorder.Code >= 300 {
			// Never forward internal error details: a filesystem/provider
			// failure could otherwise reveal paths or sensitive responses.
			response = []byte(`{"error":"SDK method failed"}`)
		} else if !qtGuestResponseSafe(response) {
			// A newly added host method must not accidentally disclose a
			// credential if its response schema changes unexpectedly.
			response = []byte(`{"error":"host response blocked by security policy"}`)
			recorder.Code = http.StatusBadGateway
		}
		if len(response) > maxQtGuestResponseBytes {
			return fmt.Errorf("Qt guest response exceeds %d bytes", maxQtGuestResponseBytes)
		}
		if e := writeQtGuestResponse(writer, recorder.Code, response); e != nil {
			return e
		}
	}
	if err := sessionCtx.Err(); err != nil {
		return err
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("Qt guest IPC framing: %w", err)
	}
	return nil
}

func qtGuestCapability(method string) (pluginSDKCapability, bool) {
	for _, capability := range pluginSDKCapabilities {
		if capability.Method == method {
			return capability, true
		}
	}
	return pluginSDKCapability{}, false
}

func hasPluginGuestPermission(permissions []string, permission string) bool {
	for _, p := range permissions {
		if p == permission {
			return true
		}
	}
	return false
}

func writeQtGuestResponse(writer *bufio.Writer, status int, body []byte) error {
	if len(body) == 0 {
		body = []byte("{}")
	}
	if len(body) > maxQtGuestResponseBytes {
		return errors.New("oversized guest response")
	}
	var value json.RawMessage
	if json.Valid(body) {
		value = append(value, body...)
	}
	if value == nil {
		value, _ = json.Marshal(map[string]string{"error": strings.TrimSpace(string(body))})
	}
	raw, err := json.Marshal(struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}{Status: status, Body: value})
	if err != nil {
		return err
	}
	if _, err := writer.Write(raw); err != nil {
		return err
	}
	if err := writer.WriteByte('\n'); err != nil {
		return err
	}
	return writer.Flush()
}

func qtGuestPermissionFingerprint(permissions []string) string {
	sorted := append([]string(nil), permissions...)
	sort.Strings(sorted)
	return strings.Join(sorted, "|")
}

// Fail-closed response schema gate. This is defense in depth; the SDK
// handlers must still individually redact sensitive fields.
func qtGuestResponseSafe(response []byte) bool {
	var document any
	if len(response) == 0 || len(response) > maxQtGuestResponseBytes ||
		json.Unmarshal(response, &document) != nil {
		return false
	}
	var inspect func(any, int) bool
	inspect = func(value any, depth int) bool {
		if depth > 32 {
			return false
		}
		switch v := value.(type) {
		case map[string]any:
			for key, child := range v {
				normalized := strings.ToLower(key)
				normalized = strings.ReplaceAll(normalized, "_", "")
				normalized = strings.ReplaceAll(normalized, "-", "")
				for _, forbidden := range []string{
					"accesstoken", "refreshtoken", "clientsecret", "password",
					"privatekey", "apikey", "authorization", "bearer",
					"credential", "cookie", "oauthtoken", "sessiontoken", "token", "secret",
				} {
					if strings.Contains(normalized, forbidden) {
						return false
					}
				}
				if !inspect(child, depth+1) {
					return false
				}
			}
		case []any:
			for _, child := range v {
				if !inspect(child, depth+1) {
					return false
				}
			}
		}
		return true
	}
	return inspect(document, 0)
}
