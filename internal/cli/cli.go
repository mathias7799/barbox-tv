// Package cli is the program as people use it: from the command line, in Danish or English.
package cli

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/mathias7799/barbox-tv/internal/lan"
	"github.com/mathias7799/barbox-tv/internal/store"
	"github.com/mathias7799/barbox-tv/internal/tv"
)

//go:embed THIRD-PARTY.txt
var thirdParty string

// Brand is a driver and what people call it.
type Brand struct {
	tv.Driver
	Label string
}

type App struct {
	Out     io.Writer
	In      io.Reader
	Danish  bool
	Version string
	Store   *store.Store
	Brands  []Brand
	Find    func(context.Context) ([]lan.Found, error)
	Allow   func(netip.Addr) bool

	in *bufio.Reader
}

var errUsage = errors.New("usage")

func (a *App) say(danish, english string, args ...any) {
	fmt.Fprintf(a.Out, a.pick(danish, english)+"\n", args...)
}

func (a *App) pick(danish, english string) string {
	if a.Danish {
		return danish
	}
	return english
}

// Run does one command and returns what the program ends with: 0 done, 1 not done, 2 not understood.
func (a *App) Run(ctx context.Context, args []string) int {
	a.in = bufio.NewReader(a.In)
	verb, rest := "help", []string(nil)
	if len(args) > 0 {
		verb, rest = args[0], args[1:]
	}
	var err error
	switch verb {
	case "find":
		err = a.find(ctx, rest)
	case "pair":
		err = a.pair(ctx, rest)
	case "on", "off":
		err = a.power(ctx, rest, verb == "on")
	case "input":
		err = a.input(ctx, rest)
	case "volume":
		err = a.volume(ctx, rest)
	case "status":
		err = a.status(ctx, rest)
	case "list":
		err = a.list(rest)
	case "name":
		err = a.name(rest)
	case "forget":
		err = a.forget(rest)
	case "version", "--version":
		fmt.Fprintln(a.Out, "barbox-tv "+a.Version)
	case "licences", "licenses":
		fmt.Fprint(a.Out, thirdParty)
	case "help", "--help", "-h":
		a.help()
	default:
		err = errUsage
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		a.help()
		return 2
	}
	a.explain(err)
	return 1
}

func (a *App) help() {
	a.say(`barbox-tv tænder og slukker barens fjernsyn og skifter deres indgang over jeres eget netværk.

  barbox-tv find                       find fjernsyn på netværket (LG og Google TV)
  barbox-tv pair <adresse>             par et fjernsyn, mens I står foran det
        --name "Over baren"            giv det et navn med det samme
        --mac aa:bb:cc:dd:ee:ff        netkortets adresse, hvis fjernsynet ikke selv oplyser den
        --brand lg eller googletv      hvis mærket ikke bliver genkendt
  barbox-tv on <tv>                    tænd
  barbox-tv off <tv>                   sluk
  barbox-tv input <tv>                 vis indgangene
  barbox-tv input <tv> "HDMI 2"        skift indgang
  barbox-tv volume <tv> up             lydstyrke: up, down, mute, unmute eller 0-100
  barbox-tv status <tv>                er det tændt?
  barbox-tv list                       de fjernsyn, der er parret
  barbox-tv name <tv> "Nyt navn"       giv et fjernsyn et nyt navn
  barbox-tv forget <tv>                glem et fjernsyn
  barbox-tv version, licences

<tv> er nummeret fra "list", navnet eller adressen.`,
		`barbox-tv turns the bar's TVs on and off and switches their input over your own network.

  barbox-tv find                       find TVs on the network (LG and Google TV)
  barbox-tv pair <address>             pair a TV while you stand in front of it
        --name "Above the bar"         give it a name right away
        --mac aa:bb:cc:dd:ee:ff        the network card's address, if the TV does not tell it
        --brand lg or googletv         if the brand is not recognised
  barbox-tv on <tv>                    turn on
  barbox-tv off <tv>                   turn off
  barbox-tv input <tv>                 show the inputs
  barbox-tv input <tv> "HDMI 2"        switch input
  barbox-tv volume <tv> up             volume: up, down, mute, unmute or 0-100
  barbox-tv status <tv>                is it on?
  barbox-tv list                       the TVs that are paired
  barbox-tv name <tv> "New name"       give a TV a new name
  barbox-tv forget <tv>                forget a TV
  barbox-tv version, licences

<tv> is the number from "list", the name or the address.`)
}

func (a *App) brand(id string) (Brand, error) {
	for _, b := range a.Brands {
		if b.Brand() == id {
			return b, nil
		}
	}
	return Brand{}, fmt.Errorf("%w: %q", errUnknownBrand, tv.Clean(id))
}

