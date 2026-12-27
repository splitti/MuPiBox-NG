package qtguest

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestPageHosts(t *testing.T) {
	for address, want := range map[string][]string{
		"https://klexikon.zum.de/wiki/Elefant": {"klexikon.zum.de", "www.klexikon.zum.de"},
		"https://WWW.KiKA.de:443/":             {"www.kika.de", "kika.de"},
	} {
		if got, err := PageHosts(address); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v", address, got, err)
		}
	}
	for _, address := range []string{"http://192.168.178.10:8123/", "http://kika.de/", "https://192.168.178.1/", "https://nas.local/", "https://localhost/",
		"https://kika.de:8443/", (&url.URL{Scheme: "https", User: url.UserPassword("a", "b"), Host: "kika.de", Path: "/"}).String(), "javascript:alert(1)", "file:///etc/passwd", "https:kika.de", "https://[::1]/", "https://0x7f000001/", ""} {
		if got, err := PageHosts(address); err == nil {
			t.Errorf("%s accepted: %v", address, got)
		}
	}
}

func TestLinkPageCheck(t *testing.T) {
	good := LinkPage{URL: "https://www.kika.de/", PageHosts: []string{"www.kika.de", "kika.de"}, Language: "de"}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*LinkPage){
		"more hosts": func(p *LinkPage) { p.PageHosts = append(p.PageHosts, "evil.org") },
		"no hosts":   func(p *LinkPage) { p.PageHosts = nil },
		"language":   func(p *LinkPage) { p.Language = "de\"" },
		"long":       func(p *LinkPage) { p.URL += strings.Repeat("a", 1100) },
	} {
		p := good
		p.PageHosts = slices.Clone(good.PageHosts)
		change(&p)
		if p.Check() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if LinksDisplay("../x") != "" || LinksProxy(strings.Repeat("a", 31)) != "" || LinksDisplay(strings.Repeat("a", 32)) == LinksProxy(strings.Repeat("a", 32)) {
		t.Error("socket names")
	}
}
