//go:build linux || freebsd || openbsd || netbsd

// Package dbustest is a minimal D-Bus message bus for tests: enough of
// org.freedesktop.DBus (Hello, names, NameOwnerChanged) and routing for a
// StatusNotifierItem and a fake host to talk, without a dbus-daemon on the
// machine. Match rules are accepted and ignored: every signal reaches every
// connection, so clients must check what they receive.
package dbustest

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/godbus/dbus/v5"
)

const busName = "org.freedesktop.DBus"

// Bus is a running test bus.
type Bus struct {
	ln     net.Listener
	addr   string
	serial atomic.Uint32

	mu      sync.Mutex
	clients map[string]*client // by unique name
	names   map[string]string  // well-known name → unique name
	next    int
	wg      sync.WaitGroup
}

type client struct {
	name string
	conn net.Conn
	wmu  sync.Mutex
}

// New starts a bus on a Unix socket in a temporary directory and stops it
// when the test ends.
func New(t testing.TB) *Bus {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bus")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	b := &Bus{ln: ln, addr: "unix:path=" + path, clients: map[string]*client{}, names: map[string]string{}}
	b.wg.Add(1)
	go b.accept()
	t.Cleanup(b.close)
	return b
}

// Address is the bus address for dbus.Dial.
func (b *Bus) Address() string { return b.addr }

// Dial opens an authenticated connection that has said Hello.
func (b *Bus) Dial() (*dbus.Conn, error) {
	conn, err := dbus.Dial(b.addr)
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// Conn is Dial for tests: it fails the test on error and closes the
// connection when the test ends.
func (b *Bus) Conn(t testing.TB) *dbus.Conn {
	t.Helper()
	conn, err := b.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func (b *Bus) close() {
	_ = b.ln.Close()
	b.mu.Lock()
	for _, c := range b.clients {
		_ = c.conn.Close()
	}
	b.mu.Unlock()
	b.wg.Wait()
}

func (b *Bus) accept() {
	defer b.wg.Done()
	for {
		conn, err := b.ln.Accept()
		if err != nil {
			return
		}
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			b.serve(conn)
		}()
	}
}

func (b *Bus) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	in := bufio.NewReader(conn)
	if err := handshake(in, conn); err != nil {
		return
	}
	b.mu.Lock()
	b.next++
	c := &client{name: fmt.Sprintf(":1.%d", b.next), conn: conn}
	b.mu.Unlock()
	defer b.drop(c)

	for {
		p, err := readPacket(in)
		if err != nil {
			return
		}
		p.msg.Headers[dbus.FieldSender] = dbus.MakeVariant(c.name)
		b.route(c, p)
	}
}

// handshake runs the server side of the SASL exchange: any AUTH is
// accepted, Unix fd passing is declined.
func handshake(in *bufio.Reader, out io.Writer) error {
	if nul, err := in.ReadByte(); err != nil || nul != 0 {
		return errors.New("dbustest: no leading NUL byte")
	}
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return err
		}
		line = strings.TrimRight(line, "\r\n")
		var reply string
		switch {
		case line == "AUTH":
			reply = "REJECTED EXTERNAL"
		case strings.HasPrefix(line, "AUTH "):
			reply = "OK 0123456789abcdef0123456789abcdef"
		case line == "NEGOTIATE_UNIX_FD":
			reply = "ERROR"
		case line == "BEGIN":
			return nil
		default:
			reply = "ERROR"
		}
		if _, err := io.WriteString(out, reply+"\r\n"); err != nil {
			return err
		}
	}
}

func (b *Bus) route(from *client, p *packet) {
	msg := p.msg
	dest, _ := msg.Headers[dbus.FieldDestination].Value().(string)
	if dest == busName && msg.Type == dbus.TypeMethodCall {
		b.busMethod(from, msg)
		return
	}
	if msg.Type == dbus.TypeSignal && dest == "" {
		b.mu.Lock()
		all := make([]*client, 0, len(b.clients))
		for _, c := range b.clients {
			all = append(all, c)
		}
		b.mu.Unlock()
		for _, c := range all {
			c.write(p)
		}
		return
	}
	if to := b.lookup(dest); to != nil {
		to.write(p)
		return
	}
	if msg.Type == dbus.TypeMethodCall && msg.Flags&dbus.FlagNoReplyExpected == 0 {
		b.reply(from, msg, "org.freedesktop.DBus.Error.ServiceUnknown", "The name "+dest+" is not owned")
	}
}

