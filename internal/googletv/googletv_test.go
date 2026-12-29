package googletv

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mathias7799/barbox-tv/internal/googletv/googletvtest"
	"github.com/mathias7799/barbox-tv/internal/private"
	"github.com/mathias7799/barbox-tv/internal/tv"
)

// The certificates are slow to make, so the tests share three: ours, the TV's and a stranger's.
var certificates = sync.OnceValue(func() (out [3]tls.Certificate) {
	for i := range out {
		c, k, _ := NewCertificate()
		out[i], _ = ParseCertificate(c, k)
	}
	return
})

type person struct {
	read func(try int) string
	asks []bool
}

func (p *person) AcceptOnTV() {}
func (p *person) CodeFromTV(_ context.Context, again bool) (string, error) {
	p.asks = append(p.asks, again)
	return p.read(len(p.asks)), nil
}

func newTV(t *testing.T) (*googletvtest.TV, *Driver) {
	v := googletvtest.New(t, certificates()[1])
	d := New(private.Dialer{Allow: netip.Addr.IsLoopback, Timeout: time.Second}, func() (tls.Certificate, error) { return certificates()[0], nil })
	d.PairPort, d.RemotePort = int(v.PairAt().Port()), int(v.RemoteAt().Port())
	d.AnswerTime, d.OnTime, d.OffTime, d.Settle, d.VolumeAnswer = 2*time.Second, 300*time.Millisecond, 300*time.Millisecond, 100*time.Millisecond, 200*time.Millisecond
	return v, d
}

func paired(t *testing.T) (*googletvtest.TV, *Driver, tv.Set) {
	t.Helper()
	v, d := newTV(t)
	set, err := d.Pair(t.Context(), v.PairAt().Addr(), &person{read: func(int) string { return v.Code() }})
	if err != nil {
		t.Fatal(err)
	}
	return v, d, set
}

func TestPair(t *testing.T) {
	_, d, set := paired(t)
	if set.Certificate != private.Fingerprint(certificates()[1].Certificate[0]) || set.Identity != set.Certificate || set.Model != "Nobody Stand-in" {
		t.Errorf("%+v", set)
	}
	if status, err := d.Status(t.Context(), set); err != nil || !status.On || status.Volume != 50 || status.Muted {
		t.Error(status, err)
	}
}

func TestWrongCode(t *testing.T) {
	v, d := newTV(t)
	pair := func(p *person) error {
		_, err := d.Pair(t.Context(), v.PairAt().Addr(), p)
		return err
	}
	// Mistyped, then right, in capitals and with a space: no need to start over.
	p := &person{read: func(try int) string {
		if try == 1 {
			return "zz1234"
		}
		return strings.ToUpper(v.Code()[:3]) + " " + v.Code()[3:]
	}}
	if err := pair(p); err != nil || !slices.Equal(p.asks, []bool{false, true}) {
		t.Errorf("%v, asked %v", err, p.asks)
	}
	// Wrong all the time.
	p = &person{read: func(int) string { return "12345" }}
	if err := pair(p); !errors.Is(err, tv.ErrWrongCode) || len(p.asks) != 3 {
		t.Errorf("%v, asked %d times", err, len(p.asks))
	}
	// Wrong, but the check happens to fit: only the TV can see it.
	p = &person{read: func(int) string { return passing(t, v.Code()) }}
	if err := pair(p); !errors.Is(err, tv.ErrWrongCode) {
		t.Error(err)
	}
}

func parsed(c tls.Certificate) *x509.Certificate {
	out, _ := x509.ParseCertificate(c.Certificate[0])
	return out
}

func hexCode(check, rest int) string { return fmt.Sprintf("%02x%04x", check, rest) }

// passing is a wrong code whose first two letters fit the rest.
func passing(t *testing.T, right string) string {
	mine, theirs := parsed(certificates()[0]), parsed(certificates()[1])
	for n := range 1 << 16 {
		for check := range 256 {
			code := hexCode(check, n)
			if code == right {
				continue
			}
			if _, err := secretFor(mine, theirs, code); err == nil {
				return code
			}
		}
	}
	t.Fatal("none")
	return ""
}

