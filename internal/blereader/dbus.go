package blereader

// A very small D-Bus client: enough to start a Bluetooth search and to hear
// what it finds. Discovery belongs to the connection that asked for it, so it
// has to stay open.

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxMessage = 1 << 20

const (
	typeCall   = 1
	typeReturn = 2
	typeError  = 3
	typeSignal = 4
)

type message struct {
	kind        byte
	serial      uint32
	replySerial uint32
	path        string
	iface       string
	member      string
	errorName   string
	sender      string
	body        []any
}

type bus struct {
	conn   net.Conn
	in     *bufio.Reader
	mu     sync.Mutex // writing
	serial uint32
}

func systemBusAddress() string {
	if a := os.Getenv("DBUS_SYSTEM_BUS_ADDRESS"); a != "" {
		return a
	}
	return "unix:path=/run/dbus/system_bus_socket"
}

func dialBus(address string) (*bus, error) {
	path := ""
	for _, part := range strings.Split(strings.SplitN(address, ";", 2)[0], ",") {
		if p, ok := strings.CutPrefix(part, "unix:path="); ok {
			path = p
		}
	}
	if path == "" {
		return nil, errors.New("dbus: unsupported bus address")
	}
	conn, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		return nil, err
	}
	b := &bus{conn: conn, in: bufio.NewReader(conn)}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, err = fmt.Fprintf(conn, "\x00AUTH EXTERNAL %s\r\n", hex.EncodeToString([]byte(strconv.Itoa(os.Getuid()))))
	var line string
	if err == nil {
		line, err = b.in.ReadString('\n')
	}
	if err == nil && !strings.HasPrefix(line, "OK ") {
		err = errors.New("dbus: not accepted")
	}
	if err == nil {
		_, err = io.WriteString(conn, "BEGIN\r\n")
	}
	if err == nil {
		_, err = b.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "Hello", "", nil)
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return b, nil
}

func (b *bus) close() { _ = b.conn.Close() }

// encoder writes the few types the calls need.
type encoder struct{ b []byte }

func (e *encoder) align(n int) {
	for len(e.b)%n != 0 {
		e.b = append(e.b, 0)
	}
}
func (e *encoder) uint32(v uint32) {
	e.align(4)
	e.b = binary.LittleEndian.AppendUint32(e.b, v)
}
func (e *encoder) string(s string) {
	e.uint32(uint32(len(s)))
	e.b = append(append(e.b, s...), 0)
}
func (e *encoder) signature(s string) {
	e.b = append(append(append(e.b, byte(len(s))), s...), 0)
}
func (e *encoder) field(code byte, sig, value string) {
	e.align(8)
	e.b = append(e.b, code)
	e.signature(sig)
	if sig == "g" {
		e.signature(value)
	} else {
		e.string(value)
	}
}

// call sends a method call and returns its serial; the answer arrives in
// next. body must already be encoded according to sig.
func (b *bus) call(dest, path, iface, member, sig string, body []byte) (uint32, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.serial++
	var fields encoder
	fields.field(1, "o", path)
	fields.field(2, "s", iface)
	fields.field(3, "s", member)
	fields.field(6, "s", dest)
	if sig != "" {
		fields.field(8, "g", sig)
	}
	out := encoder{b: []byte{'l', typeCall, 0, 1}}
	out.uint32(uint32(len(body)))
	out.uint32(b.serial)
	// The fields start at offset 16, so their own alignment holds.
	out.uint32(uint32(len(fields.b)))
	out.b = append(out.b, fields.b...)
	out.align(8)
	out.b = append(out.b, body...)
	_ = b.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := b.conn.Write(out.b)
	return b.serial, err
}

// next reads one message.
func (b *bus) next() (message, error) {
	head := make([]byte, 16)
	if _, err := io.ReadFull(b.in, head); err != nil {
		return message{}, err
	}
	var order binary.ByteOrder = binary.LittleEndian
	switch head[0] {
	case 'l':
	case 'B':
		order = binary.BigEndian
	default:
		return message{}, errors.New("dbus: bad message")
	}
	bodyLen, fieldsLen := order.Uint32(head[4:]), order.Uint32(head[12:])
	if bodyLen > maxMessage || fieldsLen > maxMessage {
		return message{}, errors.New("dbus: message too large")
	}
	padded := (int(fieldsLen) + 7) &^ 7
	rest := make([]byte, padded+int(bodyLen))
	if _, err := io.ReadFull(b.in, rest); err != nil {
		return message{}, err
	}
	m := message{kind: head[1], serial: order.Uint32(head[8:])}
	d := &decoder{data: append(head, rest[:fieldsLen]...), pos: 12, order: order}
	fields, _, err := d.value("a(yv)", 0)
	if err != nil {
		return m, err
	}
	signature := ""
	for _, f := range fields.([]any) {
		pair := f.([]any)
		s, _ := pair[1].(string)
		switch pair[0].(byte) {
		case 1:
			m.path = s
		case 2:
			m.iface = s
		case 3:
			m.member = s
		case 4:
			m.errorName = s
		case 5:
			m.replySerial, _ = pair[1].(uint32)
		case 7:
			m.sender = s
		case 8:
			signature = s
		}
	}
	d = &decoder{data: rest[padded:], order: order}
	for signature != "" {
		v, left, err := d.value(signature, 0)
		if err != nil {
			return m, err
		}
		m.body, signature = append(m.body, v), left
	}
	return m, nil
}