func (b *Bus) lookup(name string) *client {
	b.mu.Lock()
	defer b.mu.Unlock()
	if owner, ok := b.names[name]; ok {
		name = owner
	}
	return b.clients[name]
}

// Request name reply codes.
const (
	primaryOwner = 1
	exists       = 3
	alreadyOwner = 4
)

func (b *Bus) busMethod(from *client, msg *dbus.Message) {
	member, _ := msg.Headers[dbus.FieldMember].Value().(string)
	switch member {
	case "Hello":
		b.mu.Lock()
		b.clients[from.name] = from
		b.mu.Unlock()
		b.reply(from, msg, "", "", from.name)
		b.ownerChanged(from.name, "", from.name)
	case "RequestName":
		name, _ := arg[string](msg, 0)
		b.mu.Lock()
		owner, taken := b.names[name]
		code := uint32(primaryOwner)
		switch {
		case taken && owner == from.name:
			code = alreadyOwner
		case taken:
			code = exists
		default:
			b.names[name] = from.name
		}
		b.mu.Unlock()
		if code == primaryOwner {
			b.ownerChanged(name, "", from.name)
			b.signalTo(from, "NameAcquired", name)
		}
		b.reply(from, msg, "", "", code)
	case "ReleaseName":
		name, _ := arg[string](msg, 0)
		b.mu.Lock()
		released := b.names[name] == from.name
		if released {
			delete(b.names, name)
		}
		b.mu.Unlock()
		code := uint32(3) // not owner
		if released {
			code = 1
		}
		if released {
			b.ownerChanged(name, from.name, "")
			b.signalTo(from, "NameLost", name)
		}
		b.reply(from, msg, "", "", code)
	case "NameHasOwner":
		name, _ := arg[string](msg, 0)
		b.reply(from, msg, "", "", b.lookup(name) != nil)
	case "GetNameOwner":
		name, _ := arg[string](msg, 0)
		c := b.lookup(name)
		if c == nil {
			b.reply(from, msg, "org.freedesktop.DBus.Error.NameHasNoOwner", "no owner for "+name)
			return
		}
		b.reply(from, msg, "", "", c.name)
	case "AddMatch", "RemoveMatch":
		b.reply(from, msg, "", "")
	default:
		b.reply(from, msg, "org.freedesktop.DBus.Error.UnknownMethod", "dbustest does not implement "+member)
	}
}

func arg[T any](msg *dbus.Message, i int) (T, bool) {
	var zero T
	if i >= len(msg.Body) {
		return zero, false
	}
	v, ok := msg.Body[i].(T)
	return v, ok
}

// drop forgets a client and its names, announcing each as gone.
func (b *Bus) drop(c *client) {
	b.mu.Lock()
	_, registered := b.clients[c.name]
	delete(b.clients, c.name)
	var gone []string
	for name, owner := range b.names {
		if owner == c.name {
			delete(b.names, name)
			gone = append(gone, name)
		}
	}
	b.mu.Unlock()
	for _, name := range gone {
		b.ownerChanged(name, c.name, "")
	}
	if registered {
		b.ownerChanged(c.name, c.name, "")
	}
}

func (b *Bus) ownerChanged(name, old, owner string) {
	b.signal("NameOwnerChanged", name, old, owner)
}

func (b *Bus) signal(member string, body ...any) {
	b.mu.Lock()
	all := make([]*client, 0, len(b.clients))
	for _, c := range b.clients {
		all = append(all, c)
	}
	b.mu.Unlock()
	for _, c := range all {
		b.signalTo(c, member, body...)
	}
}