func (a *App) label(id string) string {
	if b, err := a.brand(id); err == nil {
		return b.Label
	}
	return tv.Clean(id)
}

// paired finds a paired TV and its driver.
func (a *App) paired(who string) (tv.Set, Brand, error) {
	settings, err := a.Store.Load()
	if err != nil {
		return tv.Set{}, Brand{}, err
	}
	set, err := settings.Find(who)
	if err != nil {
		return tv.Set{}, Brand{}, err
	}
	b, err := a.brand(set.Brand)
	return set, b, err
}

func (a *App) find(ctx context.Context, args []string) error {
	if len(args) != 0 {
		return errUsage
	}
	settings, err := a.Store.Load()
	if err != nil {
		return err
	}
	a.say("Leder efter fjernsyn på jeres netværk ...", "Looking for TVs on your network ...")
	found, err := a.Find(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", errCannotLook, err)
	}
	if len(found) == 0 {
		a.say(`Der svarede ingen. Fjernsynene skal være tændt og på samme netværk som denne computer, ikke på gæsternes wi-fi.
Kender I adressen, så prøv: barbox-tv pair <adresse>`,
			`Nobody answered. The TVs must be on, and on the same network as this computer, not on the guests' Wi-Fi.
If you know the address, try: barbox-tv pair <address>`)
		return nil
	}
	known := a.recognise(ctx, settings, found)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := a.follow(settings, found, known); err != nil {
		return err
	}
	for i, f := range found {
		address := f.Address.String()
		if set := known[i]; set != nil {
			a.say("%-16s %-10s %d: %s", "%-16s %-10s %d: %s", address, a.label(f.Brand), set.Number, set.Name)
			if set.Address != f.Address {
				a.say("%-16s   ny adresse, før %s. Den er rettet.", "%-16s   new address, was %s. It is corrected.", "", set.Address)
			}
			continue
		}
		a.say("%-16s %-10s %s", "%-16s %-10s %s", address, a.label(f.Brand), f.Name)
		a.say("%-16s   ikke parret: barbox-tv pair %s", "%-16s   not paired: barbox-tv pair %s", "", address)
	}
	return nil
}

// recognise says which paired TV each found one is. The TV is asked who it is, because addresses move around: the router
// may have given one TV's old address to another.
func (a *App) recognise(ctx context.Context, settings store.Settings, found []lan.Found) []*tv.Set {
	known := make([]*tv.Set, len(found))
	var wait sync.WaitGroup
	for i, f := range found {
		b, err := a.brand(f.Brand)
		if err != nil || !slices.ContainsFunc(settings.Sets, func(s tv.Set) bool { return s.Brand == f.Brand }) {
			continue
		}
		wait.Go(func() {
			identity, _ := b.Identify(ctx, f.Address)
			for _, set := range settings.Sets {
				same := set.Address == f.Address
				if identity != "" && set.Identity != "" {
					same = identity == set.Identity
				}
				if same && set.Brand == f.Brand {
					known[i] = &set
					return
				}
			}
		})
	}
	wait.Wait()
	return known
}

// follow writes down the new addresses.
func (a *App) follow(settings store.Settings, found []lan.Found, known []*tv.Set) error {
	moved := map[string]netip.Addr{}
	for i, set := range known {
		if set != nil && set.Address != found[i].Address && set.Identity != "" {
			moved[set.Brand+" "+set.Identity] = found[i].Address
		}
	}
	if len(moved) == 0 {
		return nil
	}
	return a.Store.Update(func(s *store.Settings) error {
		for i := range s.Sets {
			if to, ok := moved[s.Sets[i].Brand+" "+s.Sets[i].Identity]; ok {
				s.Sets[i].Address = to
			}
		}
		return nil
	})
}

