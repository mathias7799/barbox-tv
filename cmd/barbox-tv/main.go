// barbox-tv turns a bar's TVs on and off and switches their input over the bar's own network. See README.md.
package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"os"
	"os/signal"

	"github.com/mathias7799/barbox-tv/internal/cli"
	"github.com/mathias7799/barbox-tv/internal/googletv"
	"github.com/mathias7799/barbox-tv/internal/lan"
	"github.com/mathias7799/barbox-tv/internal/lg"
	"github.com/mathias7799/barbox-tv/internal/private"
	"github.com/mathias7799/barbox-tv/internal/store"
)

var version = "dev" // set when it is built

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	settings, err := store.Default()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	dialer := private.New()
	app := cli.App{
		Out: os.Stdout, In: os.Stdin, Danish: cli.Danish(), Version: version, Store: settings, Allow: private.Address,
		// A new brand is one line here and one below.
		Brands: []cli.Brand{
			{Driver: lg.New(dialer, lan.NewWaker().Wake), Label: "LG"},
			{Driver: googletv.New(dialer, func() (tls.Certificate, error) { return ownCertificate(settings) }), Label: "Google TV"},
		},
		Find: lan.NewFinder([]lan.Kind{
			{Brand: lg.Brand, Target: "urn:lge-com:service:webos-second-screen:1"},
			{Brand: googletv.Brand, MDNS: "_androidtvremote2._tcp.local"},
		}).Find,
	}
	os.Exit(app.Run(ctx, os.Args[1:]))
}

// ownCertificate is made once and then kept: the TVs know this computer by it.
func ownCertificate(settings *store.Store) (tls.Certificate, error) {
	s, err := settings.Load()
	if err != nil {
		return tls.Certificate{}, err
	}
	if s.Certificate == "" {
		certificate, key, err := googletv.NewCertificate()
		if err != nil {
			return tls.Certificate{}, err
		}
		if err := settings.Update(func(now *store.Settings) error {
			if now.Certificate == "" { // unless another one of us was faster
				now.Certificate, now.PrivateKey = certificate, key
			}
			s = *now
			return nil
		}); err != nil {
			return tls.Certificate{}, err
		}
	}
	return googletv.ParseCertificate(s.Certificate, s.PrivateKey)
}
