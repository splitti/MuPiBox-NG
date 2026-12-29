package phone

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// What a phone needs to play to the box: audio (A2DP) and its keys (AVRCP).
// Everything else is refused, above all keyboards and mice.
var phoneServices = []string{uuidAudioSource, uuidAudioSink, "0000110c", "0000110d", "0000110e", "0000110f"}

var (
	escapes  = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	question = regexp.MustCompile(`\[agent\] ([^\r\n]*?)\s*\(yes/no\): ?`)
	service  = regexp.MustCompile(`^Authorize service ([0-9a-f]{8})-`)
)

// answers reads what bluetoothctl prints and answers BlueZ's questions.
type answers struct {
	buffer []byte
	ready  bool // bluetoothctl is the one BlueZ asks
}

func (a *answers) read(chunk []byte) (replies []string) {
	a.buffer = append(a.buffer, chunk...)
	for {
		text := escapes.ReplaceAll(a.buffer, nil)
		if bytes.Contains(text, []byte("Default agent request successful")) {
			a.ready = true
		}
		// bluetoothctl prints a question again after other messages. The
		// heading comes only once, so nothing is answered twice.
		heading := -1
		for _, h := range []string{"Request authorization", "Request confirmation", "Authorize service\n", "Authorize service\r"} {
			if i := bytes.Index(text, []byte(h)); i >= 0 && (heading < 0 || i < heading) {
				heading = i
			}
		}
		if heading < 0 {
			if len(text) > 4096 {
				text = text[len(text)-1024:]
			}
			a.buffer = slices.Clone(text)
			return replies
		}
		m := question.FindSubmatchIndex(text[heading:])
		if m == nil {
			a.buffer = slices.Clone(text[heading:])
			if len(a.buffer) > 4096 {
				a.buffer = nil // no question came; BlueZ gives up by itself
			}
			return replies
		}
		replies = append(replies, answer(string(text[heading+m[2]:heading+m[3]])))
		a.buffer = slices.Clone(text[heading+m[1]:])
	}
}

func answer(asked string) string {
	if strings.HasPrefix(asked, "Accept pairing") || strings.HasPrefix(asked, "Confirm passkey") {
		return "yes"
	}
	if m := service.FindStringSubmatch(asked); m != nil && slices.Contains(phoneServices, m[1]) {
		return "yes"
	}
	return "no"
}

// agent answers BlueZ while the box may be paired.
type agent struct {
	*child
	ready chan struct{}
}

func startAgent() (process, <-chan struct{}, error) {
	// The capability is an option because bluetoothctl registers an agent at
	// its start and then refuses another one. Without a wide line it cuts off
	// which service is asked for.
	cmd := exec.Command("bluetoothctl", "--agent", "NoInputNoOutput")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	c, err := startChild(cmd, "COLUMNS=500", "TERM=dumb")
	if err != nil {
		return nil, nil, err
	}
	a := agent{child: c, ready: make(chan struct{})}
	go a.talk(in, out)
	return a, a.ready, nil
}

func (a agent) talk(in io.WriteCloser, out io.Reader) {
	defer in.Close()
	var conversation answers
	asked, ready := false, false
	chunk := make([]byte, 4096)
	for {
		n, err := out.Read(chunk)
		if n > 0 {
			if !asked && bytes.Contains(append(slices.Clone(conversation.buffer), chunk[:n]...), []byte("Agent registered")) {
				asked = true
				_, _ = io.WriteString(in, "default-agent\n")
			}
			for _, reply := range conversation.read(chunk[:n]) {
				_, _ = io.WriteString(in, reply+"\n")
			}
			if conversation.ready && !ready {
				ready = true
				close(a.ready)
			}
		}
		if err != nil {
			return
		}
	}
}

// bluez changes something at BlueZ. All of it goes through busctl, which
// never starts a Bluetooth service that is switched off.
type bluez struct{ run tool }

func (b bluez) busctl(ctx context.Context, args ...string) ([]byte, error) {
	return b.run(ctx, "busctl", append([]string{"--system", "--auto-start=no", "--timeout=3", "--json=short"}, args...)...)
}

func (b bluez) state(ctx context.Context) (bluezState, error) {
	raw, err := b.busctl(ctx, "call", "org.bluez", "/", "org.freedesktop.DBus.ObjectManager", "GetManagedObjects")
	if err != nil {
		return bluezState{}, err
	}
	return parseObjects(raw)
}

func (b bluez) set(ctx context.Context, path, iface, name, kind, value string) error {
	_, err := b.busctl(ctx, "set-property", "org.bluez", path, "org.bluez."+iface, name, kind, value)
	return err
}

func (b bluez) player(ctx context.Context, path, method string) error {
	_, err := b.busctl(ctx, "call", "org.bluez", path, "org.bluez.MediaPlayer1", method)
	return err
}

func (b bluez) remove(ctx context.Context, adapter, path string) error {
	_, err := b.busctl(ctx, "call", "org.bluez", adapter, "org.bluez.Adapter1", "RemoveDevice", "o", path)
	return err
}

// visible lets phones find the box and pair. BlueZ ends the visibility by
// itself as well, should this program die.
func (b bluez) visible(ctx context.Context, adapter string, on bool, d time.Duration) error {
	if adapter == "" {
		return errors.New("no Bluetooth adapter")
	}
	if !on {
		return errors.Join(b.set(ctx, adapter, "Adapter1", "Discoverable", "b", "false"), b.set(ctx, adapter, "Adapter1", "Pairable", "b", "false"))
	}
	if err := b.set(ctx, adapter, "Adapter1", "DiscoverableTimeout", "u", itoa(int(d/time.Second))); err != nil {
		return err
	}
	if err := b.set(ctx, adapter, "Adapter1", "Pairable", "b", "true"); err != nil {
		return err
	}
	return b.set(ctx, adapter, "Adapter1", "Discoverable", "b", "true")
}