func (a *App) pair(ctx context.Context, args []string) error {
	var where, name, mac, brand string
	for len(args) > 0 {
		option := map[string]*string{"--name": &name, "--mac": &mac, "--brand": &brand}[args[0]]
		switch {
		case option != nil && len(args) > 1 && args[1] != "":
			*option, args = args[1], args[2:]
		case option == nil && where == "" && !strings.HasPrefix(args[0], "-"):
			where, args = args[0], args[1:]
		default:
			return errUsage
		}
	}
	if where == "" {
		return errUsage
	}
	settings, err := a.Store.Load()
	if err != nil {
		return err
	}
	address, err := netip.ParseAddr(where)
	if err != nil {
		// A TV that is paired already may be called by its name.
		set, err := settings.Find(where)
		if err != nil {
			return errNotAddress
		}
		address = set.Address
	}
	if !a.Allow(address) {
		return tv.ErrNotPrivate
	}
	if mac != "" {
		card, err := net.ParseMAC(mac)
		if err != nil || len(card) != 6 {
			return errNotMAC
		}
		mac = card.String()
	}
	if name != "" {
		// Asked before somebody walks over to the TV. A TV that keeps its own name is let through by Add below.
		if at, err := settings.Find(address.String()); err != nil || !strings.EqualFold(at.Name, tv.Clean(name)) {
			if err := settings.CheckName(name); err != nil {
				return err
			}
		}
	}
	b, err := a.recogniseBrand(ctx, address, brand)
	if err != nil {
		return err
	}
	a.say("Parrer med %s på %s.", "Pairing with %s at %s.", b.Label, address)
	set, err := b.Pair(ctx, address, a)
	if err != nil {
		return err
	}
	if mac != "" {
		set.MACs = []string{mac}
	}
	if err := a.Store.Update(func(s *store.Settings) (err error) { set, err = s.Add(set, name); return err }); err != nil {
		return err
	}
	a.say("Parret. Fjernsynet er nummer %d: %s", "Paired. The TV is number %d: %s", set.Number, set.Name)
	if set.Unencrypted {
		a.say("Fjernsynet er så gammelt, at det taler ukrypteret. Andre på samme netværk kan i teorien lytte med og styre det.",
			"This TV is old and talks without encryption. Others on the same network could in theory listen in and control it.")
	}
	switch set.Brand {
	case "lg":
		if len(set.MACs) == 0 {
			a.say("Det oplyste ikke sin MAC-adresse, så det kan ikke tændes herfra. Find den i fjernsynets netværksmenu, og par igen med --mac.",
				"It did not tell its MAC address, so it cannot be turned on from here. Find it in the TV's network menu, and pair again with --mac.")
		} else {
			a.say("Skal det kunne tændes herfra, så slå Wake on LAN til i fjernsynets menu. Den hedder fx Mobile TV On eller Turn On Via Wi-Fi.",
				"To turn it on from here, enable Wake on LAN in the TV's menu. It is called something like Mobile TV On or Turn On Via Wi-Fi.")
		}
	case "googletv":
		a.say("Nogle Google TV forlader netværket, når de slukkes, og kan så ikke tændes herfra. Prøv det af.",
			"Some Google TV sets leave the network when they are turned off, and cannot be turned on from here. Try it.")
	}
	return nil
}

func (a *App) recogniseBrand(ctx context.Context, address netip.Addr, wanted string) (Brand, error) {
	if wanted != "" {
		return a.brand(strings.ToLower(wanted))
	}
	failed := make([]error, len(a.Brands))
	var wait sync.WaitGroup
	for i, b := range a.Brands {
		wait.Go(func() { _, failed[i] = b.Identify(ctx, address) })
	}
	wait.Wait()
	for i, b := range a.Brands {
		if failed[i] == nil {
			return b, nil
		}
	}
	return Brand{}, fmt.Errorf("%w: %w", errNoKnownTV, errors.Join(failed...))
}

// AcceptOnTV and CodeFromTV make the App the person who stands in front of the TV.
func (a *App) AcceptOnTV() {
	a.say("Fjernsynet spørger nu, om denne computer må styre det. Svar ja med fjernbetjeningen inden for to minutter.",
		"The TV now asks whether this computer may control it. Say yes with the remote control within two minutes.")
}

func (a *App) CodeFromTV(ctx context.Context, again bool) (string, error) {
	if again {
		a.say("Den kode passer ikke. Prøv igen.", "That code does not fit. Try again.")
	}
	fmt.Fprint(a.Out, a.pick("Skriv koden på fjernsynet (6 tegn): ", "Type the code on the TV (6 characters): "))
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		line, err := a.in.ReadString('\n')
		got <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		fmt.Fprintln(a.Out)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", tv.ErrTimeout
		}
		return "", ctx.Err()
	case g := <-got:
		if g.err != nil && strings.TrimSpace(g.line) == "" {
			return "", errNoCode
		}
		return g.line, nil
	}
}

func (a *App) power(ctx context.Context, args []string, on bool) error {
	if len(args) == 0 {
		return errUsage
	}
	set, b, err := a.paired(strings.Join(args, " "))
	if err != nil {
		return err
	}
	if on {
		a.say("Tænder %s ...", "Turning on %s ...", set.Name)
	} else {
		a.say("Slukker %s ...", "Turning off %s ...", set.Name)
	}
	if err := b.Power(ctx, set, on); err != nil {
		return about(set, err)
	}
	if on {
		a.say("%s er tændt.", "%s is on.", set.Name)
	} else {
		a.say("%s er slukket.", "%s is off.", set.Name)
	}
	return nil
}

