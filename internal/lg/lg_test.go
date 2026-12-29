package lg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mathias7799/barbox-tv/internal/lg/lgtest"
	"github.com/mathias7799/barbox-tv/internal/private"
	"github.com/mathias7799/barbox-tv/internal/tv"
)

type person struct{ asked int }

func (p *person) AcceptOnTV() { p.asked++ }
func (p *person) CodeFromTV(context.Context, bool) (string, error) {
	return "", errors.New("LG has no code")
}

func driver(v *lgtest.TV, unencrypted bool) *Driver {
	d := New(private.Dialer{Allow: netip.Addr.IsLoopback, Timeout: 4 * time.Second}, func(context.Context, []string, netip.Addr) error { return nil })
	d.Port, d.OldPort = int(v.Address().Port()), 1
	if unencrypted {
		d.Port, d.OldPort = d.OldPort, d.Port
	}
	// Windows takes two seconds to say that nobody is at a port, so what waits for that has time enough.
	d.RequestTime, d.AcceptTime, d.OnTime, d.OffTime = 5*time.Second, 500*time.Millisecond, 700*time.Millisecond, 4*time.Second
	d.Pause, d.WakeAgain = 20*time.Millisecond, 50*time.Millisecond
	return d
}

func paired(t *testing.T) (*lgtest.TV, *Driver, tv.Set) {
	t.Helper()
	v := lgtest.New(t, false)
	d := driver(v, false)
	set, err := d.Pair(t.Context(), v.Address().Addr(), &person{})
	if err != nil {
		t.Fatal(err)
	}
	return v, d, set
}

func TestPair(t *testing.T) {
	v := lgtest.New(t, false)
	d := driver(v, false)
	p := &person{}
	set, err := d.Pair(t.Context(), v.Address().Addr(), p)
	if err != nil {
		t.Fatal(err)
	}
	if p.asked != 1 || set.Key != "key-1" || len(set.Certificate) != 64 || set.Unencrypted || set.Identity != "uuid-of-the-first" {
		t.Errorf("%+v, asked %d", set, p.asked)
	}
	if set.Model != "OLED55C1[31m" || !slices.Equal(set.MACs, []string{lgtest.WiredMAC, lgtest.WifiMAC}) {
		t.Errorf("model %q, cards %v", set.Model, set.MACs)
	}
}

func TestPairRefusedAndUnanswered(t *testing.T) {
	v := lgtest.New(t, false)
	d := driver(v, false)
	v.Set(func(v *lgtest.TV) { v.Answer = "refuse" })
	if _, err := d.Pair(t.Context(), v.Address().Addr(), &person{}); !errors.Is(err, tv.ErrRefused) {
		t.Errorf("refused: %v", err)
	}
	v.Set(func(v *lgtest.TV) { v.Answer = "" })
	if _, err := d.Pair(t.Context(), v.Address().Addr(), &person{}); !errors.Is(err, tv.ErrTimeout) {
		t.Errorf("nobody there: %v", err)
	}
}

func TestOldSetWithoutEncryption(t *testing.T) {
	v := lgtest.New(t, true)
	d := driver(v, true)
	set, err := d.Pair(t.Context(), v.Address().Addr(), &person{})
	if err != nil || !set.Unencrypted || set.Certificate != "" {
		t.Fatalf("%+v, %v", set, err)
	}
	if status, err := d.Status(t.Context(), set); err != nil || !status.On {
		t.Error(status, err)
	}
}

// A set that was paired with encryption is never spoken to without it.
func TestNoWayBackToUnencrypted(t *testing.T) {
	v, d, set := paired(t)
	v.Leave()
	open := lgtest.New(t, true)
	open.Set(func(o *lgtest.TV) { o.Keys[set.Key] = true })
	d.OldPort = int(open.Address().Port())
	if _, err := d.Status(t.Context(), set); !errors.Is(err, tv.ErrUnreachable) {
		t.Error(err)
	}
	if got := open.Orders(); len(got) != 0 {
		t.Errorf("it was told %v", got)
	}
}

