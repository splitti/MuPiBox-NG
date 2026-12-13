package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	defaultAudibleHelperPath = "/opt/audible-poc/web_bridge.py"
	defaultAudiblePythonPath = "/opt/audible-poc/.venv/bin/python"
	defaultAudibleStateDir   = "/var/lib/mupibox-ng/audible"
)

type audibleLoginSession struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	loginURL string
	result   chan audibleLoginResult
}

type audibleLoginResult struct {
	payload map[string]any
	err     error
}

func (a *API) audiblePaths() (python, helper, stateDir string) {
	python = strings.TrimSpace(a.AudiblePythonPath)
	if python == "" {
		python = defaultAudiblePythonPath
	}
	helper = strings.TrimSpace(a.AudibleHelperPath)
	if helper == "" {
		helper = defaultAudibleHelperPath
	}
	stateDir = strings.TrimSpace(a.AudibleStateDir)
	if stateDir == "" {
		stateDir = defaultAudibleStateDir
	}
	return
}

func (a *API) audibleLocale() string {
	country := "DE"
	if a.Store != nil {
		if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok {
			if value := strings.TrimSpace(settings.Providers.Audible.Country); value != "" {
				country = value
			}
		}
	}
	return strings.ToLower(country)
}

func (a *API) audibleHelperAvailable() bool {
	python, helper, _ := a.audiblePaths()
	for _, path := range []string{python, helper} {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			return false
		}
	}
	return true
}

func (a *API) audibleHelperCommand(ctx context.Context, command string, extra ...string) *exec.Cmd {
	python, helper, stateDir := a.audiblePaths()
	args := []string{"-u", helper, "--state-dir", stateDir, "--locale", a.audibleLocale(), command}
	args = append(args, extra...)
	return exec.CommandContext(ctx, python, args...)
}

func decodeAudibleHelperOutput(raw []byte) (map[string]any, error) {
	var payload map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(raw), &payload); err != nil {
		return nil, fmt.Errorf("decode Audible helper response: %w", err)
	}
	if message, _ := payload["error"].(string); strings.TrimSpace(message) != "" {
		return payload, errors.New(message)
	}
	return payload, nil
}

func (a *API) runAudibleHelper(ctx context.Context, command string, extra ...string) (map[string]any, error) {
	if !a.audibleHelperAvailable() {
		return nil, errors.New("Audible PoC helper is not installed")
	}
	cmd := a.audibleHelperCommand(ctx, command, extra...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	payload, parseErr := decodeAudibleHelperOutput(raw)
	if parseErr != nil {
		if err != nil && strings.TrimSpace(stderr.String()) != "" {
			return payload, fmt.Errorf("%w: %s", parseErr, strings.TrimSpace(stderr.String()))
		}
		return payload, parseErr
	}
	if err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return payload, errors.New(message)
	}
	return payload, nil
}

func (a *API) audibleLoginPending() bool {
	a.audibleLoginMu.Lock()
	defer a.audibleLoginMu.Unlock()
	return a.audibleLogin != nil
}

func (a *API) startAudibleLogin() (string, error) {
	if !a.audibleHelperAvailable() {
		return "", errors.New("Audible PoC helper is not installed")
	}

	a.audibleLoginMu.Lock()
	defer a.audibleLoginMu.Unlock()

	if a.audibleLogin != nil {
		return a.audibleLogin.loginURL, nil
	}

	_, _, stateDir := a.audiblePaths()
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return "", fmt.Errorf("create Audible state directory: %w", err)
	}

	// The browser login can legitimately stay open for several minutes while
	// the user completes Amazon 2FA. Do not tie it to the HTTP request context.
	cmd := a.audibleHelperCommand(context.Background(), "login")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		return "", err
	}
	reader := bufio.NewReader(stdout)

	firstLine := make(chan []byte, 1)
	firstErr := make(chan error, 1)
	go func() {
		line, readErr := reader.ReadBytes('\n')
		if readErr != nil {
			firstErr <- readErr
			return
		}
		firstLine <- line
	}()

	var raw []byte
	select {
	case raw = <-firstLine:
	case readErr := <-firstErr:
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return "", fmt.Errorf("start Audible login: %v: %s", readErr, message)
		}
		return "", fmt.Errorf("start Audible login: %w", readErr)
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return "", errors.New("Audible login helper did not return a login URL")
	}

	payload, err := decodeAudibleHelperOutput(raw)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return "", err
	}
	loginURL, _ := payload["login_url"].(string)
	loginURL = strings.TrimSpace(loginURL)
	if loginURL == "" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return "", errors.New("Audible login helper returned no login URL")
	}

	session := &audibleLoginSession{
		cmd:      cmd,
		stdin:    stdin,
		loginURL: loginURL,
		result:   make(chan audibleLoginResult, 1),
	}
	a.audibleLogin = session

	go func() {
		line, readErr := reader.ReadBytes('\n')
		waitErr := cmd.Wait()
		if readErr != nil {
			message := strings.TrimSpace(stderr.String())
			if message == "" && waitErr != nil {
				message = waitErr.Error()
			}
			if message == "" {
				message = readErr.Error()
			}
			session.result <- audibleLoginResult{err: errors.New(message)}
			return
		}
		final, decodeErr := decodeAudibleHelperOutput(line)
		if decodeErr != nil {
			session.result <- audibleLoginResult{payload: final, err: decodeErr}
			return
		}
		if waitErr != nil {
			message := strings.TrimSpace(stderr.String())
			if message == "" {
				message = waitErr.Error()
			}
			session.result <- audibleLoginResult{payload: final, err: errors.New(message)}
			return
		}
		session.result <- audibleLoginResult{payload: final}
	}()

	return loginURL, nil
}