// signalTo sends a signal of the bus to one client: NameAcquired and NameLost
// go only to the owner, and godbus only accepts calls to names it heard of
// that way.
func (b *Bus) signalTo(to *client, member string, body ...any) {
	msg := &dbus.Message{
		Type: dbus.TypeSignal,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldPath:      dbus.MakeVariant(dbus.ObjectPath("/org/freedesktop/DBus")),
			dbus.FieldInterface: dbus.MakeVariant(busName),
			dbus.FieldMember:    dbus.MakeVariant(member),
			dbus.FieldSender:    dbus.MakeVariant(busName),
		},
		Body: body,
	}
	if len(body) > 0 {
		msg.Headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(body...))
	}
	msg.Headers[dbus.FieldDestination] = dbus.MakeVariant(to.name)
	b.send(to, msg)
}

// reply answers call: with body, or with an error when errName is set.
func (b *Bus) reply(to *client, call *dbus.Message, errName, errText string, body ...any) {
	msg := &dbus.Message{
		Type: dbus.TypeMethodReply,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldReplySerial: dbus.MakeVariant(call.Serial()),
			dbus.FieldDestination: dbus.MakeVariant(to.name),
			dbus.FieldSender:      dbus.MakeVariant(busName),
		},
		Body: body,
	}
	if errName != "" {
		msg.Type = dbus.TypeError
		msg.Headers[dbus.FieldErrorName] = dbus.MakeVariant(errName)
		msg.Body = []any{errText}
	}
	if len(msg.Body) > 0 {
		msg.Headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(msg.Body...))
	}
	b.send(to, msg)
}

// send writes a message the bus itself originates. Its serial is patched
// into the encoded header (offset 8), since godbus keeps it unexported.
func (b *Bus) send(to *client, msg *dbus.Message) {
	var buf bytes.Buffer
	if err := msg.EncodeTo(&buf, binary.LittleEndian); err != nil {
		panic(fmt.Sprintf("dbustest: encoding %v: %v", msg, err))
	}
	raw := buf.Bytes()
	binary.LittleEndian.PutUint32(raw[8:12], b.serial.Add(1))
	to.wmu.Lock()
	defer to.wmu.Unlock()
	_, _ = to.conn.Write(raw)
}

// packet is a message as a client sent it. The body stays in its wire
// form: decoding and encoding it again would change its types (a struct
// array comes back as an array of arrays).
type packet struct {
	msg   *dbus.Message // decoded, for routing; Headers may be changed
	order binary.ByteOrder
	body  []byte
}

// readPacket reads one message: a 16-byte fixed header, the header field
// array, padding to 8 bytes, the body.
func readPacket(in *bufio.Reader) (*packet, error) {
	raw := make([]byte, 16)
	if _, err := io.ReadFull(in, raw); err != nil {
		return nil, err
	}
	var order binary.ByteOrder = binary.LittleEndian
	if raw[0] == 'B' {
		order = binary.BigEndian
	}
	bodyLen := int(order.Uint32(raw[4:8]))
	fieldsEnd := 16 + int(order.Uint32(raw[12:16]))
	bodyStart := (fieldsEnd + 7) &^ 7
	if bodyStart+bodyLen > 1<<27 {
		return nil, errors.New("dbustest: message too long")
	}
	raw = append(raw, make([]byte, bodyStart+bodyLen-16)...)
	if _, err := io.ReadFull(in, raw[16:]); err != nil {
		return nil, err
	}
	msg, err := dbus.DecodeMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	return &packet{msg: msg, order: order, body: raw[bodyStart:]}, nil
}

// write forwards a packet from another client: the header encoded again
// (with the sender the bus added), serial and body unchanged.
func (c *client) write(p *packet) {
	hdr := *p.msg
	hdr.Body = nil
	var buf bytes.Buffer
	if err := hdr.EncodeTo(&buf, p.order); err != nil {
		return
	}
	raw := buf.Bytes()
	p.order.PutUint32(raw[4:8], uint32(len(p.body)))
	raw = append(raw, p.body...)
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, _ = c.conn.Write(raw)
}