func TestChangedCertificate(t *testing.T) {
	v, d, set := paired(t)
	before := len(v.Orders())
	v.NewCertificate()
	for name, err := range map[string]error{
		"status": second(d.Status(t.Context(), set)), "on": d.Power(t.Context(), set, true), "off": d.Power(t.Context(), set, false), "input": d.SetInput(t.Context(), set, "2"),
	} {
		if !errors.Is(err, tv.ErrCertificate) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := v.Orders()[before:]; len(got) != 0 {
		t.Errorf("the stranger was told %v", got)
	}
	set.Certificate = ""
	if err := second(d.Status(t.Context(), set)); !errors.Is(err, tv.ErrCertificate) {
		t.Errorf("no certificate in the settings: %v", err)
	}
}

func second[T any](_ T, err error) error { return err }

// Two LG sets may show the same certificate. The key still goes only to the one that gave it.
func TestAnotherTVAtTheAddress(t *testing.T) {
	v, d, set := paired(t)
	v.Set(func(v *lgtest.TV) { v.UUID = "uuid-of-another" })
	before := len(v.Orders())
	if err := second(d.Status(t.Context(), set)); !errors.Is(err, tv.ErrOtherTV) {
		t.Error(err)
	}
	if got := v.Orders()[before:]; !slices.Equal(got, []string{"hello "}) {
		t.Errorf("the other one was told %v", got)
	}
}

func TestForgottenByTheTV(t *testing.T) {
	v, d, set := paired(t)
	v.Set(func(v *lgtest.TV) { clear(v.Keys); v.Answer = "" })
	if err := second(d.Status(t.Context(), set)); !errors.Is(err, tv.ErrNotPaired) {
		t.Error(err)
	}
}

func TestInput(t *testing.T) {
	v, d, set := paired(t)
	inputs, err := d.Inputs(t.Context(), set)
	if err != nil || len(inputs) != 3 || !inputs[0].Current || inputs[0].Name != "Fodbold" || inputs[2].Name != "HDMI_3" {
		t.Fatal(inputs, err)
	}
	if err := d.SetInput(t.Context(), set, "hdmi 2"); err != nil {
		t.Fatal(err)
	}
	if status, err := d.Status(t.Context(), set); err != nil || status.Input != "HDMI 2" {
		t.Error(status, err)
	}
	if err := d.SetInput(t.Context(), set, "HDMI 4"); !errors.Is(err, tv.ErrUnknownInput) {
		t.Error(err)
	}
	v.Set(func(v *lgtest.TV) { v.Power = "Active Standby" })
	if err := d.SetInput(t.Context(), set, "1"); !errors.Is(err, tv.ErrOff) {
		t.Error(err)
	}
}

func TestVolume(t *testing.T) {
	v, d, set := paired(t)
	for _, step := range []struct {
		change tv.VolumeChange
		level  int
		want   int
		muted  bool
	}{{tv.VolumeUp, 0, 13, false}, {tv.VolumeDown, 0, 12, false}, {tv.VolumeTo, 30, 30, false}, {tv.Mute, 0, 30, true}, {tv.Unmute, 0, 30, false}} {
		if err := d.Volume(t.Context(), set, step.change, step.level); err != nil {
			t.Fatal(err)
		}
		for _, old := range []bool{false, true} {
			v.Set(func(v *lgtest.TV) { v.OldVolume = old })
			if status, err := d.Status(t.Context(), set); err != nil || status.Volume != step.want || status.Muted != step.muted {
				t.Errorf("%+v: %+v, %v", step, status, err)
			}
		}
	}
	if err := d.Volume(t.Context(), set, tv.VolumeTo, 101); !errors.Is(err, tv.ErrNotSupported) {
		t.Error(err)
	}
}

func TestOff(t *testing.T) {
	v, d, set := paired(t)
	if err := d.Power(t.Context(), set, false); err != nil {
		t.Fatal(err)
	}
	// Once more: no order may be sent, because it would turn the TV on again.
	if err := d.Power(t.Context(), set, false); err != nil {
		t.Fatal(err)
	}
	if status, err := d.Status(t.Context(), set); err != nil || status.On {
		t.Error(status, err)
	}
	v.Set(func(v *lgtest.TV) { v.Power, v.StaysOn = "Active", true })
	d.OffTime = 300 * time.Millisecond
	if err := d.Power(t.Context(), set, false); !errors.Is(err, tv.ErrDidNotTurnOff) {
		t.Error(err)
	}
}

func TestOffAndGone(t *testing.T) {
	v, d, set := paired(t)
	v.Set(func(v *lgtest.TV) { v.Deep = true })
	if err := d.Power(t.Context(), set, false); err != nil {
		t.Error(err)
	}
	if err := second(d.Status(t.Context(), set)); !errors.Is(err, tv.ErrUnreachable) {
		t.Error(err)
	}
}

func TestGoesBeforeItAnswers(t *testing.T) {
	v, d, set := paired(t)
	v.Set(func(v *lgtest.TV) { v.HangUpAt = turnOff })
	if err := d.Power(t.Context(), set, false); err != nil {
		t.Errorf("off: %v", err)
	}
	v.Arrive()
	v.Set(func(v *lgtest.TV) { v.HangUpAt = switchInput })
	if err := d.SetInput(t.Context(), set, "2"); !errors.Is(err, tv.ErrUnreachable) {
		t.Errorf("input: %v", err)
	}
}

func TestOn(t *testing.T) {
	v, d, set := paired(t)
	calls := 0
	d.Wake = func(_ context.Context, macs []string, address netip.Addr) error {
		calls++
		if !slices.Equal(macs, set.MACs) || address != set.Address {
			t.Errorf("woke %v at %v", macs, address)
		}
		return nil
	}
	if err := d.Power(t.Context(), set, true); err != nil || calls != 0 {
		t.Errorf("already on: %v, %d calls", err, calls)
	}

	v.Leave()
	if err := d.Power(t.Context(), set, true); !errors.Is(err, tv.ErrDidNotTurnOn) || calls < 1 || (calls < 2 && runtime.GOOS != "windows") {
		t.Errorf("stays off: %v, %d calls", err, calls)
	}

	// Comes on the network first, refuses while it starts, says standby, and then is on.
	d.OnTime, calls = 10*time.Second, 0
	d.Wake = func(context.Context, []string, netip.Addr) error {
		if calls++; calls > 1 {
			return nil
		}
		time.AfterFunc(50*time.Millisecond, func() {
			v.Set(func(v *lgtest.TV) { v.Power, v.Starting = "Active Standby", 2 })
			v.Arrive()
		})
		time.AfterFunc(400*time.Millisecond, func() { v.Set(func(v *lgtest.TV) { v.Power = "Active" }) })
		return nil
	}
	if err := d.Power(t.Context(), set, true); err != nil {
		t.Error(err)
	}

	v.Set(func(v *lgtest.TV) { v.Power = "Suspend" })
	set.MACs = nil
	if err := d.Power(t.Context(), set, true); !errors.Is(err, tv.ErrNoMAC) {
		t.Error(err)
	}
}

func TestPowerStateNotTold(t *testing.T) {
	v, d, set := paired(t)
	v.Set(func(v *lgtest.TV) { v.NoState = true })
	if status, err := d.Status(t.Context(), set); err != nil || !status.On {
		t.Error(status, err)
	}
	v.Set(func(v *lgtest.TV) { v.Power = "Active Standby" })
	if status, err := d.Status(t.Context(), set); err != nil || status.On {
		t.Error(status, err)
	}
}

func TestStates(t *testing.T) {
	for _, c := range []struct {
		state, processing string
		on                bool
	}{
		{"Active", "", true}, {"Screen Off", "", true}, {"Screen Saver", "", true}, {"", "", false}, {"Active Standby", "", false}, {"Suspend", "", false},
		{"Power Off", "", false}, {"Active", "Request Power Off", false}, {"Active", "Prepare Suspend", false}, {"Active", "Screen On", true},
	} {
		if got := stateIsOn(c.state, c.processing); got != c.on {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestSlowAndSilent(t *testing.T) {
	v, d, set := paired(t)
	v.Set(func(v *lgtest.TV) { v.Slow = 50 * time.Millisecond })
	if err := second(d.Status(t.Context(), set)); err != nil {
		t.Errorf("slow: %v", err)
	}
	d.RequestTime = 100 * time.Millisecond
	v.Set(func(v *lgtest.TV) { v.Slow = 400 * time.Millisecond })
	if err := second(d.Status(t.Context(), set)); !errors.Is(err, tv.ErrTimeout) {
		t.Errorf("too slow: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	d.RequestTime = time.Minute
	time.AfterFunc(50*time.Millisecond, cancel)
	if err := second(d.Status(ctx, set)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestGarbage(t *testing.T) {
	v, d, set := paired(t)
	d.RequestTime = 300 * time.Millisecond
	for name, raw := range map[string]string{
		"not json": "\x00\xff{{{", "empty": "", "another id": `{"id":"x","type":"registered"}`, "another type": `{"id":"register_0","type":"surprise"}`,
		"list": `[1,2]`, "registered without anything": `{"id":"register_0","type":"registered"}`, "deep": strings.Repeat("[", 100000),
	} {
		v.Set(func(v *lgtest.TV) { v.Raw = []byte(raw) })
		if err := second(d.Status(t.Context(), set)); err == nil {
			t.Errorf("%s: taken for an answer", name)
		}
	}
	v.Set(func(v *lgtest.TV) { v.Raw = bytes.Repeat([]byte(" "), maxMessage+1) })
	if err := second(d.Status(t.Context(), set)); !errors.Is(err, tv.ErrProtocol) {
		t.Errorf("oversized: %v", err)
	}
}

func TestRedirect(t *testing.T) {
	v, d, set := paired(t)
	visited := false
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { visited = true }))
	defer elsewhere.Close()
	v.Set(func(v *lgtest.TV) { v.Redirect = elsewhere.URL })
	if err := second(d.Status(t.Context(), set)); !errors.Is(err, tv.ErrProtocol) || visited {
		t.Errorf("%v, visited %v", err, visited)
	}
}

func TestOutsideThePrivateNetwork(t *testing.T) {
	d := New(private.New(), nil)
	for _, address := range []string{"8.8.8.8", "127.0.0.1", "2001:db8::1"} {
		a := netip.MustParseAddr(address)
		if _, err := d.Pair(t.Context(), a, &person{}); !errors.Is(err, tv.ErrNotPrivate) {
			t.Errorf("pair %s: %v", address, err)
		}
		if err := d.Power(t.Context(), tv.Set{Address: a, Certificate: "x", MACs: []string{lgtest.WiredMAC}}, true); !errors.Is(err, tv.ErrNotPrivate) {
			t.Errorf("on %s: %v", address, err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"id":"register_0","type":"registered","payload":{"client-key":"k"}}`))
	f.Add([]byte(`{"id":7,"type":"error","error":"403 cancelled","payload":""}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		m, err := parse(raw)
		if err != nil {
			return
		}
		if m.Error != tv.Clean(m.Error) {
			t.Errorf("%q can reach the screen", m.Error)
		}
		newRefusal(m.Error)
		if m.Payload != nil && !json.Valid(m.Payload) {
			t.Error("a payload that is not JSON")
		}
	})
}
