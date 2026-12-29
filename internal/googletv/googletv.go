// Package googletv speaks Android TV Remote v2, the protocol of Google's own remote control app: protobuf over TLS, where
// both sides show a certificate. It covers Google TV and Android TV sets from many makers.
//
// Written from the facts in androidtvremote2 (Apache-2.0) and Android's list of key codes. No code is copied. See
// docs/DESIGN.md.
package googletv

import (
	"bufio"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/mathias7799/barbox-tv/internal/private"
	"github.com/mathias7799/barbox-tv/internal/tv"
)

const (
	Brand      = "googletv"
	clientName = "BarBox TV"
)

type Driver struct {
	Dialer private.Dialer
	// Own is this computer's certificate. It is made the first time it is needed.
	Own                    func() (tls.Certificate, error)
	PairPort, RemotePort   int
	AnswerTime             time.Duration // for one answer
	OnTime, OffTime        time.Duration
	Settle                 time.Duration // after a key that gets no answer, before the connection is closed
	VolumeAnswer, CodeTime time.Duration
}

func New(dialer private.Dialer, own func() (tls.Certificate, error)) *Driver {
	return &Driver{
		Dialer: dialer, Own: own, PairPort: 6467, RemotePort: 6466,
		AnswerTime: 10 * time.Second, OnTime: 20 * time.Second, OffTime: 10 * time.Second,
		Settle: time.Second, VolumeAnswer: 2 * time.Second, CodeTime: 5 * time.Minute,
	}
}

func (d *Driver) Brand() string { return Brand }

// link is one TLS connection with whole messages on it.
type link struct {
	conn *tls.Conn
	in   *bufio.Reader
	time time.Duration
}

// dial connects and shakes hands. seen is written even when the TV then refuses us.
func (d *Driver) dial(ctx context.Context, address netip.Addr, port int, own tls.Certificate, want string, seen *string) (*link, error) {
	config := private.TLS(want, seen)
	// Always ours, also when the TV says that it wants one signed by somebody else.
	config.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &own, nil }
	raw, err := d.Dialer.Dial(ctx, address, port)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(raw, config)
	ctx, cancel := context.WithTimeout(ctx, d.AnswerTime)
	defer cancel()
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, meaning(ctx, err)
	}
	return &link{conn, bufio.NewReader(conn), d.AnswerTime}, nil
}

func (l *link) close() { l.conn.Close() }

// meaning turns what the network says into what the rest of the program knows.
func meaning(ctx context.Context, err error) error {
	var alert *net.OpError
	var network net.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(ctx.Err(), context.Canceled):
		return context.Canceled
	case errors.Is(err, tv.ErrCertificate):
		return err
	case errors.Is(err, errWire):
		return fmt.Errorf("%w: %w", tv.ErrProtocol, err)
	case errors.As(err, &alert) && alert.Op == "remote error":
		// The TV has read our certificate and does not know it.
		return fmt.Errorf("%w: %w", tv.ErrNotPaired, err)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return fmt.Errorf("%w: %w", tv.ErrTimeout, err)
	}
	return fmt.Errorf("%w: %w", tv.ErrUnreachable, err)
}

func (l *link) send(ctx context.Context, raw []byte) error {
	l.conn.SetWriteDeadline(time.Now().Add(l.time))
	return meaning(ctx, writeMessage(l.conn, raw))
}

// receive reads one message, for at most the time given.
func (l *link) receive(ctx context.Context, limit time.Duration) (fields, error) {
	until := time.Now().Add(limit)
	if at, ok := ctx.Deadline(); ok && at.Before(until) {
		until = at
	}
	l.conn.SetReadDeadline(until)
	stop := context.AfterFunc(ctx, func() { l.conn.SetReadDeadline(time.Unix(1, 0)) })
	defer stop()
	raw, err := readMessage(l.in)
	if err != nil {
		return nil, meaning(ctx, err)
	}
	fs, err := decode(raw)
	return fs, meaning(ctx, err)
}

// Identify looks at the TV's certificate, which is its name. Nothing is shown on the TV.
func (d *Driver) Identify(ctx context.Context, address netip.Addr) (string, error) {
	var seen string
	l, err := d.dial(ctx, address, d.RemotePort, tls.Certificate{}, "", &seen) // without showing it ours
	if err == nil {
		l.close()
	}
	if seen != "" {
		return seen, nil // it refuses us, but it has shown who it is
	}
	return "", err
}