func (a *API) completeAudibleLogin(callbackURL string) (map[string]any, error) {
	callbackURL = strings.TrimSpace(callbackURL)
	if callbackURL == "" {
		return nil, errors.New("callback URL is required")
	}
	if len(callbackURL) > 16384 {
		return nil, errors.New("callback URL is too long")
	}

	a.audibleLoginMu.Lock()
	session := a.audibleLogin
	if session == nil {
		a.audibleLoginMu.Unlock()
		return nil, errors.New("no Audible login is pending")
	}
	line, err := json.Marshal(map[string]string{"callback_url": callbackURL})
	if err == nil {
		_, err = session.stdin.Write(append(line, '\n'))
	}
	if closeErr := session.stdin.Close(); err == nil {
		err = closeErr
	}
	a.audibleLoginMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("send Audible login callback: %w", err)
	}

	var result audibleLoginResult
	select {
	case result = <-session.result:
	case <-time.After(90 * time.Second):
		_ = session.cmd.Process.Kill()
		result.err = errors.New("Audible login timed out")
	}

	a.audibleLoginMu.Lock()
	if a.audibleLogin == session {
		a.audibleLogin = nil
	}
	a.audibleLoginMu.Unlock()
	return result.payload, result.err
}

func (a *API) cancelAudibleLogin() {
	a.audibleLoginMu.Lock()
	session := a.audibleLogin
	a.audibleLogin = nil
	a.audibleLoginMu.Unlock()
	if session != nil && session.cmd.Process != nil {
		_ = session.stdin.Close()
		_ = session.cmd.Process.Kill()
	}
}

func (a *API) cacheAudibleProbeArtwork(ctx context.Context, result map[string]any) {
	if a.ArtworkCache == nil {
		return
	}
	items, ok := result["items"].([]any)
	if !ok {
		// Backward-compatible with the first PoC helper, which returned only
		// a five-item "sample".
		items, ok = result["sample"].([]any)
	}
	if !ok {
		return
	}
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		coverURL, _ := item["cover"].(string)
		coverURL = strings.TrimSpace(coverURL)
		if coverURL == "" {
			continue
		}
		if !a.AllowInsecureArtworkURLs {
			if err := validateArtworkCoverURL(coverURL); err != nil {
				item["cover"] = ""
				continue
			}
		}
		asin, _ := item["asin"].(string)
		if strings.TrimSpace(asin) == "" {
			asin = fmt.Sprint(item["title"])
		}
		served, err := a.cacheAudibleCover(ctx, asin, coverURL)
		if err != nil {
			item["cover"] = ""
			continue
		}
		item["cover"] = served
	}
}

