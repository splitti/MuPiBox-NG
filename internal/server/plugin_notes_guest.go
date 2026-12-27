package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
	"mupibox/internal/pluginapps"
	"mupibox/internal/qtguest"
)

// Only fixed, host-owned diagnostic codes cross the local UI boundary.
// Never forward guest output, credentials or arbitrary agent error strings.
func notesLaunchProblem(w http.ResponseWriter, status int, code, message string) {
	log.Printf("Lost Notes launch rejected: code=%s status=%d", code, status)
	jsonResponse(w, status, map[string]string{"code": code, "error": message})
}

func (a *API) serveNotesGuest(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager) {
	if !touchRequestIsLocal(r) || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
		jsonResponse(w, 403, map[string]string{"code": "local_host_required", "error": "Lost Notes needs the local Qt host"})
		return
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		jsonResponse(w, 415, map[string]string{"code": "invalid_request", "error": "Lost Notes request must be JSON"})
		return
	}
	if !a.communityAppsEnabled() || a.parentalGameAllowed(pluginapps.NotesID) != nil {
		notesLaunchProblem(w, 403, "blocked", "Lost Notes is blocked")
		return
	}
	app, err := manager.Lookup(pluginapps.NotesID)
	if err != nil || !app.Enabled || app.Runtime != pluginapps.NotesRuntime ||
		manager.Root != pluginapps.NotesAppsDir {
		notesLaunchProblem(w, 404, "app_unavailable", "Lost Notes is not available")
		return
	}
	if !manager.QtRuntimeConsentGet() {
		notesLaunchProblem(w, 403, "qt_consent_required", "Native Qt runtime requires Admin consent")
		return
	}
	if !manager.QtRuntimeApproved(app.ID) {
		notesLaunchProblem(w, 403, "qt_approval_required", "Lost Notes requires explicit per-version Admin approval")
		return
	}
	grants, err := manager.EffectivePermissions(app.ID)
	if err != nil || !pluginapps.SamePermissions(grants, app.Permissions) {
		notesLaunchProblem(w, 403, "permissions_required", "Lost Notes controller, audio and storage grants required")
		return
	}
	if missing := qtguest.MissingComponents(); len(missing) != 0 {
		log.Printf("Lost Notes missing runtime components: %v", missing)
		notesLaunchProblem(w, 503, "runtime_unavailable", "Lost Notes Qt runtime unavailable")
		return
	}
	var input struct {
		Socket string `json:"socket"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	d.DisallowUnknownFields()
	var extra any
	if err := d.Decode(&input); err != nil || d.Decode(&extra) != io.EOF || qtguest.SocketPath(input.Socket) == "" {
		notesLaunchProblem(w, 400, "invalid_request", "Invalid Lost Notes display")
		return
	}
	volume := 0
	if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok {
		volume = max(0, min(100, settings.Audio.StartupVolume, settings.Audio.MaxVolume))
	}
	session, end, ok := a.guests.begin(r.Context(), input.Socket)
	if !ok {
		notesLaunchProblem(w, 409, "launcher_rejected", "Lost Notes was closed again")
		return
	}
	defer end()
	ctx, cancel := context.WithTimeout(session, 90*time.Minute)
	defer cancel()
	dialer := net.Dialer{Timeout: 3 * time.Second}
	raw, err := dialer.DialContext(ctx, "unix", qtguest.AgentSocket)
	if err != nil {
		notesLaunchProblem(w, 503, "launcher_unavailable", "Lost Notes launcher unavailable")
		return
	}
	conn := raw.(*net.UnixConn)
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := json.NewEncoder(conn).Encode(map[string]any{
		"action": "lost-notes-guest", "target": input.Socket, "plugin_volume": volume,
	}); err != nil {
		notesLaunchProblem(w, 503, "launcher_unavailable", "Lost Notes launcher request failed")
		return
	}
	reader := bufio.NewReaderSize(conn, 4096)
	readAck := func() bool {
		ack, err := reader.ReadSlice('\n')
		var reply struct {
			OK bool `json:"ok"`
		}
		return err == nil && json.Unmarshal(ack, &reply) == nil && reply.OK
	}
	if !readAck() {
		notesLaunchProblem(w, 503, "launcher_rejected", "Lost Notes launcher rejected the request")
		return
	}
	pinned, err := os.Open(filepath.Join(manager.Root, "installed", app.ID))
	if err != nil {
		notesLaunchProblem(w, 409, "installation_changed", "Lost Notes installation changed")
		return
	}
	defer pinned.Close()
	if _, _, err := conn.WriteMsgUnix([]byte{0}, unix.UnixRights(int(pinned.Fd())), nil); err != nil || !readAck() {
		notesLaunchProblem(w, 503, "launcher_rejected", "Lost Notes launcher could not attach the app")
		return
	}
	_ = conn.SetDeadline(time.Time{})
	a.notesGuests.Add(1)
	defer a.notesGuests.Add(-1)
	// The HTTP connection is purely the local UI's lifecycle handle. Guest
	// messages stay on the private agent connection and are never forwarded.
	inputStream := struct {
		io.Reader
		io.Closer
	}{reader, conn}
	if err := a.serveQtGuestIPC(ctx, inputStream, conn, manager, app.ID); err != nil && ctx.Err() == nil {
		notesLaunchProblem(w, 503, "session_failed", "Lost Notes guest session stopped")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
