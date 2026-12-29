package phone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	busNode      = "mupibox_audio_bus"
	gateInNode   = "mupibox_phone_in"
	gateOutNode  = "mupibox_phone_stream"
	gateWait     = 4 * time.Second
	toolTimeout  = 4 * time.Second
	maxToolReply = 8 << 20
)

func itoa(n int) string { return strconv.Itoa(n) }

// tool runs one short command and returns what it printed.
type tool func(ctx context.Context, name string, args ...string) ([]byte, error)

func runTool(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if len(out) > maxToolReply {
		return nil, errors.New(name + ": answer too long")
	}
	if err != nil {
		return out, fmt.Errorf("%s: %w", name, err)
	}
	return out, nil
}

// process is a running helper.
type process interface {
	Stop() // ends it and waits
	Done() <-chan struct{}
}

type child struct {
	cmd  *exec.Cmd
	done chan struct{}
	once sync.Once
}

// startChild runs a helper that must not outlive the server.
func startChild(cmd *exec.Cmd, env ...string) (*child, error) {
	cmd.Env = append(append(os.Environ(), "LC_ALL=C"), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &child{cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(c.done)
	}()
	return c, nil
}

func (c *child) Done() <-chan struct{} { return c.done }

func (c *child) Stop() {
	c.once.Do(func() { _ = c.cmd.Process.Kill() })
	<-c.done
}

// gate is the only way from a phone to the speakers: a PipeWire stream with
// the volume of the box between the phone and the audio bus. It is opened by
// connecting the phone to it after the volume is set, and closed by ending the
// stream, so an error leaves silence and never a loud phone.
type gate struct {
	run   tool
	start func() (process, error)

	mu     sync.Mutex
	proc   process
	node   int
	volume int
}

func startLoopback() (process, error) {
	return startChild(exec.Command("pw-loopback", "-n", "mupibox_phone",
		"-i", "{ node.name="+gateInNode+" node.autoconnect=false audio.position=[ FL FR ] }",
		"-o", "{ node.name="+gateOutNode+" node.description=\"MuPiBox Phone\" target.object="+busNode+" node.dont-fallback=true node.linger=true audio.position=[ FL FR ] }"))
}

type graphObject struct {
	ID   int    `json:"id"`
	Type string `json:"type"`
	Info struct {
		Direction string         `json:"direction"`
		Props     map[string]any `json:"props"`
	} `json:"info"`
}

type graph []graphObject

func (g *gate) graph(ctx context.Context) (graph, error) {
	raw, err := g.run(ctx, "pw-dump")
	if err != nil {
		return nil, err
	}
	var objects graph
	if err := json.Unmarshal(raw, &objects); err != nil {
		return nil, err
	}
	return objects, nil
}

func (o graphObject) prop(name string) string {
	s, _ := o.Info.Props[name].(string)
	return s
}

func (o graphObject) number(name string) int {
	switch v := o.Info.Props[name].(type) {
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	}
	return -1
}

func (g graph) node(match func(name string) bool) int {
	for _, o := range g {
		if strings.HasSuffix(o.Type, ":Node") && match(o.prop("node.name")) {
			return o.ID
		}
	}
	return 0
}

// ports maps the channels of one side of a node to port IDs.
func (g graph) ports(node int, direction string) map[string]int {
	out := map[string]int{}
	for _, o := range g {
		if strings.HasSuffix(o.Type, ":Port") && o.Info.Direction == direction && o.number("node.id") == node {
			out[o.prop("audio.channel")] = o.ID
		}
	}
	return out
}

func phoneNode(address string) func(string) bool {
	prefix := "bluez_input." + strings.ReplaceAll(address, ":", "_")
	return func(name string) bool { return name == prefix || strings.HasPrefix(name, prefix+".") }
}

// Open lets the phone be heard at the given volume of the box.
func (g *gate) Open(ctx context.Context, address string, volume int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closeLocked()
	proc, err := g.start()
	if err != nil {
		return err
	}
	g.proc = proc
	if err := g.connectLocked(ctx, address, volume); err != nil {
		g.closeLocked()
		return err
	}
	return nil
}

func (g *gate) connectLocked(ctx context.Context, address string, volume int) error {
	ctx, cancel := context.WithTimeout(ctx, gateWait)
	defer cancel()
	for {
		select {
		case <-g.proc.Done():
			return errors.New("the phone stream ended at once")
		case <-ctx.Done():
			return errors.New("the phone or the audio bus did not appear")
		case <-time.After(100 * time.Millisecond):
		}
		dump, err := g.graph(ctx)
		if err != nil {
			continue
		}
		phone := dump.node(phoneNode(address))
		in := dump.node(func(name string) bool { return name == gateInNode })
		out := dump.node(func(name string) bool { return name == gateOutNode })
		if phone == 0 || in == 0 || out == 0 {
			continue
		}
		from, to := dump.ports(phone, "output"), dump.ports(in, "input")
		if len(from) == 0 || to["FL"] == 0 || to["FR"] == 0 {
			continue
		}
		if err := g.setVolumeLocked(ctx, out, volume); err != nil {
			return err
		}
		links := [][2]int{}
		if mono, ok := from["MONO"]; ok {
			links = append(links, [2]int{mono, to["FL"]}, [2]int{mono, to["FR"]})
		} else {
			for _, channel := range []string{"FL", "FR"} {
				if from[channel] != 0 {
					links = append(links, [2]int{from[channel], to[channel]})
				}
			}
		}
		if len(links) != 2 {
			return errors.New("the phone sends unknown channels")
		}
		for _, link := range links {
			if _, err := g.run(ctx, "pw-link", itoa(link[0]), itoa(link[1])); err != nil {
				return err
			}
		}
		g.node = out
		return nil
	}
}

func (g *gate) setVolumeLocked(ctx context.Context, node, volume int) error {
	volume = min(max(volume, 0), 100)
	if _, err := g.run(ctx, "wpctl", "set-volume", itoa(node), fmt.Sprintf("%.2f", float64(volume)/100)); err != nil {
		return err
	}
	g.volume = volume
	return nil
}

// SetVolume follows the volume of the box. If that fails the gate closes: a
// limit that was lowered must hold.
func (g *gate) SetVolume(ctx context.Context, volume int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.proc == nil || volume == g.volume {
		return nil
	}
	err := g.setVolumeLocked(ctx, g.node, volume)
	if err != nil {
		g.closeLocked()
	}
	return err
}

// Alive is false once the stream ended by itself.
func (g *gate) Alive() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.proc == nil {
		return false
	}
	select {
	case <-g.proc.Done():
		return false
	default:
		return true
	}
}

func (g *gate) Close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closeLocked()
}

func (g *gate) closeLocked() {
	if g.proc != nil {
		g.proc.Stop()
	}
	g.proc, g.node, g.volume = nil, 0, 0
}
