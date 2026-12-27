package main

// The lab runs complete orders against a local CA (Pebble), local name
// servers and imitations of the DNS providers' interfaces. lab.sh starts it in
// a network namespace that has nothing but loopback, so a request to the real
// world cannot leave the machine and would fail the test.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-acme/lego/v5/challenge"
	"github.com/go-acme/lego/v5/lego"
	legolog "github.com/go-acme/lego/v5/log"
	"github.com/go-acme/lego/v5/registration"
	"github.com/miekg/dns"
	"github.com/pquerna/otp/totp"
)

const foreign = "keep-me" // an existing TXT record of somebody else

type lab struct {
	t      *testing.T
	mu     sync.Mutex
	zones  []string
	txt    map[string][]string // fqdn with final dot -> values
	cname  map[string]string
	log    []string // written and removed records
	calls  []string // API hosts asked
	refuse bool     // providers answer "wrong credentials"
	hidden bool     // name servers do not show new records
}

// change alters the lab between two runs.
func (l *lab) change(f func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f()
	l.log, l.calls = nil, nil
}

func (l *lab) alias(target string) {
	l.change(func() { l.cname["_acme-challenge.mupibox.example.org."] = target })
}

func (l *lab) zoneOf(name string) string {
	best := ""
	for _, z := range l.zones {
		if (name == z || strings.HasSuffix(name, "."+z)) && len(z) > len(best) {
			best = z
		}
	}
	return best
}

func (l *lab) ServeDNS(w dns.ResponseWriter, q *dns.Msg) {
	l.mu.Lock()
	defer l.mu.Unlock()
	m := new(dns.Msg)
	m.SetReply(q)
	m.Authoritative = true
	name, kind := strings.ToLower(q.Question[0].Name), q.Question[0].Qtype
	head := func(n string, t uint16) dns.RR_Header {
		return dns.RR_Header{Name: n, Rrtype: t, Class: dns.ClassINET, Ttl: 1}
	}
	if target := l.cname[name]; target != "" {
		m.Answer = append(m.Answer, &dns.CNAME{Hdr: head(name, dns.TypeCNAME), Target: target})
		name = target
	}
	zone := l.zoneOf(name)
	switch {
	case name == "ns.lab." && kind == dns.TypeA:
		m.Answer = append(m.Answer, &dns.A{Hdr: head(name, kind), A: net.IPv4(127, 0, 0, 1)})
	case kind == dns.TypeTXT:
		for _, v := range l.txt[name] {
			if !l.hidden || v == foreign {
				m.Answer = append(m.Answer, &dns.TXT{Hdr: head(name, kind), Txt: []string{v}})
			}
		}
	case kind == dns.TypeNS && name == zone:
		m.Answer = append(m.Answer, &dns.NS{Hdr: head(name, kind), Ns: "ns.lab."})
	case kind == dns.TypeSOA && name == zone:
		m.Answer = append(m.Answer, &dns.SOA{Hdr: head(name, kind), Ns: "ns.lab.", Mbox: "x.lab.", Serial: 1, Refresh: 1, Retry: 1, Expire: 1, Minttl: 1})
	case zone == "":
		m.Rcode = dns.RcodeNameError
	}
	_ = w.WriteMsg(m)
}

func (l *lab) add(name, value string) {
	name = strings.TrimSuffix(name, ".") + "."
	l.txt[name] = append(l.txt[name], value)
	l.log = append(l.log, "+"+name)
}

func (l *lab) remove(name, value string) bool {
	name = strings.TrimSuffix(name, ".") + "."
	i := slices.Index(l.txt[name], value)
	if i < 0 {
		return false
	}
	l.txt[name] = slices.Delete(l.txt[name], i, i+1)
	l.log = append(l.log, "-"+name)
	return true
}

