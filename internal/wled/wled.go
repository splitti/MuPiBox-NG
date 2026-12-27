// Package wled talks to WLED light controllers over their local JSON API
// (https://kno.wled.ge/interfaces/json-api/). Only private addresses of the
// local network are contacted.
package wled

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grandcat/zeroconf"
)

const maxReply = 256 << 10

// Command changes only the fields that are set.
type Command struct {
	On         *bool
	Brightness int // 1-255, 0 leaves it
	Preset     int // 1-250, 0 leaves it
	Color      *[3]uint8
	Effect     *int
}

// MarshalJSON writes the WLED state object.
func (c Command) MarshalJSON() ([]byte, error) {
	out := map[string]any{}
	if c.On != nil {
		out["on"] = *c.On
	}
	if c.Brightness > 0 {
		out["bri"] = c.Brightness
	}
	if c.Preset > 0 {
		out["ps"] = c.Preset
	}
	seg := map[string]any{}
	if c.Color != nil {
		seg["col"] = [][]int{{int(c.Color[0]), int(c.Color[1]), int(c.Color[2])}}
	}
	if c.Effect != nil {
		seg["fx"] = *c.Effect
	}
	// The object form reaches the selected segments; a list without IDs
	// would only change the first one.
	if len(seg) > 0 {
		out["seg"] = seg
	}
	return json.Marshal(out)
}

func (c Command) Validate() error {
	if c.Brightness < 0 || c.Brightness > 255 || c.Preset < 0 || c.Preset > 250 || (c.Effect != nil && (*c.Effect < 0 || *c.Effect > 255)) {
		return errors.New("WLED value out of range")
	}
	if c.On == nil && c.Brightness == 0 && c.Preset == 0 && c.Color == nil && c.Effect == nil {
		return errors.New("empty WLED command")
	}
	return nil
}

type Preset struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Status is what a controller says about itself.
type Status struct {
	Name       string   `json:"name"`
	MAC        string   `json:"mac"`
	Version    string   `json:"version"`
	On         bool     `json:"on"`
	Brightness int      `json:"brightness"`
	Preset     int      `json:"preset"`
	Effects    []string `json:"effects,omitempty"`
	Presets    []Preset `json:"presets,omitempty"`
}

// Allowed tells which addresses are local. Tests, which only have the loopback
// address, replace it; the product never does.
var Allowed = func(ip net.IP) bool { return ip.IsPrivate() }

// ParseAddress accepts a private IP address with an optional port.
func ParseAddress(address string) (string, error) {
	if strings.HasPrefix(address, serialPrefix) {
		if _, ok := parseSerial(address); !ok {
			return "", errors.New("only USB serial ports are allowed")
		}
		return address, nil
	}
	host, port := address, "80"
	if h, p, err := net.SplitHostPort(address); err == nil {
		host, port = h, p
	}
	ip := net.ParseIP(host)
	if ip == nil || !Allowed(ip) {
		return "", errors.New("WLED needs a private IP address of the local network")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", errors.New("invalid port")
	}
	return net.JoinHostPort(ip.String(), port), nil
}

var client = &http.Client{
	Timeout:       3 * time.Second,
	Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") },
}

func call(ctx context.Context, address, method, path string, body, out any) error {
	host, err := ParseAddress(address)
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+host+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return errors.New("WLED device not reachable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("WLED device answered %d", res.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, maxReply)).Decode(out); err != nil {
		return errors.New("unexpected answer, not a WLED device")
	}
	return nil
}

// Send applies a command.
func Send(ctx context.Context, address string, c Command) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if path, ok := parseSerial(address); ok {
		return serialCall(ctx, path, c, nil)
	}
	return call(ctx, address, http.MethodPost, "/json/state", c, nil)
}

// Read asks a controller for its state, effects and presets.
func Read(ctx context.Context, address string) (Status, error) {
	var reply struct {
		State struct {
			On  bool `json:"on"`
			Bri int  `json:"bri"`
			PS  int  `json:"ps"`
		} `json:"state"`
		Info struct {
			Brand string `json:"brand"`
			Name  string `json:"name"`
			MAC   string `json:"mac"`
			Ver   string `json:"ver"`
		} `json:"info"`
		Effects []string `json:"effects"`
	}
	// Over serial there are no effect names and presets; presets work by
	// number.
	path, serial := parseSerial(address)
	var err error
	if serial {
		err = serialCall(ctx, path, map[string]bool{"v": true}, &reply)
	} else {
		err = call(ctx, address, http.MethodGet, "/json", nil, &reply)
	}
	if err != nil {
		return Status{}, err
	}
	if reply.Info.Brand != "WLED" || reply.Info.MAC == "" {
		return Status{}, errors.New("not a WLED device")
	}
	s := Status{Name: clip(reply.Info.Name), MAC: clip(reply.Info.MAC), Version: clip(reply.Info.Ver), On: reply.State.On, Brightness: reply.State.Bri, Preset: reply.State.PS}
	for _, name := range reply.Effects {
		if len(s.Effects) == 256 {
			break
		}
		s.Effects = append(s.Effects, clip(name))
	}
	// The preset file is how WLED stores them; without it presets still work
	// by number.
	presets := map[string]struct {
		N string `json:"n"`
	}{}
	if !serial && call(ctx, address, http.MethodGet, "/presets.json", nil, &presets) == nil {
		for key, p := range presets {
			if id, err := strconv.Atoi(key); err == nil && id >= 1 && id <= 250 && p.N != "" {
				s.Presets = append(s.Presets, Preset{ID: id, Name: clip(p.N)})
			}
		}
		sort.Slice(s.Presets, func(i, j int) bool { return s.Presets[i].ID < s.Presets[j].ID })
	}
	return s, nil
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 64 {
		return string(r[:64])
	}
	return s
}

// Discover lists addresses that answer to the WLED service name on the local
// network. It runs only when a parent asks for it.
func Discover(ctx context.Context) ([]string, error) {
	resolver, err := zeroconf.NewResolver(nil)
	if err != nil {
		return nil, err
	}
	entries := make(chan *zeroconf.ServiceEntry, 32)
	if err = resolver.Browse(ctx, "_wled._tcp", "local.", entries); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := []string{}
	for {
		select {
		case <-ctx.Done():
			return out, nil
		case entry, ok := <-entries:
			if !ok {
				return out, nil
			}
			for _, ip := range entry.AddrIPv4 {
				if address, err := ParseAddress(net.JoinHostPort(ip.String(), strconv.Itoa(entry.Port))); err == nil && !seen[address] && len(out) < 32 {
					seen[address] = true
					out = append(out, address)
				}
			}
		}
	}
}
