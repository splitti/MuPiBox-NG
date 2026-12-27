package main

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mupibox/internal/qtguest"
)

func TestLinksGuestIsClosedOff(t *testing.T) {
	args := linksGuestArguments("mupi-links-guest-x.service", "/d", "/p", "/a", "/b")
	for _, want := range []string{"DynamicUser=yes", "PrivateNetwork=yes", "PrivateDevices=yes", "ProtectProc=invisible", "NoNewPrivileges=yes",
		"CapabilityBoundingSet=", "OOMScoreAdjust=1000", "TemporaryFileSystem=/run:mode=0755 /etc:ro /var:ro /opt:ro /srv:ro /mnt:ro /media:ro /boot:ro"} {
		if !slices.Contains(args, "--property="+want) {
			t.Errorf("%s is missing", want)
		}
	}
	for _, arg := range args {
		if strings.Contains(arg, "SupplementaryGroups") || strings.Contains(arg, "DeviceAllow") || strings.Contains(arg, "https://") {
			t.Errorf("unexpected %s", arg)
		}
	}
	if !slices.Equal(args[len(args)-3:], []string{"/usr/bin/env", linksGuestDir + "/agent", "--links-browser"}) {
		t.Errorf("command %v", args[len(args)-3:])
	}
}

func TestLinksStartQMLCannotBecomeCode(t *testing.T) {
	page := qtguest.LinkPage{URL: "https://kika.de/?a=\"\n}Item{\\\u2028", PageHosts: []string{"kika.de", "www.kika.de"}, Language: "de"}
	text := string(linksStartQML(page))
	if strings.Count(text, "\n") != 6 || strings.Contains(text, "\u2028") || !strings.Contains(text, `startUrl: "https://kika.de/?a=\"\n}Item{\\\u2028"`) {
		t.Fatal(text)
	}
}

func TestLinksBrowserRefusesInvalidSettings(t *testing.T) {
	for _, settings := range []string{"", "{}", `{"url":"http://192.168.178.1/","page_hosts":["192.168.178.1"],"language":"de"}`,
		`{"url":"https://kika.de/","page_hosts":["kika.de","evil.org"],"language":"de"}`,
		`{"url":"https://kika.de/","page_hosts":["kika.de","www.kika.de"],"language":"de","flags":"--no-sandbox"}`} {
		if err := runLinksBrowser(strings.NewReader(settings)); err == nil || os.IsNotExist(err) {
			t.Errorf("%s: %v", settings, err)
		}
	}
}

func TestLinksGuestNeedsAPage(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	id := strings.Repeat("a", 32)
	for _, page := range []*qtguest.LinkPage{nil, {}, {URL: "https://kika.de/", PageHosts: []string{"kika.de"}, Language: "de"}} {
		if serveLinksGuest(a, id, page) == nil {
			t.Error("started")
		}
	}
	if serveLinksGuest(a, "../../x", &qtguest.LinkPage{URL: "https://kika.de/", PageHosts: []string{"kika.de", "www.kika.de"}, Language: "de"}) == nil {
		t.Error("started with a foreign socket")
	}
}

func TestBridgePassesBothDirections(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "p")
	filter, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer filter.Close()
	go func() {
		c, err := filter.Accept()
		if err != nil {
			return
		}
		raw, _ := io.ReadAll(c)
		_, _ = c.Write(append([]byte("got "), raw...))
		c.Close()
	}()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go bridgeToFilter(l, socket)
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = io.WriteString(c, "hello")
	_ = c.(*net.TCPConn).CloseWrite()
	if raw, err := io.ReadAll(c); err != nil || string(raw) != "got hello" {
		t.Fatalf("%q %v", raw, err)
	}
}

func TestTrustedFileRefusesWhatOthersCanChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(path, 0o666)
	if _, err := trustedFile(path); err == nil {
		t.Error("writable file accepted")
	}
	if _, err := trustedFile(filepath.Dir(path)); err == nil {
		t.Error("directory accepted")
	}
	if _, err := trustedFile(path + "x"); err == nil {
		t.Error("missing file accepted")
	}
}