// RoundTrip replaces http.DefaultTransport for all providers.
func (l *lab) RoundTrip(r *http.Request) (*http.Response, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	body := []byte{}
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	l.calls = append(l.calls, r.URL.Host)
	answer := func(code int, contentType, text string) (*http.Response, error) {
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(text)), ContentLength: int64(len(text)), Request: r, ProtoMajor: 1, ProtoMinor: 1}, nil
	}
	asJSON := func(code int, value any) (*http.Response, error) {
		raw, _ := json.Marshal(value)
		return answer(code, "application/json", string(raw))
	}
	type object = map[string]any
	if r.URL.Host == "api.domrobot.com" {
		return answer(200, "text/xml", l.inwx(body))
	}
	want := map[string]string{"desec.io": "Token secret-token", "api.cloudflare.com": "Bearer secret-token", "api.hetzner.cloud": "Bearer secret-token", "api.netcup.com": "Bearer secret-token"}[r.URL.Host]
	if want == "" {
		return nil, fmt.Errorf("the lab does not know %s", r.URL.Host)
	}
	if l.refuse || r.Header.Get("Authorization") != want {
		return asJSON(401, object{"detail": "bad " + r.Header.Get("Authorization"), "errors": []object{{"code": 9109, "message": "bad token"}}, "error": object{"code": "unauthorized", "message": "bad token"}})
	}
	path := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch r.URL.Host {
	case "desec.io": // api v1 domains <zone> rrsets [<sub> TXT]
		if len(path) == 3 {
			if zone := l.zoneOf(r.URL.Query().Get("owns_qname") + "."); zone != "" {
				return asJSON(200, []object{{"name": strings.TrimSuffix(zone, ".")}})
			}
			return asJSON(200, []object{})
		}
		var set struct {
			SubName string   `json:"subname"`
			Records []string `json:"records"`
		}
		_ = json.Unmarshal(body, &set)
		if len(path) > 5 {
			set.SubName = path[5]
		}
		name := set.SubName + "." + path[3] + "."
		if r.Method == http.MethodGet {
			if len(l.txt[name]) == 0 {
				return asJSON(404, object{"detail": "Not found."})
			}
		} else {
			var next []string
			for _, v := range set.Records {
				next = append(next, strings.Trim(v, `"`))
			}
			for _, v := range slices.Clone(l.txt[name]) {
				if !slices.Contains(next, v) {
					l.remove(name, v)
				}
			}
			for _, v := range next {
				if !slices.Contains(l.txt[name], v) {
					l.add(name, v)
				}
			}
			if len(next) == 0 {
				return answer(204, "", "")
			}
		}
		quoted := []string{}
		for _, v := range l.txt[name] {
			quoted = append(quoted, `"`+v+`"`)
		}
		code := 200
		if r.Method == http.MethodPost {
			code = 201
		}
		return asJSON(code, object{"domain": path[3], "subname": set.SubName, "type": "TXT", "records": quoted, "ttl": 3600})
	case "api.cloudflare.com": // client v4 zones [<id> dns_records [<id>]]
		switch {
		case r.Method == http.MethodGet:
			return asJSON(200, object{"success": true, "result": []object{{"id": strings.TrimSuffix(l.zoneOf(r.URL.Query().Get("name")+"."), "."), "name": r.URL.Query().Get("name")}}})
		case r.Method == http.MethodPost:
			var rec struct{ Name, Content string }
			_ = json.Unmarshal(body, &rec)
			value := strings.Trim(rec.Content, `"`)
			l.add(rec.Name, value)
			return asJSON(200, object{"success": true, "result": object{"id": rec.Name + "=" + value}})
		}
		name, value, _ := strings.Cut(path[len(path)-1], "=")
		l.remove(name, value)
		return asJSON(200, object{"success": true, "result": object{}})
	case "api.hetzner.cloud": // v1 zones <zone> rrsets <sub> TXT actions <verb>
		if path[1] == "actions" {
			return asJSON(200, object{"action": object{"id": 1, "status": "success"}})
		}
		var set struct{ Records []struct{ Value string } }
		_ = json.Unmarshal(body, &set)
		for _, rec := range set.Records {
			value := strings.Trim(rec.Value, `"`)
			if path[7] == "add_records" {
				l.add(path[4]+"."+path[2], value)
			} else {
				l.remove(path[4]+"."+path[2], value)
			}
		}
		return asJSON(201, object{"action": object{"id": 1, "status": "running"}})
	default: // netcup: v1 domain [1 acme challenge [<scope> <value>]]
		if len(path) == 2 {
			found := []object{}
			if name := r.URL.Query().Get("fqdn"); l.zoneOf(name+".") == name+"." {
				found = append(found, object{"id": 1, "fqdn": name, "isDnsManaged": true})
			}
			return asJSON(200, object{"success": true, "result": found})
		}
		if r.Method == http.MethodPost {
			var rec struct{ Scope, Value string }
			_ = json.Unmarshal(body, &rec)
			l.add("_acme-challenge."+rec.Scope+".example.org", rec.Value)
			return asJSON(200, object{"success": true, "result": []object{{"scope": rec.Scope}}})
		}
		l.remove("_acme-challenge."+path[5]+".example.org", path[6])
		return asJSON(200, object{"success": true})
	}
}