func TestPairCancelledAndRefused(t *testing.T) {
	v, d := newTV(t)
	v.Set(func(v *googletvtest.TV) { v.Cancel = true })
	if _, err := d.Pair(t.Context(), v.PairAt().Addr(), &person{read: func(int) string { return v.Code() }}); !errors.Is(err, tv.ErrRefused) {
		t.Errorf("cancelled: %v", err)
	}
	v.Set(func(v *googletvtest.TV) { v.BadStatus = 400 })
	if _, err := d.Pair(t.Context(), v.PairAt().Addr(), &person{}); !errors.Is(err, tv.ErrRefused) {
		t.Errorf("refused: %v", err)
	}
}

func TestNotPaired(t *testing.T) {
	v, d, set := paired(t)
	v.Forget()
	if _, err := d.Status(t.Context(), set); !errors.Is(err, tv.ErrNotPaired) {
		t.Error(err)
	}
	// It still shows who it is.
	if id, err := d.Identify(t.Context(), set.Address); err != nil || id != set.Identity {
		t.Error(id, err)
	}
}

func TestChangedCertificate(t *testing.T) {
	v, d, set := paired(t)
	v.SetCertificate(certificates()[2])
	if err := d.Power(t.Context(), set, false); !errors.Is(err, tv.ErrCertificate) {
		t.Error(err)
	}
	set.Certificate = ""
	if err := d.Power(t.Context(), set, false); !errors.Is(err, tv.ErrCertificate) {
		t.Errorf("no certificate in the settings: %v", err)
	}
	if keys := v.Keys(); len(keys) != 0 {
		t.Errorf("the stranger got keys %v", keys)
	}
}

func TestPower(t *testing.T) {
	v, d, set := paired(t)
	for _, on := range []bool{true, false, false, true, true} {
		if err := d.Power(t.Context(), set, on); err != nil {
			t.Fatal(on, err)
		}
		if status, err := d.Status(t.Context(), set); err != nil || status.On != on {
			t.Error(on, status, err)
		}
	}
	if keys := v.Keys(); !slices.Equal(keys, []int{223, 224}) {
		t.Errorf("keys %v", keys)
	}
	v.Set(func(v *googletvtest.TV) { v.StaysOn, v.StaysOff = true, true })
	if err := d.Power(t.Context(), set, false); !errors.Is(err, tv.ErrDidNotTurnOff) {
		t.Error(err)
	}
	v.Set(func(v *googletvtest.TV) { v.On = false })
	if err := d.Power(t.Context(), set, true); !errors.Is(err, tv.ErrDidNotTurnOn) {
		t.Error(err)
	}
}

func TestLeavesTheNetworkWhenOff(t *testing.T) {
	v, d, set := paired(t)
	v.Set(func(v *googletvtest.TV) { v.Deep = true })
	if err := d.Power(t.Context(), set, false); err != nil {
		t.Error(err)
	}
	if err := d.Power(t.Context(), set, true); !errors.Is(err, tv.ErrUnreachable) {
		t.Error(err)
	}
}

func TestLeavesWithoutAWord(t *testing.T) {
	v, d, set := paired(t)
	v.Set(func(v *googletvtest.TV) { v.Silent = true })
	if err := d.Power(t.Context(), set, false); err != nil {
		t.Error(err)
	}
	if err := d.Power(t.Context(), set, true); !errors.Is(err, tv.ErrDidNotTurnOn) {
		t.Error(err)
	}
}

func TestInput(t *testing.T) {
	v, d, set := paired(t)
	if err := d.SetInput(t.Context(), set, "hdmi 3"); !errors.Is(err, tv.ErrUnconfirmed) {
		t.Error(err)
	}
	if err := d.SetInput(t.Context(), set, "hdmi 5"); !errors.Is(err, tv.ErrUnknownInput) {
		t.Error(err)
	}
	v.Set(func(v *googletvtest.TV) { v.RefuseKey = true })
	if err := d.SetInput(t.Context(), set, "1"); !errors.Is(err, tv.ErrNotSupported) {
		t.Error(err)
	}
	if keys := v.Keys(); !slices.Equal(keys, []int{245, 243}) {
		t.Errorf("keys %v", keys)
	}
	v.Set(func(v *googletvtest.TV) { v.On = false })
	if err := d.SetInput(t.Context(), set, "1"); !errors.Is(err, tv.ErrOff) {
		t.Error(err)
	}
}