var errShort = errors.New("dbus: malformed message")

type decoder struct {
	data  []byte
	pos   int
	order binary.ByteOrder
}

func (d *decoder) take(align, n int) ([]byte, error) {
	d.pos = (d.pos + align - 1) / align * align
	if n < 0 || d.pos+n > len(d.data) {
		return nil, errShort
	}
	out := d.data[d.pos : d.pos+n]
	d.pos += n
	return out, nil
}

func (d *decoder) text(lenBytes int) (string, error) {
	raw, err := d.take(lenBytes, lenBytes)
	if err != nil {
		return "", err
	}
	n := int(raw[0])
	if lenBytes == 4 {
		n = int(d.order.Uint32(raw))
	}
	s, err := d.take(1, n+1)
	if err != nil {
		return "", err
	}
	return string(s[:n]), nil
}

// single returns the first complete type of a signature and what follows.
func single(sig string, depth int) (string, string, error) {
	if sig == "" || depth > 32 {
		return "", "", errShort
	}
	switch sig[0] {
	case 'a':
		t, rest, err := single(sig[1:], depth+1)
		return "a" + t, rest, err
	case '(', '{':
		closing := byte(')')
		if sig[0] == '{' {
			closing = '}'
		}
		rest := sig[1:]
		for rest != "" && rest[0] != closing {
			var err error
			if _, rest, err = single(rest, depth+1); err != nil {
				return "", "", err
			}
		}
		if rest == "" {
			return "", "", errShort
		}
		return sig[:len(sig)-len(rest)+1], rest[1:], nil
	}
	return sig[:1], sig[1:], nil
}

func alignment(code byte) int {
	switch code {
	case 'y', 'g', 'v':
		return 1
	case 'n', 'q':
		return 2
	case 'x', 't', 'd', '(', '{':
		return 8
	}
	return 4
}

// value reads the first type of sig and returns the rest of the signature.
// Arrays of bytes are []byte, dictionaries map[any]any, structs []any.
func (d *decoder) value(sig string, depth int) (any, string, error) {
	t, rest, err := single(sig, depth)
	if err != nil || depth > 32 {
		return nil, "", errShort
	}
	switch t[0] {
	case 'y':
		raw, err := d.take(1, 1)
		if err != nil {
			return nil, "", err
		}
		return raw[0], rest, nil
	case 'n', 'q':
		raw, err := d.take(2, 2)
		if err != nil {
			return nil, "", err
		}
		return d.order.Uint16(raw), rest, nil
	case 'b', 'i', 'u', 'h':
		raw, err := d.take(4, 4)
		if err != nil {
			return nil, "", err
		}
		if t[0] == 'b' {
			return d.order.Uint32(raw) != 0, rest, nil
		}
		return d.order.Uint32(raw), rest, nil
	case 'x', 't', 'd':
		raw, err := d.take(8, 8)
		if err != nil {
			return nil, "", err
		}
		return d.order.Uint64(raw), rest, nil
	case 's', 'o':
		s, err := d.text(4)
		return s, rest, err
	case 'g':
		s, err := d.text(1)
		return s, rest, err
	case 'v':
		inner, err := d.text(1)
		if err != nil {
			return nil, "", err
		}
		v, left, err := d.value(inner, depth+1)
		if err == nil && left != "" {
			err = errShort
		}
		return v, rest, err
	case '(', '{':
		if _, err := d.take(8, 0); err != nil {
			return nil, "", err
		}
		var out []any
		for inner := t[1 : len(t)-1]; inner != ""; {
			v, left, err := d.value(inner, depth+1)
			if err != nil {
				return nil, "", err
			}
			out, inner = append(out, v), left
		}
		return out, rest, nil
	case 'a':
		raw, err := d.take(4, 4)
		if err != nil {
			return nil, "", err
		}
		n := int(d.order.Uint32(raw))
		if _, err := d.take(alignment(t[1]), 0); err != nil || n < 0 || n > len(d.data)-d.pos {
			return nil, "", errShort
		}
		if t[1] == 'y' {
			b, err := d.take(1, n)
			return b, rest, err
		}
		end, list, dict := d.pos+n, []any{}, map[any]any{}
		for d.pos < end {
			before := d.pos
			v, _, err := d.value(t[1:], depth+1)
			if err != nil || d.pos == before {
				return nil, "", errShort
			}
			if t[1] != '{' {
				list = append(list, v)
				continue
			}
			pair := v.([]any)
			if len(pair) != 2 {
				return nil, "", errShort
			}
			switch pair[0].(type) {
			case string, uint16, uint32, byte:
				dict[pair[0]] = pair[1]
			}
		}
		if t[1] == '{' {
			return dict, rest, nil
		}
		return list, rest, nil
	}
	return nil, "", errShort
}