// Pairing: https://github.com/tronikos/androidtvremote2, polo.proto. The numbers are the protocol's field numbers.
const (
	outerVersion    = 1
	outerStatus     = 2
	pairRequest     = 10
	pairRequestAck  = 11
	pairOptions     = 20
	pairConfig      = 30
	pairConfigAck   = 31
	pairSecret      = 40
	pairSecretAck   = 41
	statusOK        = 200
	statusBadSecret = 402
	hexadecimal     = 3
	codeLength      = 6
	roleInput       = 1
)

func outer(kind int, inner []byte) []byte {
	return putBytes(putNumber(putNumber(nil, outerVersion, 2), outerStatus, statusOK), kind, inner)
}

func (l *link) expect(ctx context.Context, kind int, limit time.Duration) error {
	fs, err := l.receive(ctx, limit)
	if err != nil {
		return err
	}
	switch status := fs.number(outerStatus); {
	case status == statusBadSecret:
		return tv.ErrWrongCode
	case status != statusOK:
		return fmt.Errorf("%w: status %d", tv.ErrRefused, status)
	case !fs.has(kind):
		return fmt.Errorf("%w: an answer out of turn", tv.ErrProtocol)
	}
	return nil
}

func (d *Driver) Pair(ctx context.Context, address netip.Addr, person tv.Person) (tv.Set, error) {
	own, err := d.Own()
	if err != nil {
		return tv.Set{}, err
	}
	l, err := d.dial(ctx, address, d.PairPort, own, "", nil)
	if errors.Is(err, tv.ErrNotPaired) {
		err = fmt.Errorf("%w: %v", tv.ErrProtocol, err) // on this port everybody is let in
	}
	if err != nil {
		return tv.Set{}, err
	}
	defer l.close()

	encoding := putNumber(putNumber(nil, 1, hexadecimal), 2, codeLength)
	for _, step := range []struct {
		say   []byte
		await int
	}{
		{outer(pairRequest, putText(putText(nil, 1, "atvremote"), 2, clientName)), pairRequestAck},
		{outer(pairOptions, putNumber(putBytes(nil, 1, encoding), 3, roleInput)), pairOptions},
		{outer(pairConfig, putNumber(putBytes(nil, 1, encoding), 2, roleInput)), pairConfigAck},
	} {
		if err := l.send(ctx, step.say); err != nil {
			return tv.Set{}, err
		}
		if err := l.expect(ctx, step.await, d.AnswerTime); err != nil {
			return tv.Set{}, err
		}
	}

	peer := l.conn.ConnectionState().PeerCertificates[0]
	secret, err := d.askCode(ctx, own, peer, person)
	if err != nil {
		return tv.Set{}, err
	}
	if err := l.send(ctx, outer(pairSecret, putBytes(nil, 1, secret))); err != nil {
		return tv.Set{}, cancelled(err)
	}
	if err := l.expect(ctx, pairSecretAck, d.AnswerTime); err != nil {
		return tv.Set{}, cancelled(err)
	}

	// The code has proved the certificate on the pairing port. Orders go to the other port, whose certificate is the one to
	// remember; it is expected to be the same.
	set := tv.Set{Brand: Brand, Address: address}
	r, err := d.start(ctx, address, "", &set.Certificate)
	if err != nil {
		return tv.Set{}, err
	}
	defer r.close()
	set.Identity, set.Model = set.Certificate, r.model
	return set, nil
}

// cancelled: a TV where somebody pressed Cancel, or whose code ran out, just hangs up.
func cancelled(err error) error {
	if errors.Is(err, tv.ErrUnreachable) {
		return fmt.Errorf("%w: %w", tv.ErrRefused, err)
	}
	return err
}

// askCode asks until the code fits, three times at most. The first two letters are a check on the rest, so most mistakes
// are caught here, without the TV starting over.
func (d *Driver) askCode(ctx context.Context, own tls.Certificate, peer *x509.Certificate, person tv.Person) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, d.CodeTime)
	defer cancel()
	mine, err := x509.ParseCertificate(own.Certificate[0])
	if err != nil {
		return nil, err
	}
	for try := range 3 {
		code, err := person.CodeFromTV(ctx, try > 0)
		if err != nil {
			return nil, err
		}
		secret, err := secretFor(mine, peer, code)
		if !errors.Is(err, tv.ErrWrongCode) {
			return secret, err
		}
	}
	return nil, tv.ErrWrongCode
}