func (a *API) registerAudibleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/audible/status", func(w http.ResponseWriter, r *http.Request) {
		if !a.audibleHelperAvailable() {
			jsonResponse(w, http.StatusOK, map[string]any{
				"available":      false,
				"connected":      false,
				"marketplace":    strings.ToUpper(a.audibleLocale()),
				"experimental":   true,
				"playback_ready": false,
				"login_pending":  a.audibleLoginPending(),
			})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		status, err := a.runAudibleHelper(ctx, "status")
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		status["login_pending"] = a.audibleLoginPending()
		jsonResponse(w, http.StatusOK, status)
	})

	mux.HandleFunc("POST /api/admin/audible/auth/start", func(w http.ResponseWriter, r *http.Request) {
		loginURL, err := a.startAudibleLogin()
		if err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"login_url": loginURL})
	})

	mux.HandleFunc("POST /api/admin/audible/auth/complete", func(w http.ResponseWriter, r *http.Request) {
		defer a.invalidateAudibleProbe()
		var input struct {
			CallbackURL string `json:"callback_url"`
			// Accepted for backward compatibility with Admin UIs cached while the
			// hosted-relay experiment was deployed. The manual Amazon maplanding
			// flow does not use this value, but rejecting it would prevent an
			// otherwise valid one-time callback from being completed.
			RelayState string `json:"relay_state,omitempty"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		result, err := a.completeAudibleLogin(input.CallbackURL)
		if err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			_, _ = a.syncAudibleProgress(ctx)
		}()
		jsonResponse(w, http.StatusOK, result)
	})

	mux.HandleFunc("POST /api/admin/audible/auth/cancel", func(w http.ResponseWriter, r *http.Request) {
		a.cancelAudibleLogin()
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /api/admin/audible/auth/disconnect", func(w http.ResponseWriter, r *http.Request) {
		defer a.invalidateAudibleProbe()
		a.cancelAudibleLogin()
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		result, err := a.runAudibleHelper(ctx, "logout")
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if a.Store != nil {
			_ = a.Store.DeleteProgressByProvider("audible")
		}
		jsonResponse(w, http.StatusOK, result)
	})

	mux.HandleFunc("POST /api/admin/audible/probe", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		// Held from the helper run to the import: a position push in
		// between would make the import compare against stale remote data.
		a.audibleSyncMu.Lock()
		result, err := a.runAudibleHelper(ctx, "probe", "--limit", "1000")
		if err != nil {
			a.audibleSyncMu.Unlock()
			problem(w, http.StatusBadGateway, err)
			return
		}
		a.cacheAudibleProbeArtwork(ctx, result)
		_ = a.cacheAudibleLibrary(result)
		imported, importErr := a.importAudibleProgress(result)
		a.audibleSyncMu.Unlock()
		if importErr == nil {
			result["synced_resume_records"] = imported
		}
		jsonResponse(w, http.StatusOK, result)
	})

	mux.HandleFunc("POST /api/admin/audible/sync", func(w http.ResponseWriter, r *http.Request) {
		// The library is paged now; large libraries need more than one page.
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		imported, err := a.syncAudibleProgress(ctx)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"synced_resume_records": imported})
	})

	mux.HandleFunc("GET /api/admin/audible/cover/{asin}", func(w http.ResponseWriter, r *http.Request) {
		asin := strings.TrimSpace(r.PathValue("asin"))
		if asin == "" {
			problem(w, http.StatusBadRequest, errors.New("Audible ASIN is required"))
			return
		}
		var book *audibleSyncItem
		for _, item := range a.audibleLibrarySnapshot() {
			if strings.EqualFold(strings.TrimSpace(item.ASIN), asin) {
				copy := item
				book = &copy
				break
			}
		}
		if book == nil || strings.TrimSpace(book.Cover) == "" {
			http.NotFound(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		served, err := a.cacheAudibleCover(ctx, book.ASIN, book.Cover)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		http.Redirect(w, r, served, http.StatusTemporaryRedirect)
	})

	mux.HandleFunc("GET /api/admin/audible/library", func(w http.ResponseWriter, r *http.Request) {
		items := a.audibleLibrarySnapshot()
		if len(items) == 0 && a.audibleHelperAvailable() && a.audibleAuthPresent() {
			ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
			defer cancel()
			if a.audibleProviderEnabled() {
				_, _ = a.syncAudibleProgress(ctx)
			} else {
				a.audibleSyncMu.Lock()
				result, err := a.runAudibleHelper(ctx, "sync", "--limit", "1000")
				if err == nil {
					_ = a.cacheAudibleLibrary(result)
				}
				a.audibleSyncMu.Unlock()
			}
			items = a.audibleLibrarySnapshot()
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})

	mux.HandleFunc("GET /api/audible/content/{row}/children", func(w http.ResponseWriter, r *http.Request) {
		rowID := strings.TrimSpace(r.PathValue("row"))
		if rowID == "" {
			problem(w, http.StatusBadRequest, errors.New("Audible row id is required"))
			return
		}
		jsonResponse(w, http.StatusOK, a.audibleCollectionChildren(rowID))
	})

	mux.HandleFunc("POST /api/audible/play", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			ASIN string `json:"asin"`
			// Restart is the explicit "from the beginning"; every other
			// start resumes the book.
			Restart bool `json:"restart"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := a.playAudibleWithRestart(ctx, input.ASIN, input.Restart); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"provider": "audible", "status": a.Player.Status()})
	})
	// Timestamp bridge for mpv (audible_hls.go); the licensed stream never
	// leaves the box.
	mux.HandleFunc("GET /api/audible/hls/{token}/index.m3u8", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("Audible stream is local-only"))
			return
		}
		a.audibleHLS().servePlaylist(w, r.PathValue("token"))
	})
	mux.HandleFunc("GET /api/audible/hls/{token}/seg/{segment}", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("Audible stream is local-only"))
			return
		}
		a.audibleHLS().serveSegment(w, r, r.PathValue("token"), r.PathValue("segment"))
	})
}