func (a *App) input(ctx context.Context, args []string) error {
	if len(args) != 1 && len(args) != 2 {
		return errUsage
	}
	set, b, err := a.paired(args[0])
	if err != nil {
		return err
	}
	if len(args) == 2 {
		err := b.SetInput(ctx, set, args[1])
		if err == nil {
			a.say("%s har skiftet indgang.", "%s has switched input.", set.Name)
		}
		return a.sent(set, err)
	}
	inputs, err := b.Inputs(ctx, set)
	if err != nil {
		return about(set, err)
	}
	for _, in := range inputs {
		mark := ""
		if in.Current {
			mark = a.pick("vises nu", "shown now")
		}
		fmt.Fprintln(a.Out, strings.TrimRight(fmt.Sprintf("%-10s %-24s %s", in.ID, in.Name, mark), " "))
	}
	return nil
}

func (a *App) volume(ctx context.Context, args []string) error {
	if len(args) != 2 {
		return errUsage
	}
	change, ok := map[string]tv.VolumeChange{"up": tv.VolumeUp, "down": tv.VolumeDown, "mute": tv.Mute, "unmute": tv.Unmute}[args[1]]
	level := 0
	if !ok {
		var err error
		if level, err = strconv.Atoi(args[1]); err != nil || level < 0 || level > 100 {
			return errUsage
		}
		change = tv.VolumeTo
	}
	set, b, err := a.paired(args[0])
	if err != nil {
		return err
	}
	err = b.Volume(ctx, set, change, level)
	if err == nil {
		a.say("Lyden på %s er ændret.", "The sound on %s is changed.", set.Name)
	}
	return a.sent(set, err)
}

// sent is for orders that some TVs do not answer. That is said, and it is not a failure.
func (a *App) sent(set tv.Set, err error) error {
	if errors.Is(err, tv.ErrUnconfirmed) {
		a.say("Sendt til %s. Fjernsynet fortæller ikke, om det gjorde det, så kig på skærmen.",
			"Sent to %s. The TV does not say whether it did it, so look at the screen.", set.Name)
		return nil
	}
	return about(set, err)
}

func (a *App) status(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	set, b, err := a.paired(strings.Join(args, " "))
	if err != nil {
		return err
	}
	status, err := b.Status(ctx, set)
	if err != nil {
		return about(set, err)
	}
	if !status.On {
		a.say("%s er slukket.", "%s is off.", set.Name)
		return nil
	}
	a.say("%s er tændt.", "%s is on.", set.Name)
	if status.Input != "" {
		a.say("Indgang: %s", "Input: %s", status.Input)
	}
	switch {
	case status.Muted:
		a.say("Lyd: slået fra", "Sound: muted")
	case status.Volume >= 0:
		a.say("Lyd: %d", "Sound: %d", status.Volume)
	}
	return nil
}

func (a *App) list(args []string) error {
	if len(args) != 0 {
		return errUsage
	}
	settings, err := a.Store.Load()
	if err != nil {
		return err
	}
	if len(settings.Sets) == 0 {
		a.say("Ingen fjernsyn er parret endnu. Begynd med: barbox-tv find", "No TVs are paired yet. Start with: barbox-tv find")
	}
	for _, s := range settings.Sets {
		fmt.Fprintln(a.Out, strings.TrimRight(fmt.Sprintf("%2d: %-20s %-16s %-10s %s", s.Number, s.Name, s.Address, a.label(s.Brand), s.Model), " "))
	}
	return nil
}

func (a *App) name(args []string) error {
	if len(args) != 2 {
		return errUsage
	}
	var set tv.Set
	if err := a.Store.Update(func(s *store.Settings) (err error) { set, err = s.Rename(args[0], args[1]); return err }); err != nil {
		return err
	}
	a.say("Fjernsyn %d hedder nu %s.", "TV %d is now called %s.", set.Number, set.Name)
	return nil
}

func (a *App) forget(args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	var set tv.Set
	if err := a.Store.Update(func(s *store.Settings) (err error) { set, err = s.Forget(strings.Join(args, " ")); return err }); err != nil {
		return err
	}
	a.say("%s er glemt, og nøglen er slettet her. Fjernsynet kan stadig have computeren på sin egen liste.",
		"%s is forgotten, and its key is deleted here. The TV may still have this computer on its own list.", set.Name)
	return nil
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, s)
}