func TestVolume(t *testing.T) {
	v, d, set := paired(t)
	for _, change := range []tv.VolumeChange{tv.VolumeUp, tv.VolumeDown, tv.Mute, tv.Mute, tv.Unmute, tv.Unmute} {
		if err := d.Volume(t.Context(), set, change, 0); err != nil {
			t.Error(change, err)
		}
	}
	if err := d.Volume(t.Context(), set, tv.VolumeTo, 20); !errors.Is(err, tv.ErrNotSupported) {
		t.Error(err)
	}
	v.Set(func(v *googletvtest.TV) { v.NoVolume = true })
	if err := d.Volume(t.Context(), set, tv.VolumeUp, 0); !errors.Is(err, tv.ErrUnconfirmed) {
		t.Error(err)
	}
	// A key that toggles is not pressed blindly.
	if err := d.Volume(t.Context(), set, tv.Mute, 0); !errors.Is(err, tv.ErrNotSupported) {
		t.Error(err)
	}
	if keys := v.Keys(); !slices.Equal(keys, []int{24, 25, 164, 164, 24}) {
		t.Errorf("keys %v", keys)
	}
}

func TestSlowAndCancelled(t *testing.T) {
	v, d, set := paired(t)
	v.Set(func(v *googletvtest.TV) { v.Slow = 30 * time.Millisecond })
	if _, err := d.Status(t.Context(), set); err != nil {
		t.Error(err)
	}
	v.Set(func(v *googletvtest.TV) { v.Slow = 500 * time.Millisecond })
	d.AnswerTime = 100 * time.Millisecond
	if _, err := d.Status(t.Context(), set); !errors.Is(err, tv.ErrTimeout) {
		t.Error(err)
	}
	d.AnswerTime = time.Minute
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := d.Status(ctx, set); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestGarbage(t *testing.T) {
	v, d, set := paired(t)
	d.AnswerTime = 200 * time.Millisecond
	for name, c := range map[string]struct {
		raw  []byte
		want error
	}{
		"not protobuf":      {[]byte{3, 0xff, 0xff, 0xff}, tv.ErrProtocol},
		"far too long":      {binary.AppendUvarint(nil, 1<<40), tv.ErrProtocol},
		"a little too long": {binary.AppendUvarint(nil, maxMessage+1), tv.ErrProtocol},
		"endless length":    {bytes.Repeat([]byte{0x80}, 20), tv.ErrProtocol},
		"half a message":    {[]byte{100, 1, 2, 3}, tv.ErrTimeout},
		"empty messages":    {bytes.Repeat([]byte{0}, 1000), tv.ErrTimeout},
	} {
		v.Set(func(v *googletvtest.TV) { v.Raw = c.raw })
		if _, err := d.Status(t.Context(), set); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := d.Pair(t.Context(), set.Address, &person{}); err == nil {
			t.Errorf("%s while pairing: taken for an answer", name)
		}
	}
}

func TestOutsideThePrivateNetwork(t *testing.T) {
	d := New(private.New(), func() (tls.Certificate, error) { return certificates()[0], nil })
	for _, address := range []string{"8.8.8.8", "127.0.0.1"} {
		if _, err := d.Pair(t.Context(), netip.MustParseAddr(address), &person{}); !errors.Is(err, tv.ErrNotPrivate) {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(outer(pairRequest, putText(nil, 1, "atvremote")))
	f.Add([]byte{0x0d, 1, 2, 3, 4, 0x09, 1, 2, 3, 4, 5, 6, 7, 8, 8, 1})
	f.Fuzz(func(t *testing.T, raw []byte) {
		fs, err := decode(raw)
		if err != nil {
			return
		}
		for _, one := range fs {
			fs.number(one.number)
			fs.text(one.number)
			fs.message(one.number)
		}
	})
}

func FuzzReadMessage(f *testing.F) {
	f.Add([]byte{2, 8, 1})
	f.Fuzz(func(t *testing.T, raw []byte) {
		got, err := readMessage(bufio.NewReader(bytes.NewReader(raw)))
		if err == nil && len(got) > maxMessage {
			t.Error("too long")
		}
	})
}
