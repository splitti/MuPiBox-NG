package webui

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"sync"
)

//go:embed static/*
var content embed.FS

var handlerOnce sync.Once
var adminHandler http.Handler

// Handler keeps remote and explicit-port admin roots intact, but sends local HTTP-port-80 roots to /library/.
// A single hash of the embedded admin resources is used for every document,
// linked script and stylesheet. A new release always gets new resource URLs.
func Handler() http.Handler {
	handlerOnce.Do(func() { adminHandler = buildHandler() })
	return adminHandler
}

// isLocalHTTPRoot only diverts the LAN/default-HTTP entry point. Admin
// remains at the root for explicit :8090 and external remote/proxy domains.
func isLocalHTTPRoot(authority string) bool {
	host := strings.ToLower(strings.TrimSpace(authority))
	if name, port, err := net.SplitHostPort(host); err == nil {
		if port == "8090" {
			return false
		}
		if port == "80" {
			return true
		}
		host = name
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
	}
	return host == "localhost" || !strings.Contains(host, ".") || strings.HasSuffix(host, ".local")
}

func buildHandler() http.Handler {
	sub, err := fs.Sub(content, "static")
	if err != nil {
		panic(err)
	}
	index, err := fs.ReadFile(sub, "admin/index.html")
	if err != nil {
		panic(err)
	}
	standalone, err := fs.ReadFile(sub, "admin/terminal-standalone.html")
	if err != nil {
		panic(err)
	}
	wtermDoc, err := fs.ReadFile(sub, "admin/terminal-wterm.html")
	if err != nil {
		panic(err)
	}
	h := sha256.New()
	// Hash actual embedded assets, not a timestamp or static release constant.
	err = fs.WalkDir(sub, "admin", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(sub, name)
		if err != nil {
			return err
		}
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(data)
		return nil
	})
	if err != nil {
		panic(err)
	}
	for _, path := range []string{"library/browser.css", "library/browser.js", "library/player.js"} {
		data, readErr := fs.ReadFile(sub, path)
		if readErr != nil {
			panic(readErr)
		}
		h.Write([]byte(path))
		h.Write(data)
	}
	version := hex.EncodeToString(h.Sum(nil))[:16]
	html := string(index)
	html = strings.Replace(html, "<title>", "<meta name=\"mupibox-admin-version\" content=\""+version+"\">\n<title>", 1)
	for _, path := range []string{
		"/admin/admin.css", "/admin/themes.css", "/admin/appearance.css", "/admin/classic-navigation.css",
		"/admin/content-bulk-editor.css", "/admin/gpio-inventory.css", "/admin/first-run.css", "/admin/first-run.js",
		"/admin/system-indicators.js", "/admin/system-indicators.css", "/admin/admin.js", "/admin/effects-preview.js", "/admin/gpio-inventory.js", "/admin/telemetry.js", "/admin/telemetry-reminder.js", "/admin/plugin-apps.js", "/admin/donations.js", "/admin/content-bulk-editor.js", "/admin/classic-navigation.js", "/admin/settings-navigation.js", "/admin/dashboard-customize.js", "/library/browser.js", "/library/browser.css",
		"/admin/terminal.js", "/admin/terminal.css", "/admin/persistent-save.js", "/admin/battery-history.js", "/admin/manifest.webmanifest",
	} {
		html = strings.ReplaceAll(html, "\""+path+"\"", "\""+path+"?v="+version+"\"")
	}
	// Unlike the Admin document, the shell-only HTML was previously served
	// with bare JS/CSS URLs. A browser could keep executing an old terminal
	// after a box update. Bind all standalone assets to the same content hash.
	standaloneHTML := string(standalone)
	standaloneHTML = strings.Replace(standaloneHTML, "<title>", `<meta name="mupibox-admin-version" content="`+version+`">`+"\n<title>", 1)
	for _, path := range []string{
		"/admin/terminal.css", "/admin/terminal-standalone.css",
		"/admin/terminal-legacy.js", "/admin/terminal-standalone.js",
		"/admin/vendor/xterm.js", "/admin/vendor/xterm-addon-fit.js", "/admin/vendor/xterm.css",
	} {
		standaloneHTML = strings.ReplaceAll(standaloneHTML, `"`+path+`"`, `"`+path+`?v=`+version+`"`)
	}
	// The alternative DOM renderer stays lazy-loaded until the user opens
	// the terminal. Include exact build hashes to avoid mixed JS/CSS versions.
	wtermHTML := string(wtermDoc)
	wtermHTML = strings.Replace(wtermHTML, "<title>", `<meta name="mupibox-admin-version" content="`+version+`">`+"\n<title>", 1)
	for _, asset := range []string{
		"/admin/vendor/wterm/wterm.css", "/admin/terminal-wterm.css",
		"/admin/terminal-wterm.js",
	} {
		wtermHTML = strings.ReplaceAll(wtermHTML, `"`+asset+`"`, `"`+asset+`?v=`+version+`"`)
	}
	files := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin/terminal-wterm.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(wtermHTML))
			return
		case "/admin/terminal-wterm.js", "/admin/terminal-wterm.css":
			w.Header().Set("Cache-Control", "no-store")
			files.ServeHTTP(w, r)
			return
		case "/admin/terminal-standalone.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(standaloneHTML))
			return
		case "/admin/terminal-legacy.js", "/admin/terminal-standalone.js",
			"/admin/terminal.css", "/admin/terminal-standalone.css":
			// Terminal code is security-sensitive and must never remain
			// stale because of a browser's HTTP asset cache.
			w.Header().Set("Cache-Control", "no-store")
			files.ServeHTTP(w, r)
			return
		case "/library/browser.js", "/library/browser.css", "/library/player.js":
			w.Header().Set("Cache-Control", "no-store")
			files.ServeHTTP(w, r)
			return
		case "/admin/version":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(version))
			return
		case "/", "/index.html":
			if isLocalHTTPRoot(r.Host) {
				http.Redirect(w, r, "/library/", http.StatusFound)
				return
			}
			fallthrough
		case "/admin/", "/admin/index.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(html))
			return
		}
		files.ServeHTTP(w, r)
	})
}
