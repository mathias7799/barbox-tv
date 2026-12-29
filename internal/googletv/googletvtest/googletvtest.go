// Package googletvtest is a stand-in for a Google TV set, for the tests only: the pairing server and the remote server of
// Android TV Remote v2, as documented in androidtvremote2. It has its own small protobuf reader and writer, so that a
// mistake in ours is not made twice. It is not a real TV: what it does not know about them, the tests cannot show.
package googletvtest

import (
	"bufio"
	"bytes"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"
)

type TV struct {
	t           testing.TB
	pairAt      string
	remoteAt    string
	certificate tls.Certificate

	mu        sync.Mutex
	listeners []net.Listener
	conns     map[net.Conn]bool
	known     map[string]bool
	code      string
	keys      []int

	// Change these with Set.
	On        bool
	Level     int
	Muted     bool
	Slow      time.Duration
	StaysOff  bool // does not obey WAKEUP
	StaysOn   bool // does not obey SLEEP
	Deep      bool // leaves the network when it is turned off
	Silent    bool // stops talking after a key, but keeps the connection
	NoVolume  bool // says nothing about volume
	RefuseKey bool // answers a key with an error
	Cancel    bool // somebody presses Cancel instead of reading the code out
	BadStatus int  // answered to the pairing request
	Raw       []byte
}

func New(t testing.TB, certificate tls.Certificate) *TV {
	v := &TV{
		t: t, certificate: certificate, pairAt: "127.0.0.1:0", remoteAt: "127.0.0.1:0",
		conns: map[net.Conn]bool{}, known: map[string]bool{}, On: true, Level: 20,
	}
	v.Arrive()
	t.Cleanup(v.Leave)
	return v
}

func (v *TV) PairAt() netip.AddrPort   { return netip.MustParseAddrPort(v.pairAt) }
func (v *TV) RemoteAt() netip.AddrPort { return netip.MustParseAddrPort(v.remoteAt) }

func (v *TV) Set(change func(*TV)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	change(v)
}

func (v *TV) SetCertificate(c tls.Certificate) {
	v.Leave()
	v.Set(func(v *TV) { v.certificate = c })
	v.Arrive()
}

// Forget is what removing the remote in the TV's settings does.
func (v *TV) Forget() { v.Set(func(v *TV) { clear(v.known) }) }

func (v *TV) Keys() []int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]int(nil), v.keys...)
}

// Code is what stands on the screen.
func (v *TV) Code() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.code
}

func (v *TV) Arrive() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.listeners != nil {
		return
	}
	certificate := v.certificate
	for _, port := range []struct {
		at     *string
		serve  func(*tls.Conn)
		config *tls.Config
	}{
		{&v.pairAt, v.pair, &tls.Config{ClientAuth: tls.RequireAnyClientCert}},
		{&v.remoteAt, v.remote, &tls.Config{ClientAuth: tls.RequireAnyClientCert, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			v.mu.Lock()
			defer v.mu.Unlock()
			if !v.known[string(raw[0])] {
				return errors.New("unknown remote")
			}
			return nil
		}}},
	} {
		listener, err := net.Listen("tcp", *port.at)
		if err != nil {
			v.t.Error(err)
			return
		}
		*port.at = listener.Addr().String()
		port.config.Certificates = []tls.Certificate{certificate}
		// A list of signers that ours is not on, as Android sends: a client that goes by it shows no certificate.
		port.config.ClientCAs = x509.NewCertPool()
		port.config.ClientCAs.AddCert(stranger(certificate))
		v.listeners = append(v.listeners, listener)
		go v.accept(listener, port.config, port.serve)
	}
}

func stranger(c tls.Certificate) *x509.Certificate {
	parsed, _ := x509.ParseCertificate(c.Certificate[0])
	return parsed
}

func (v *TV) accept(listener net.Listener, config *tls.Config, serve func(*tls.Conn)) {
	for {
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		v.mu.Lock()
		v.conns[raw] = true
		v.mu.Unlock()
		go func() {
			defer func() {
				raw.Close()
				v.mu.Lock()
				delete(v.conns, raw)
				v.mu.Unlock()
			}()
			raw.SetDeadline(time.Now().Add(time.Minute))
			conn := tls.Server(raw, config)
			if conn.Handshake() == nil {
				serve(conn)
			}
		}()
	}
}

// Leave is a TV that goes off the network.
func (v *TV) Leave() {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, l := range v.listeners {
		l.Close()
	}
	v.listeners = nil
	for c := range v.conns {
		c.Close()
	}
}

