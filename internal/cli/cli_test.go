package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mathias7799/barbox-tv/internal/googletv"
	"github.com/mathias7799/barbox-tv/internal/googletv/googletvtest"
	"github.com/mathias7799/barbox-tv/internal/lan"
	"github.com/mathias7799/barbox-tv/internal/lg"
	"github.com/mathias7799/barbox-tv/internal/lg/lgtest"
	"github.com/mathias7799/barbox-tv/internal/private"
	"github.com/mathias7799/barbox-tv/internal/store"
)

// The whole program from the command line, with one stand-in of each brand.
type bar struct {
	t      *testing.T
	app    App
	lg     *lgtest.TV
	google *googletvtest.TV
	found  []lan.Found
	in     func() string
}

func open(t *testing.T) *bar {
	b := &bar{t: t, lg: lgtest.New(t, false), google: googletvtest.New(t, lgtest.Certificate(t))}
	b.lg.MoveTo("127.0.0.2")
	dialer := private.Dialer{Allow: netip.Addr.IsLoopback, Timeout: 3 * time.Second}
	l := lg.New(dialer, func(context.Context, []string, netip.Addr) error {
		b.lg.Set(func(v *lgtest.TV) { v.Power = "Active" })
		return nil
	})
	l.Port, l.OldPort, l.Pause, l.AcceptTime = int(b.lg.Address().Port()), 1, 20*time.Millisecond, time.Second
	own := lgtest.Certificate(t)
	g := googletv.New(dialer, func() (tls.Certificate, error) { return own, nil })
	g.PairPort, g.RemotePort, g.Settle = int(b.google.PairAt().Port()), int(b.google.RemoteAt().Port()), 100*time.Millisecond
	b.app = App{
		Version: "test", Store: store.At(t.TempDir()), Allow: netip.Addr.IsLoopback, Brands: []Brand{{l, "LG"}, {g, "Google TV"}},
		Find: func(context.Context) ([]lan.Found, error) { return b.found, nil },
	}
	b.in = func() string { return "" }
	return b
}

// lazy is asked only when the program reads, so that the code on the TV is there by then.
type lazy struct {
	text func() string
	r    io.Reader
}

func (l *lazy) Read(p []byte) (int, error) {
	if l.r == nil {
		l.r = strings.NewReader(l.text())
	}
	return l.r.Read(p)
}

func (b *bar) run(want int, says []string, args ...string) string {
	b.t.Helper()
	var out bytes.Buffer
	b.app.Out, b.app.In = &out, &lazy{text: b.in}
	if got := b.app.Run(b.t.Context(), args); got != want {
		b.t.Errorf("%q ended with %d, want %d:\n%s", args, got, want, out.String())
	}
	for _, s := range says {
		if !strings.Contains(out.String(), s) {
			b.t.Errorf("%q does not say %q:\n%s", args, s, out.String())
		}
	}
	return out.String()
}

func TestAnEvening(t *testing.T) {
	b := open(t)
	b.found = []lan.Found{{Brand: "googletv", Address: netip.MustParseAddr("127.0.0.1"), Name: "Stue"}, {Brand: "lg", Address: netip.MustParseAddr("127.0.0.2")}}
	b.run(0, []string{"not paired: barbox-tv pair 127.0.0.1", "not paired: barbox-tv pair 127.0.0.2", "Stue"}, "find")

	b.run(0, []string{"Pairing with LG", "Say yes", "number 1: Above the bar"}, "pair", "127.0.0.2", "--name", "Above the bar")
	b.in = func() string { return "000000x\n" + b.google.Code() + "\n" }
	b.run(0, []string{"Pairing with Google TV", "Type the code", "does not fit", "number 2: TV 2"}, "pair", "127.0.0.1")
	b.run(0, []string{" 1: Above the bar", " 2: TV 2", "OLED55C1", "Nobody Stand-in"}, "list")
	b.run(0, []string{"127.0.0.1        Google TV  2: TV 2", "127.0.0.2        LG         1: Above the bar"}, "find")

	b.run(0, []string{"HDMI_1     Fodbold                  shown now", "HDMI_2"}, "input", "1")
	b.run(0, []string{"has switched input"}, "input", "Above the bar", "HDMI 2")
	b.run(0, []string{"is on", "Input: HDMI 2", "Sound: 12"}, "status", "above", "the", "bar")
	b.run(1, []string{"has no such input"}, "input", "1", "HDMI 9")
	b.run(0, []string{"does not say whether"}, "input", "2", "hdmi1")
	b.run(0, []string{"is changed"}, "volume", "1", "30")
	b.run(1, []string{"cannot do that"}, "volume", "2", "30")
	b.run(0, []string{"is changed"}, "volume", "2", "mute")
	b.run(0, []string{"Sound: muted"}, "status", "2")

	b.run(0, []string{"is off."}, "off", "1")
	b.run(1, []string{"is off."}, "input", "1", "1")
	b.run(0, []string{"is on."}, "on", "1")
	b.run(0, []string{"is off."}, "off", "2")
	b.run(0, []string{"is on."}, "on", "2")

	b.run(0, []string{"now called Terrasse"}, "name", "2", "Terrasse")
	b.run(1, []string{"already has that name"}, "name", "1", "terrasse")
	b.run(0, []string{"is forgotten"}, "forget", "terrasse")
	b.run(1, []string{"do not know that TV"}, "on", "terrasse")
}