// secretFor is SHA-256 over both keys' numbers and the last four letters of the code. Its first byte is the first two.
func secretFor(mine, theirs *x509.Certificate, code string) ([]byte, error) {
	raw, err := hex.DecodeString(strings.Join(strings.Fields(code), ""))
	if err != nil || len(raw) != codeLength/2 {
		return nil, tv.ErrWrongCode
	}
	hash := sha256.New()
	for _, certificate := range []*x509.Certificate{mine, theirs} {
		key, ok := certificate.PublicKey.(*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("%w: its certificate is not RSA", tv.ErrProtocol)
		}
		hash.Write(key.N.Bytes())
		hash.Write(big.NewInt(int64(key.E)).Bytes())
	}
	hash.Write(raw[1:])
	secret := hash.Sum(nil)
	if secret[0] != raw[0] {
		return nil, tv.ErrWrongCode
	}
	return secret, nil
}

// Orders: remotemessage.proto in the same place.
const (
	configure    = 1
	setActive    = 2
	remoteError  = 3
	pingRequest  = 8
	pingResponse = 9
	keyInject    = 10
	remoteStart  = 40
	volumeLevel  = 50

	// What we take part in: ping, keys, power and volume. Not text, voice or opening apps.
	features = 1 | 2 | 32 | 64

	shortPress = 3

	keyVolumeUp   = 24
	keyVolumeDown = 25
	keyMute       = 164
	keySleep      = 223 // not 26, POWER, which turns a TV on when it is off
	keyWakeUp     = 224
	keyHDMI1      = 243 // and 2, 3 and 4 after it
)

// remote is a connection where the TV has said that it is ready.
type remote struct {
	*link
	on       bool
	model    string
	features uint64 // those both sides have
	volume   struct {
		known      bool
		level, max uint64
		muted      bool
		changes    int
	}
	refused bool
}

func (d *Driver) start(ctx context.Context, address netip.Addr, want string, seen *string) (*remote, error) {
	own, err := d.Own()
	if err != nil {
		return nil, err
	}
	l, err := d.dial(ctx, address, d.RemotePort, own, want, seen)
	if err != nil {
		return nil, err
	}
	r := &remote{link: l, features: features}
	started := false
	err = r.until(ctx, d.AnswerTime, func(fs fields) bool {
		started = started || fs.has(remoteStart)
		return started
	})
	if err != nil {
		l.close()
		return nil, err
	}
	return r, nil
}

func (d *Driver) open(ctx context.Context, set tv.Set) (*remote, error) {
	if set.Certificate == "" {
		return nil, tv.ErrCertificate
	}
	return d.start(ctx, set.Address, set.Certificate, nil)
}

// until reads and answers what the TV says until done, or with ErrTimeout when the time is up.
func (r *remote) until(ctx context.Context, limit time.Duration, done func(fields) bool) error {
	end := time.Now().Add(limit)
	for {
		left := time.Until(end)
		if left <= 0 {
			return tv.ErrTimeout
		}
		fs, err := r.receive(ctx, left)
		if err != nil {
			return err
		}
		if err := r.take(ctx, fs); err != nil {
			return err
		}
		if done(fs) {
			return nil
		}
	}
}

func (r *remote) take(ctx context.Context, fs fields) error {
	if in, ok := fs.message(configure); ok {
		if info, ok := in.message(2); ok {
			r.model = tv.Clean(info.text(2) + " " + info.text(1))
		}
		about := putText(putText(putText(putNumber(nil, 3, 1), 4, "1"), 5, "atvremote"), 6, "1.0.0")
		r.features &= in.number(1)
		if err := r.send(ctx, putBytes(nil, configure, putBytes(putNumber(nil, 1, r.features), 2, about))); err != nil {
			return err
		}
	}
	if fs.has(setActive) {
		if err := r.send(ctx, putBytes(nil, setActive, putNumber(nil, 1, r.features))); err != nil {
			return err
		}
	}
	if in, ok := fs.message(pingRequest); ok {
		if err := r.send(ctx, putBytes(nil, pingResponse, putNumber(nil, 1, in.number(1)))); err != nil {
			return err
		}
	}
	if in, ok := fs.message(remoteStart); ok {
		r.on = in.number(1) != 0
	}
	if in, ok := fs.message(volumeLevel); ok {
		v := &r.volume
		v.known, v.max, v.level, v.muted = in.number(6) > 0, in.number(6), in.number(7), in.number(8) != 0
		v.changes++
	}
	if fs.has(remoteError) {
		r.refused = true
	}
	return nil
}

func (r *remote) press(ctx context.Context, key uint64) error {
	return r.send(ctx, putBytes(nil, keyInject, putNumber(putNumber(nil, 1, key), 2, shortPress)))
}