// --- protobuf, the simple way ---

type Message map[int]any // int for a number, []byte for the rest

func varint(n int) (out []byte) {
	for u := uint64(n); ; u >>= 7 {
		if u < 0x80 {
			return append(out, byte(u))
		}
		out = append(out, byte(u)|0x80)
	}
}

func (m Message) Bytes() (out []byte) {
	for number := 1; number < 100; number++ {
		switch value := m[number].(type) {
		case int:
			out = append(append(out, varint(number<<3)...), varint(value)...)
		case string:
			out = append(append(append(out, varint(number<<3|2)...), varint(len(value))...), value...)
		case []byte:
			out = append(append(append(out, varint(number<<3|2)...), varint(len(value))...), value...)
		case Message:
			inner := value.Bytes()
			out = append(append(append(out, varint(number<<3|2)...), varint(len(inner))...), inner...)
		}
	}
	return out
}

func readVarint(r io.ByteReader) (int, error) {
	n := 0
	for shift := 0; shift < 63; shift += 7 {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		n |= int(b&0x7f) << shift
		if b < 0x80 {
			return n, nil
		}
	}
	return 0, errors.New("a number that never ends")
}

func parse(raw []byte) (Message, error) {
	m := Message{}
	for r := bytes.NewReader(raw); r.Len() > 0; {
		tag, err := readVarint(r)
		if err != nil {
			return nil, err
		}
		n, err := readVarint(r)
		if err != nil {
			return nil, err
		}
		switch tag & 7 {
		case 0:
			m[tag>>3] = n
		case 2:
			value := make([]byte, n)
			if _, err := io.ReadFull(r, value); err != nil {
				return nil, err
			}
			m[tag>>3] = value
		default:
			return nil, fmt.Errorf("a field of kind %d", tag&7)
		}
	}
	return m, nil
}

func inner(m Message, number int) Message {
	raw, ok := m[number].([]byte)
	if !ok {
		return nil
	}
	in, err := parse(raw)
	if err != nil {
		return nil
	}
	return in
}

type line struct {
	*tls.Conn
	r *bufio.Reader
	v *TV
}

func (l line) read() (Message, error) {
	n, err := readVarint(l.r)
	if err != nil {
		return nil, err
	}
	raw := make([]byte, n)
	if _, err := io.ReadFull(l.r, raw); err != nil {
		return nil, err
	}
	m, err := parse(raw)
	if err != nil {
		l.v.t.Errorf("the TV got something that is not protobuf: %x", raw)
	}
	return m, err
}

// write sends in two parts, because a message may be cut anywhere on its way.
func (l line) write(m Message) {
	l.v.mu.Lock()
	slow, instead := l.v.Slow, l.v.Raw
	l.v.mu.Unlock()
	time.Sleep(slow)
	if instead != nil {
		l.Write(instead)
		return
	}
	body := m.Bytes()
	raw := append(varint(len(body)), body...)
	l.Write(raw[:1])
	l.Write(raw[1:])
}

func (v *TV) pair(conn *tls.Conn) {
	l := line{conn, bufio.NewReader(conn), v}
	say := func(status, kind int, m Message) { l.write(Message{1: 2, 2: status, kind: m}) }
	encoding := Message{1: 3, 2: 6}
	for _, step := range []int{10, 20, 30} {
		m, err := l.read()
		if err != nil {
			return
		}
		in := inner(m, step)
		if m[1] != 2 || m[2] != 200 || in == nil {
			v.t.Errorf("pairing step %d: %v", step, m)
			return
		}
		switch step {
		case 10:
			if string(in[1].([]byte)) != "atvremote" || len(in[2].([]byte)) == 0 {
				v.t.Errorf("request: %v", in)
			}
			v.mu.Lock()
			bad := v.BadStatus
			v.mu.Unlock()
			if bad != 0 {
				l.write(Message{1: 2, 2: bad})
				return
			}
			say(200, 11, Message{1: "Stand-in"})
		case 20:
			if e := inner(in, 1); e == nil || e[1] != 3 || e[2] != 6 || in[3] != 1 {
				v.t.Errorf("options: %v", in)
			}
			say(200, 20, Message{1: encoding, 3: 2})
		case 30:
			if e := inner(in, 1); e == nil || e[1] != 3 || e[2] != 6 || in[2] != 1 {
				v.t.Errorf("configuration: %v", in)
			}
			// The code is on the screen before the answer goes out.
			client := conn.ConnectionState().PeerCertificates[0]
			v.show(client)
			say(200, 31, Message{})
		}
	}
	v.mu.Lock()
	cancel := v.Cancel
	v.mu.Unlock()
	if cancel {
		return
	}
	m, err := l.read()
	if err != nil {
		return
	}
	client := conn.ConnectionState().PeerCertificates[0]
	given, _ := inner(m, 40)[1].([]byte)
	if !bytes.Equal(given, v.secret(client, v.Code()[2:])) {
		l.write(Message{1: 2, 2: 402})
		return
	}
	v.mu.Lock()
	v.known[string(client.Raw)] = true
	v.mu.Unlock()
	say(200, 41, Message{1: given})
}