func TestANewAddress(t *testing.T) {
	b := open(t)
	b.run(0, nil, "pair", "127.0.0.2")
	b.lg.MoveTo("127.0.0.3")
	b.run(1, []string{"does not answer", "barbox-tv find"}, "status", "1")
	b.found = []lan.Found{{Brand: "lg", Address: netip.MustParseAddr("127.0.0.3")}}
	b.run(0, []string{"new address, was 127.0.0.2"}, "find")
	b.run(0, []string{"is on"}, "status", "1")
	// Another TV has got the address. It is not taken for ours.
	b.lg.Set(func(v *lgtest.TV) { v.UUID = "somebody else" })
	b.run(0, []string{"not paired: barbox-tv pair 127.0.0.3"}, "find")
	b.run(1, []string{"Another TV answers"}, "off", "1")
	b.lg.NewCertificate()
	b.run(1, []string{"another certificate", "nothing was sent"}, "off", "1")
}

func TestRefusesBeforeAnybodyIsAsked(t *testing.T) {
	b := open(t)
	b.run(0, nil, "pair", "127.0.0.2", "--name", "Bar")
	before := len(b.lg.Orders())
	b.app.Allow = private.Address
	b.run(1, []string{"not on a private network"}, "pair", "8.8.8.8")
	b.run(1, []string{"not on a private network"}, "pair", "127.0.0.2")
	b.app.Allow = netip.Addr.IsLoopback
	b.run(1, []string{"Give the TV's address"}, "pair", "example.com")
	b.run(1, []string{"looks like this"}, "pair", "127.0.0.2", "--mac", "x")
	b.run(1, []string{"already has that name"}, "pair", "127.0.0.1", "--name", "BAR")
	b.run(1, []string{"does not know that brand"}, "pair", "127.0.0.2", "--brand", "sony")
	for _, args := range [][]string{{"pair"}, {"pair", "--name"}, {"pair", "127.0.0.2", "--name"}, {"pair", "--key", "x"}, {"on"}, {"volume", "1"}, {"volume", "1", "101"}, {"input"}, {"turn"}, {"find", "x"}} {
		b.run(2, []string{"barbox-tv find"}, args...)
	}
	if after := len(b.lg.Orders()); after != before {
		t.Errorf("the TV was asked %v", b.lg.Orders()[before:])
	}
	// Again, with the same name and a card of its own: the same number.
	b.run(0, []string{"number 1: Bar"}, "pair", "Bar", "--name", "Bar", "--mac", "AA-BB-CC-DD-EE-FF")
	if s, _ := b.app.Store.Load(); len(s.Sets) != 1 || s.Sets[0].MACs[0] != "aa:bb:cc:dd:ee:ff" {
		t.Errorf("%+v", s.Sets)
	}
}

func TestPairingThatFails(t *testing.T) {
	b := open(t)
	b.lg.Set(func(v *lgtest.TV) { v.Answer = "refuse" })
	b.run(1, []string{"refused the pairing", "Technical: "}, "pair", "127.0.0.2")
	b.run(1, []string{"No code came"}, "pair", "127.0.0.1")
	b.run(1, []string{"no LG or Google TV"}, "pair", "127.0.0.9")
	if _, err := os.Stat(b.app.Store.File()); err == nil {
		t.Error("something was written down")
	}
}

// Danish and English must take the same values in the same order: a wrong one shows as %! in the text.
func TestDanish(t *testing.T) {
	b := open(t)
	b.app.Danish = true
	b.found = []lan.Found{{Brand: "lg", Address: netip.MustParseAddr("127.0.0.2")}}
	all := b.run(0, []string{"ikke parret"}, "find")
	all += b.run(0, []string{"Parret. Fjernsynet er nummer 1: TV 1"}, "pair", "127.0.0.2")
	all += b.run(0, []string{"TV 1 er tændt"}, "status", "1")
	all += b.run(0, []string{"vises nu"}, "input", "1")
	all += b.run(1, []string{"Den indgang har TV 1 ikke"}, "input", "1", "x")
	all += b.run(0, []string{"TV 1 er slukket."}, "off", "1")
	all += b.run(0, []string{"TV 1 er tændt."}, "on", "1")
	b.lg.NewCertificate()
	all += b.run(1, []string{"et andet certifikat", "Teknisk: "}, "status", "1")
	all += b.run(2, []string{"tænder og slukker"}, "vis")
	if strings.Contains(all, "%!") {
		t.Error(all)
	}
}

func TestNothingSecretIsShown(t *testing.T) {
	b := open(t)
	all := b.run(0, nil, "pair", "127.0.0.2")
	b.lg.Set(func(v *lgtest.TV) { clear(v.Keys); v.Answer = "refuse" })
	all += b.run(0, nil, "list") + b.run(1, []string{"no longer knows"}, "status", "1")
	if strings.Contains(all, "key-1") {
		t.Error(all)
	}
}

func TestLicences(t *testing.T) {
	b := open(t)
	b.run(0, []string{"coder/websocket", "Copyright (c) 2025 Coder", "Go Authors"}, "licences")
	b.run(0, []string{"barbox-tv test"}, "version")
}