// settle listens a little after a key, so that it gets there and the TV can object.
func (r *remote) settle(ctx context.Context, limit time.Duration, done func() bool) error {
	r.refused = false
	err := r.until(ctx, limit, func(fields) bool { return r.refused || done() })
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case r.refused:
		return tv.ErrNotSupported
	case errors.Is(err, tv.ErrTimeout):
		return tv.ErrUnconfirmed
	}
	return err
}

func (d *Driver) openOn(ctx context.Context, set tv.Set) (*remote, error) {
	r, err := d.open(ctx, set)
	if err != nil {
		return nil, err
	}
	if !r.on {
		r.close()
		return nil, tv.ErrOff
	}
	return r, nil
}

func (d *Driver) Status(ctx context.Context, set tv.Set) (tv.Status, error) {
	status := tv.Status{Volume: -1}
	r, err := d.open(ctx, set)
	if err != nil {
		return status, err
	}
	defer r.close()
	status.On = r.on
	if !r.on {
		return status, nil
	}
	if !r.volume.known {
		// The volume comes by itself right after the start.
		if err := r.settle(ctx, d.Settle, func() bool { return r.volume.known }); errors.Is(err, context.Canceled) {
			return status, err
		}
	}
	if v := r.volume; v.known && v.level <= v.max && v.max <= 1000 {
		status.Volume, status.Muted = int(v.level*100/v.max), v.muted
	}
	return status, nil
}

func (d *Driver) Power(ctx context.Context, set tv.Set, on bool) error {
	r, err := d.open(ctx, set)
	if err != nil {
		return err
	}
	defer r.close()
	if r.on == on {
		return nil
	}
	key, limit := uint64(keyWakeUp), d.OnTime
	if !on {
		key, limit = keySleep, d.OffTime
	}
	if err := r.press(ctx, key); err != nil {
		return err
	}
	err = r.until(ctx, limit, func(fields) bool { return r.on == on })
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, tv.ErrTimeout) && on:
		return tv.ErrDidNotTurnOn
	case errors.Is(err, tv.ErrUnreachable) && !on:
		return nil // some sets leave the network when they turn off
	case errors.Is(err, tv.ErrTimeout):
		// Or it has left without a word: then it does not answer now either.
		r.close()
		again, err := d.open(ctx, set)
		if err == nil {
			defer again.close()
			if again.on {
				return tv.ErrDidNotTurnOff
			}
		}
		if errors.Is(err, tv.ErrUnreachable) || errors.Is(err, tv.ErrTimeout) {
			return nil
		}
		return err
	}
	return err
}

// Inputs are the four there are keys for. The TV does not say how many it has, or which is shown.
func (d *Driver) Inputs(context.Context, tv.Set) ([]tv.Input, error) {
	var inputs []tv.Input
	for n := 1; n <= 4; n++ {
		inputs = append(inputs, tv.Input{ID: fmt.Sprintf("HDMI_%d", n), Name: fmt.Sprintf("HDMI %d", n), Port: n})
	}
	return inputs, nil
}

func (d *Driver) SetInput(ctx context.Context, set tv.Set, wanted string) error {
	inputs, _ := d.Inputs(ctx, set)
	in, err := tv.FindInput(inputs, wanted)
	if err != nil {
		return err
	}
	r, err := d.openOn(ctx, set)
	if err != nil {
		return err
	}
	defer r.close()
	if err := r.press(ctx, keyHDMI1+uint64(in.Port)-1); err != nil {
		return err
	}
	return r.settle(ctx, d.Settle, func() bool { return false })
}

func (d *Driver) Volume(ctx context.Context, set tv.Set, change tv.VolumeChange, _ int) error {
	keys := map[tv.VolumeChange]uint64{tv.VolumeUp: keyVolumeUp, tv.VolumeDown: keyVolumeDown, tv.Mute: keyMute, tv.Unmute: keyMute}
	key, ok := keys[change]
	if !ok {
		return tv.ErrNotSupported
	}
	r, err := d.openOn(ctx, set)
	if err != nil {
		return err
	}
	defer r.close()
	if key == keyMute {
		// The key toggles, so it is only pressed when the TV has said that it is needed.
		if !r.volume.known {
			if err := r.settle(ctx, d.VolumeAnswer, func() bool { return r.volume.known }); err != nil && !errors.Is(err, tv.ErrUnconfirmed) {
				return err
			}
		}
		if !r.volume.known {
			return tv.ErrNotSupported
		}
		if r.volume.muted == (change == tv.Mute) {
			return nil
		}
	}
	before := r.volume.changes
	if err := r.press(ctx, key); err != nil {
		return err
	}
	return r.settle(ctx, d.VolumeAnswer, func() bool { return r.volume.changes > before })
}
