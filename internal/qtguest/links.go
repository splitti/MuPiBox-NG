package qtguest

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mupibox/internal/linkfilter"
)

// The links app opens one approved page in its own isolated browser. Backend
// and agent both check the same description of that page.

const (
	LinksBrowserQML = "/opt/mupibox-release/current/ui/qtquick/game/guest/LinksBrowser.qml"
	LinksAgent      = "/opt/mupibox-release/current/bin/mupibox-system-agent"
	QMLScene        = "/usr/lib/qt6/bin/qmlscene"

	// LinksProxyDirectory lies in the runtime directory of the backend, for
	// which the socket directory of the agent is read-only. Only the backend
	// and its group, to which the agent belongs, may enter.
	LinksProxyDirectory = "/run/mupibox-ng/links"

	// MaxLinkHosts bounds the additional hosts of one page.
	MaxLinkHosts = 20
)

// LinkPage is what the browser needs to know. PageHosts may be visited, every
// other host only delivers parts of a page and is known to the filter alone.
type LinkPage struct {
	URL       string   `json:"url"`
	PageHosts []string `json:"page_hosts"`
	Language  string   `json:"language"`
}

// PageHosts returns the hosts a child may visit for an address: its own one,
// with and without "www.", since sites redirect between the two.
func PageHosts(address string) ([]string, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || (u.Port() != "" && u.Port() != "443") {
		return nil, errors.New("only encrypted public pages can be opened")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if !linkfilter.ValidHost(host) {
		return nil, errors.New("only encrypted public pages can be opened")
	}
	hosts := []string{host}
	if short, found := strings.CutPrefix(host, "www."); found {
		if linkfilter.ValidHost(short) {
			hosts = append(hosts, short)
		}
	} else if linkfilter.ValidHost("www." + host) {
		hosts = append(hosts, "www."+host)
	}
	return hosts, nil
}

// Check accepts only what PageHosts itself derives from the address.
func (p LinkPage) Check() error {
	hosts, err := PageHosts(p.URL)
	if err != nil {
		return err
	}
	if len(p.URL) > 1024 || !slices.Equal(hosts, p.PageHosts) {
		return errors.New("invalid page")
	}
	if len(p.Language) > 12 || strings.Trim(p.Language, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ-_") != "" {
		return errors.New("invalid language")
	}
	return nil
}

// LinksDisplay and LinksProxy name the two sockets of one session.
func LinksDisplay(id string) string { return linksSocket(id, SocketDirectory, "links-") }
func LinksProxy(id string) string   { return linksSocket(id, LinksProxyDirectory, "linksnet-") }

func linksSocket(id, directory, prefix string) string {
	if !socketID.MatchString(id) {
		return ""
	}
	return filepath.Join(directory, prefix+id)
}

// MissingLinksComponents returns fixed names only, like MissingComponents.
func MissingLinksComponents() []string {
	var missing []string
	for _, c := range []struct{ name, path string }{
		{"browser", "/usr/lib/aarch64-linux-gnu/qt6/qml/QtWebEngine/qmldir"},
		{"browser-page", LinksBrowserQML},
		{"qml-runtime", QMLScene},
		{"system-agent-socket", AgentSocket},
		{"display-socket-directory", SocketDirectory},
		{"wayland-compositor", "/usr/lib/aarch64-linux-gnu/qt6/qml/QtWayland/Compositor/qmldir"},
		{"wayland-platform-plugin", "/usr/lib/aarch64-linux-gnu/qt6/plugins/platforms/libqwayland-generic.so"},
	} {
		if _, err := os.Stat(c.path); err != nil {
			missing = append(missing, c.name)
		}
	}
	return missing
}
