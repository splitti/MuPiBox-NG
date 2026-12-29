// Package phone lets a phone, tablet or notebook play its sound through the
// box over Bluetooth. BlueZ and PipeWire do the audio; this package watches
// them, opens and closes the way to the speakers (gate.go), pairs devices for
// a limited time (pairing.go) and decides who plays (manager.go).
//
// WirePlumber leaves the sound of phones unconnected
// (deploy/wireplumber/wireplumber.conf.d/50-mupibox-phone.conf). It only
// becomes audible through the gate, whose volume is the volume of the box.
package phone

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

const (
	uuidAudioSource = "0000110a"
	uuidAudioSink   = "0000110b"
)

var addressPattern = regexp.MustCompile(`^(?:[0-9A-F]{2}:){5}[0-9A-F]{2}$`)

// ValidAddress reports whether s is a Bluetooth address as this package
// writes it.
func ValidAddress(s string) bool { return addressPattern.MatchString(s) }

// device is what BlueZ knows about one device.
type device struct {
	path      string
	address   string
	name      string
	paired    bool
	trusted   bool
	connected bool
	resolved  bool // its services are known
	source    bool // it can send audio
	sink      bool // it can play audio

	transport string // object path while it is set up to send audio
	streaming bool
	waiting   bool   // it sends, but nobody on the box listens
	player    string // object path, empty if the phone tells nothing
	status    string // playing, paused, stopped, ... or empty
	title     string
	artist    string
	album     string
	position  int64 // ms, -1 unknown
	duration  int64 // ms
	shuffle   string
	repeat    string
}

type bluezState struct {
	adapter      string // object path, empty without an adapter
	powered      bool
	discoverable bool
	devices      []device
}

func (s bluezState) find(address string) (device, bool) {
	i := slices.IndexFunc(s.devices, func(d device) bool { return d.address == address })
	if i < 0 {
		return device{}, false
	}
	return s.devices[i], true
}

type variant struct {
	Data json.RawMessage `json:"data"`
}

type properties map[string]variant

func (p properties) text(name string) string {
	var s string
	_ = json.Unmarshal(p[name].Data, &s)
	return strings.TrimSpace(s)
}

func (p properties) flag(name string) bool {
	var b bool
	_ = json.Unmarshal(p[name].Data, &b)
	return b
}

func (p properties) number(name string, missing int64) int64 {
	var n uint64
	if raw, ok := p[name]; !ok || json.Unmarshal(raw.Data, &n) != nil || n > 1<<40 {
		return missing
	}
	return int64(n)
}

// clean bounds what a foreign device says about itself.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return strings.TrimSpace(s)
}

// parseObjects reads the answer of BlueZ's GetManagedObjects as printed by
// busctl --json=short.
func parseObjects(raw []byte) (bluezState, error) {
	var reply struct {
		Data []map[string]map[string]properties `json:"data"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return bluezState{}, err
	}
	if len(reply.Data) != 1 {
		return bluezState{}, errors.New("unexpected answer of BlueZ")
	}
	objects := reply.Data[0]
	paths := make([]string, 0, len(objects))
	for path := range objects {
		paths = append(paths, path)
	}
	slices.Sort(paths) // a device comes before what belongs to it
	var s bluezState
	for _, path := range paths {
		if p, ok := objects[path]["org.bluez.Adapter1"]; ok && s.adapter == "" {
			s.adapter, s.powered, s.discoverable = path, p.flag("Powered"), p.flag("Discoverable")
		}
	}
	for _, path := range paths {
		if p, ok := objects[path]["org.bluez.Device1"]; ok {
			d := device{path: path, address: strings.ToUpper(p.text("Address")), name: clean(p.text("Alias")), paired: p.flag("Paired"),
				trusted: p.flag("Trusted"), connected: p.flag("Connected"), resolved: p.flag("ServicesResolved"), position: -1}
			var uuids []string
			_ = json.Unmarshal(p["UUIDs"].Data, &uuids)
			has := func(uuid string) bool {
				return slices.ContainsFunc(uuids, func(u string) bool { return strings.HasPrefix(strings.ToLower(u), uuid) })
			}
			d.source, d.sink = has(uuidAudioSource), has(uuidAudioSink)
			if ValidAddress(d.address) {
				s.devices = append(s.devices, d)
			}
			continue
		}
		i := slices.IndexFunc(s.devices, func(d device) bool { return strings.HasPrefix(path, d.path+"/") })
		if i < 0 {
			continue
		}
		d := &s.devices[i]
		// The box is the sink of this transport; for headphones it is the source.
		if p, ok := objects[path]["org.bluez.MediaTransport1"]; ok && strings.HasPrefix(strings.ToLower(p.text("UUID")), uuidAudioSink) {
			d.transport = path
			state := p.text("State")
			// pending: the phone sends, but nobody on the box listens yet.
			d.waiting = state == "pending"
			d.streaming = state == "active" || d.waiting
		}
		if p, ok := objects[path]["org.bluez.MediaPlayer1"]; ok && d.player == "" {
			d.player = path
			d.status, d.shuffle, d.repeat = p.text("Status"), p.text("Shuffle"), p.text("Repeat")
			d.position = p.number("Position", -1)
			var track properties
			_ = json.Unmarshal(p["Track"].Data, &track)
			d.title, d.artist, d.album = clean(track.text("Title")), clean(track.text("Artist")), clean(track.text("Album"))
			d.duration = track.number("Duration", 0)
		}
	}
	return s, nil
}