func (v *TV) show(client *x509.Certificate) {
	const nonce = "4a7f"
	code := hex.EncodeToString(v.secret(client, nonce)[:1]) + nonce
	v.mu.Lock()
	v.code = code
	v.mu.Unlock()
}

func (v *TV) secret(client *x509.Certificate, nonce string) []byte {
	raw, _ := hex.DecodeString(nonce)
	mine, _ := x509.ParseCertificate(v.certificate.Certificate[0])
	var all []byte
	for _, c := range []*x509.Certificate{client, mine} {
		key := c.PublicKey.(*rsa.PublicKey)
		all = append(all, key.N.Bytes()...)
		all = append(all, big.NewInt(int64(key.E)).Bytes()...)
	}
	sum := sha256.Sum256(append(all, raw...))
	return sum[:]
}

func (v *TV) started() Message {
	if v.On {
		return Message{40: Message{1: 1}}
	}
	return Message{40: Message{}} // protobuf leaves out what is false
}

func (v *TV) volume() Message {
	m := Message{1: 1, 2: 1, 3: "stand-in", 4: 1, 5: 1, 6: 40, 7: v.Level}
	if v.Muted {
		m[8] = 1
	}
	return Message{50: m}
}

func (v *TV) remote(conn *tls.Conn) {
	l := line{conn, bufio.NewReader(conn), v}
	l.write(Message{1: Message{1: 622, 2: Message{1: "Stand-in", 2: "Nobody", 3: 1, 4: "14", 5: "com.google.android.tv.remote.service", 6: "6.0"}}})
	m, err := l.read()
	if err != nil {
		return
	}
	if in := inner(m, 1); in == nil || in[1] != 622&(1|2|32|64) || inner(in, 2) == nil {
		v.t.Errorf("configure: %v", m)
		return
	}
	l.write(Message{2: Message{}})
	if m, err = l.read(); err != nil {
		return
	}
	if in := inner(m, 2); in == nil || in[1] != 622&(1|2|32|64) {
		v.t.Errorf("set active: %v", m)
		return
	}
	v.mu.Lock()
	start, volume, none := v.started(), v.volume(), v.NoVolume
	v.mu.Unlock()
	// A TV tells about the app in front and other things we have no use for.
	l.write(Message{20: Message{1: Message{1: 1, 12: "com.google.android.tvlauncher"}}})
	l.write(start)
	if !none {
		l.write(volume)
	}
	l.write(Message{8: Message{1: 7, 2: 1}})
	for {
		m, err := l.read()
		if err != nil {
			return
		}
		if in := inner(m, 9); in != nil {
			if in[1] != 7 {
				v.t.Errorf("ping answered with %v", in)
			}
			continue
		}
		in := inner(m, 10)
		if in == nil || in[2] != 3 {
			v.t.Errorf("not a key: %v", m)
			return
		}
		key := in[1].(int)
		v.mu.Lock()
		v.keys = append(v.keys, key)
		var answers []Message
		if v.RefuseKey {
			answers = append(answers, Message{3: Message{1: 1}})
		} else {
			answers = v.press(key)
		}
		leave, silent := v.Deep && !v.On, v.Silent
		v.mu.Unlock()
		if leave {
			go v.Leave()
			return
		}
		if silent {
			time.Sleep(10 * time.Second)
			return
		}
		for _, a := range answers {
			l.write(a)
		}
	}
}

func (v *TV) press(key int) []Message {
	switch {
	case key == 224 && !v.On && !v.StaysOff, key == 26 && !v.On:
		v.On = true
		return []Message{v.started()}
	case key == 223 && v.On && !v.StaysOn, key == 26 && v.On:
		v.On = false
		return []Message{v.started()}
	case key == 24 || key == 25 || key == 164:
		if key == 24 {
			v.Level++
		} else if key == 25 {
			v.Level--
		} else {
			v.Muted = !v.Muted
		}
		if !v.NoVolume {
			return []Message{v.volume()}
		}
	}
	return nil
}