// inwx speaks just enough XML-RPC, two-factor login included.
func (l *lab) inwx(body []byte) string {
	var call struct {
		Method string `xml:"methodName"`
		Args   []struct {
			Name  string `xml:"name"`
			Value struct {
				Text   string `xml:",chardata"`
				String string `xml:"string"`
			} `xml:"value"`
		} `xml:"params>param>value>struct>member"`
	}
	_ = xml.Unmarshal(body, &call)
	arg := map[string]string{}
	for _, a := range call.Args {
		arg[a.Name] = a.Value.String
	}
	reply := func(code int, message, data string) string {
		return fmt.Sprintf(`<?xml version="1.0"?><methodResponse><params><param><value><struct><member><name>code</name><value><int>%d</int></value></member><member><name>msg</name><value><string>%s</string></value></member><member><name>resData</name><value><struct>%s</struct></value></member></struct></value></param></params></methodResponse>`, code, message, data)
	}
	text := func(name, value string) string {
		return "<member><name>" + name + "</name><value><string>" + value + "</string></value></member>"
	}
	switch call.Method {
	case "account.login":
		if l.refuse || arg["user"] != "box" || arg["pass"] != "secret-pass" {
			return reply(2200, "Authentication error for secret-pass", "")
		}
		return reply(1000, "ok", text("tfa", "GOOGLE-AUTH"))
	case "account.unlock":
		if !totp.Validate(arg["tan"], "JBSWY3DPEHPK3PXP") {
			return reply(2200, "wrong code", "")
		}
	case "nameserver.createRecord":
		if arg["domain"] != "example.org" || arg["type"] != "TXT" {
			return reply(2303, "no such zone", "")
		}
		l.add(arg["name"], arg["content"])
		return reply(1000, "ok", text("id", "7"))
	case "nameserver.info":
		var records strings.Builder
		for _, v := range l.txt[arg["name"]+"."] {
			records.WriteString("<value><struct>" + text("id", arg["name"]+"="+v) + text("name", arg["name"]) + text("type", "TXT") + text("content", v) + "</struct></value>")
		}
		return reply(1000, "ok", "<member><name>record</name><value><array><data>"+records.String()+"</data></array></value></member>")
	case "nameserver.deleteRecord":
		name, value, _ := strings.Cut(arg["id"], "=")
		l.remove(name, value)
	}
	return reply(1000, "ok", "")
}

type quick struct{ challenge.Provider }

func (quick) Timeout() (time.Duration, time.Duration) { return 6 * time.Second, 200 * time.Millisecond }

