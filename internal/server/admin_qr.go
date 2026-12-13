package server

import (
	"fmt"
	"net"
	"net/http"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

const adminQRSize = 256

// registerAdminQRRoutes exposes a tiny unauthenticated image endpoint for the
// local touchscreen. It intentionally accepts only a literal IP address and
// always encodes MuPiBox's own admin URL, so it cannot be abused as an
// arbitrary QR-code generator from the LAN.
func (a *API) registerAdminQRRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin-link-qr", func(w http.ResponseWriter, r *http.Request) {
		host := strings.TrimSpace(r.URL.Query().Get("host"))
		ip := net.ParseIP(host)
		if ip == nil || ip.To4() == nil || ip.IsUnspecified() || ip.IsMulticast() {
			problem(w, http.StatusBadRequest, fmt.Errorf("valid admin host IPv4 address required"))
			return
		}
		host = ip.To4().String()

		png, err := qrcode.Encode(adminLinkURL(host), qrcode.Medium, adminQRSize)
		if err != nil {
			problem(w, http.StatusInternalServerError, fmt.Errorf("encode admin QR: %w", err))
			return
		}

		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(png)
	})
}

// adminLinkURL is the address the touchscreen QR code opens. The Admin UI is
// served at the root (see webui.Handler); /admin/ only remains for old
// bookmarks.
func adminLinkURL(ipv4 string) string {
	return "http://" + ipv4 + ":8090/"
}