func newLab(t *testing.T) *lab {
	pebble, source := os.Getenv("MUPIBOX_ACME_PEBBLE"), os.Getenv("MUPIBOX_ACME_PEBBLE_SOURCE")
	if pebble == "" {
		t.Skip("run lab.sh for complete orders against a local CA")
	}
	if links, err := net.Interfaces(); err != nil || len(links) != 1 {
		t.Fatalf("refusing to run with a real network: %v %v", links, err)
	}
	l := &lab{t: t, zones: []string{"example.org.", "family.example.net.", "lab."}, cname: map[string]string{}, txt: map[string][]string{
		"_acme-challenge.mupibox.example.org.":                    {foreign},
		"_acme-challenge.mupibox-example-org.family.example.net.": {foreign},
	}}
	for _, network := range []string{"udp", "tcp"} {
		ready := make(chan struct{})
		s := &dns.Server{Addr: "127.0.0.1:53", Net: network, Handler: l, NotifyStartedFunc: func() { close(ready) }}
		go func() { _ = s.ListenAndServe() }()
		<-ready
		t.Cleanup(func() { _ = s.Shutdown() })
	}
	// Without this Pebble picks 6-day certificates and old authorisations at random.
	var conf map[string]map[string]any
	if raw, err := os.ReadFile(filepath.Join(source, "test/config/pebble-config.json")); err != nil || json.Unmarshal(raw, &conf) != nil {
		t.Fatal("unexpected Pebble configuration")
	}
	conf["pebble"]["profiles"] = map[string]any{"default": map[string]any{"description": "90 days", "validityPeriod": 90 * 24 * 3600}}
	confPath := filepath.Join(t.TempDir(), "pebble.json")
	if err := writeJSON(confPath, conf, 0o600, -1); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(pebble, "-config", confPath, "-dnsserver", "127.0.0.1:53")
	cmd.Dir, cmd.Env = source, append(os.Environ(), "PEBBLE_VA_NOSLEEP=1", "PEBBLE_AUTHZREUSE=0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	pool := x509.NewCertPool()
	raw, _ := os.ReadFile(filepath.Join(source, "test/certs/pebble.minica.pem"))
	pool.AppendCertsFromPEM(raw)
	ca := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	var root []byte
	for range 100 {
		if r, err := ca.Get("https://localhost:15000/roots/0"); err == nil {
			root, _ = io.ReadAll(r.Body)
			_ = r.Body.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(root) {
		t.Fatal("Pebble did not start")
	}
	legolog.SetDefault(slog.New(slog.DiscardHandler))
	oldTransport, oldConfig, oldDirectories, oldProvider, oldRoots, oldGroup := http.DefaultTransport, clientConfig, directories, newProvider, publicRoots, webGroup
	t.Cleanup(func() {
		http.DefaultTransport, clientConfig, directories, newProvider, publicRoots, webGroup = oldTransport, oldConfig, oldDirectories, oldProvider, oldRoots, oldGroup
	})
	http.DefaultTransport, publicRoots, webGroup = l, roots, func() (int, error) { return os.Getgid(), nil }
	directories = map[string]string{"staging": "https://localhost:14000/dir", "production": "https://localhost:14000/dir"}
	clientConfig = func(user registration.User) *lego.Config {
		c := lego.NewConfig(user)
		c.HTTPClient = ca
		return c
	}
	newProvider = func(c config) (challenge.Provider, error) {
		p, err := oldProvider(c)
		return quick{p}, err
	}
	return l
}

type box struct {
	t                    *testing.T
	state, out, settings string
}

func newBox(t *testing.T) box {
	dir := t.TempDir()
	b := box{t, filepath.Join(dir, "state"), filepath.Join(dir, "tls"), filepath.Join(dir, "config.json")}
	if err := os.Mkdir(b.state, 0o700); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b box) run(ctx context.Context, mode string, c config, now time.Time) status {
	b.t.Helper()
	if err := writeJSON(b.settings, c, 0o600, -1); err != nil {
		b.t.Fatal(err)
	}
	if err := run(ctx, mode, b.settings, b.state, now); err != nil {
		b.t.Fatal(err)
	}
	if real := time.Now(); now.Before(real) {
		now = real // Pebble, unlike Let's Encrypt, does not backdate
	}
	if err := publish(b.settings, b.state, b.out, now); err != nil {
		b.t.Fatal(err)
	}
	var s status
	if err := readJSON(filepath.Join(b.out, "status.json"), &s); err != nil {
		b.t.Fatal(err)
	}
	return s
}

func settings(provider string) config {
	c := config{Enabled: true, FQDN: "mupibox.example.org", Provider: provider, TermsAccepted: true, Revision: "r1", Credentials: map[string]string{"token": "secret-token"}}
	if provider == "inwx" {
		c.Credentials = map[string]string{"username": "box", "password": "secret-pass", "totp_secret": "JBSWY3DPEHPK3PXP"}
	}
	return c
}

func TestLabCompleteOrders(t *testing.T) {
	l := newLab(t)
	for _, name := range []string{"inwx", "desec", "cloudflare", "hetzner", "netcup", "delegated"} {
		t.Run(name, func(t *testing.T) {
			l.alias("")
			c, record := settings(name), "_acme-challenge.mupibox.example.org."
			if name == "delegated" {
				c, record = settings("desec"), "_acme-challenge.mupibox-example-org.family.example.net."
				c.DelegateZone = "family.example.net"
				l.alias(record)
			}
			b := newBox(t)
			s := b.run(t.Context(), "test", c, time.Now())
			if s.Test == nil || !s.Test.OK || s.Test.Revision != "r1" || s.Live != nil || s.Issue != nil {
				t.Fatalf("test run: %+v %+v", s, s.Test)
			}
			s = b.run(t.Context(), "issue", c, time.Now())
			if s.Issue == nil || !s.Issue.OK || s.Live == nil || s.Live.FQDN != c.FQDN {
				t.Fatalf("issue: %+v %+v", s, s.Issue)
			}
			if got := strings.Join(l.log, " "); got != "+"+record+" -"+record+" +"+record+" -"+record {
				t.Errorf("records: %s", got)
			}
			for name, values := range l.txt {
				if len(values) != 1 && strings.HasPrefix(name, "_acme") || len(values) > 0 && values[0] != foreign {
					t.Errorf("%s holds %v", name, values)
				}
			}
			pem := filepath.Join(b.out, pairFile)
			if _, err := tls.LoadX509KeyPair(pem, pem); err != nil {
				t.Error(err)
			}
			if info, _ := os.Stat(pem); info.Mode().Perm() != 0o640 {
				t.Errorf("mode %v", info.Mode())
			}
			// Weeks later nothing happens, near the end it is renewed.
			before, calls := s.Live.NotAfter, len(l.calls)
			if s = b.run(t.Context(), "auto", c, time.Now().Add(20*24*time.Hour)); s.Live.NotAfter != before || len(l.calls) != calls {
				t.Error("renewed too early")
			}
			if name == "desec" {
				old, _ := os.ReadFile(pem)
				b.run(t.Context(), "auto", c, time.Now().Add(61*24*time.Hour))
				if renewed, _ := os.ReadFile(pem); string(renewed) == string(old) || len(l.calls) == calls {
					t.Error("not renewed in the last third")
				}
			}
		})
	}
}

// The timer and the administrator start the unit at the same moment.
func TestLabTwoRunsOneOrder(t *testing.T) {
	l := newLab(t)
	b, c := newBox(t), settings("cloudflare")
	// With an account but no certificate both have something to order.
	if s := b.run(t.Context(), "issue", c, time.Now()); s.Live == nil {
		t.Fatalf("%+v", s.Issue)
	}
	for _, name := range []string{pairFile, resultFile} {
		if err := os.Remove(filepath.Join(b.state, name)); err != nil {
			t.Fatal(err)
		}
	}
	l.change(func() {})
	var wg sync.WaitGroup
	for _, mode := range []string{"issue", "auto"} {
		wg.Go(func() {
			if err := run(t.Context(), mode, b.settings, b.state, time.Now()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var r result
	if err := readJSON(filepath.Join(b.state, resultFile), &r); err != nil || r.Issue == nil || !r.Issue.OK {
		t.Fatalf("%+v %v", r.Issue, err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := strings.Count(strings.Join(l.log, " "), "+"); n != 1 {
		t.Errorf("%d records written for one certificate", n)
	}
}

func TestLabRefusals(t *testing.T) {
	l := newLab(t)
	never := func(t *testing.T, s status, code string) {
		t.Helper()
		if s.Issue == nil || s.Issue.OK || s.Issue.Code != code || s.Live != nil {
			t.Fatalf("want %s: %+v", code, s.Issue)
		}
		if raw, _ := json.Marshal(s); strings.Contains(string(raw), "secret-") || strings.Contains(string(raw), "JBSWY") {
			t.Fatalf("credentials in the status: %s", raw)
		}
	}
	for _, provider := range []string{"inwx", "desec", "cloudflare", "hetzner", "netcup"} {
		t.Run("credentials "+provider, func(t *testing.T) {
			l.change(func() { l.refuse = true })
			defer l.change(func() { l.refuse = false })
			never(t, newBox(t).run(t.Context(), "issue", settings(provider), time.Now()), codeProvider)
			if l.log != nil {
				t.Error(l.log)
			}
		})
	}
	t.Run("delegation missing", func(t *testing.T) {
		c := settings("desec")
		c.DelegateZone = "family.example.net"
		l.alias("")
		never(t, newBox(t).run(t.Context(), "issue", c, time.Now()), codeCNAME)
		if l.log != nil {
			t.Error(l.log)
		}
	})
	t.Run("delegation unexpected", func(t *testing.T) {
		// Somebody answers for the name and leads to another record.
		l.alias("www.example.org.")
		defer l.alias("")
		never(t, newBox(t).run(t.Context(), "issue", settings("desec"), time.Now()), codeCNAME)
		if l.log != nil {
			t.Error(l.log)
		}
	})
	t.Run("never visible", func(t *testing.T) {
		l.change(func() { l.hidden = true })
		defer l.change(func() { l.hidden = false })
		never(t, newBox(t).run(t.Context(), "issue", settings("desec"), time.Now()), codePropagation)
		if len(l.log) != 2 {
			t.Errorf("not cleaned up: %v", l.log)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		l.change(func() { l.hidden = true })
		defer l.change(func() { l.hidden = false })
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(1500*time.Millisecond, cancel)
		start := time.Now()
		s := newBox(t).run(ctx, "issue", settings("cloudflare"), time.Now())
		if s.Issue == nil || s.Issue.OK || s.Issue.Code != codeInterrupted || len(l.log) != 2 || time.Since(start) > 5*time.Second {
			t.Errorf("%+v %v after %s", s.Issue, l.log, time.Since(start))
		}
	})
	t.Run("no provider reachable", func(t *testing.T) {
		b, old := newBox(t), http.DefaultTransport
		http.DefaultTransport = &http.Transport{}
		defer func() { http.DefaultTransport = old }()
		never(t, b.run(t.Context(), "issue", settings("cloudflare"), time.Now()), codeNetwork)
	})
}
