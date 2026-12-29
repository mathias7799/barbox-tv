// Package tv says what a TV is to the rest of the program, whatever its brand.
//
// A new brand is one Driver, one line in internal/discover for how it is found, and one line in cmd/barbox-tv. What a set
// cannot do is answered with ErrNotSupported: a HDMI matrix only has inputs, HDMI-CEC only the computer's own.
package tv

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"unicode"
)

// Set is one paired TV, as it is kept in the settings file.
type Set struct {
	Number  int        `json:"number"`
	Name    string     `json:"name"`
	Brand   string     `json:"brand"`
	Model   string     `json:"model,omitempty"`
	Address netip.Addr `json:"address"`
	// Identity is the TV's own name for itself. It tells two sets apart when the router has given them new addresses.
	Identity string `json:"identity,omitempty"`
	// Certificate is the SHA-256 of the certificate seen at pairing. Another one is refused.
	Certificate string `json:"certificate,omitempty"`
	// Unencrypted is set at pairing for an old set that has no encrypted port. It is never chosen later.
	Unencrypted bool `json:"unencrypted,omitempty"`
	// Key is what the TV gave us at pairing.
	Key string `json:"key,omitempty"`
	// MACs are the TV's network cards, for Wake on LAN.
	MACs []string `json:"macs,omitempty"`
}

// Input is one of a TV's inputs. ID is the TV's own name for it.
type Input struct {
	ID      string
	Name    string
	Port    int // the HDMI number, 0 when the TV does not say
	Current bool
}

type Status struct {
	On     bool
	Input  string // empty when the TV does not say
	Volume int    // -1 when the TV does not say
	Muted  bool
}

type VolumeChange int

const (
	VolumeUp VolumeChange = iota + 1
	VolumeDown
	Mute
	Unmute
	VolumeTo // the level is given beside it, 0 to 100
)

// Person is whoever stands in front of the TV during pairing.
type Person interface {
	// AcceptOnTV is called when the TV shows a question.
	AcceptOnTV()
	// CodeFromTV asks for the code on the TV. again is true when the last one was wrong.
	CodeFromTV(ctx context.Context, again bool) (string, error)
}

// Driver speaks one brand's language. Each call opens a connection of its own and closes it again.
type Driver interface {
	Brand() string
	// Identify says who is at the address, without pairing and without showing anything on the TV. An error means that no
	// TV of this brand answered; an empty identity that one did, but has no name of its own.
	Identify(ctx context.Context, address netip.Addr) (string, error)
	// Pair returns a Set without number and name.
	Pair(ctx context.Context, address netip.Addr, person Person) (Set, error)

	Status(ctx context.Context, set Set) (Status, error)
	// Power returns when the TV has said that it is on or off, or with an error.
	Power(ctx context.Context, set Set, on bool) error
	Inputs(ctx context.Context, set Set) ([]Input, error)
	// SetInput and Volume return ErrUnconfirmed when the order was delivered but the TV does not say what came of it.
	SetInput(ctx context.Context, set Set, id string) error
	Volume(ctx context.Context, set Set, change VolumeChange, level int) error
}

var (
	ErrUnreachable    = errors.New("the TV does not answer")
	ErrTimeout        = errors.New("the TV did not answer in time")
	ErrNotPaired      = errors.New("the TV does not know this computer")
	ErrRefused        = errors.New("the pairing was refused on the TV")
	ErrWrongCode      = errors.New("wrong code")
	ErrCertificate    = errors.New("another certificate than at pairing")
	ErrOtherTV        = errors.New("another TV answers at this address")
	ErrNotPrivate     = errors.New("not an address on a private network")
	ErrProtocol       = errors.New("the TV sent something that cannot be understood")
	ErrOff            = errors.New("the TV is off")
	ErrDidNotTurnOn   = errors.New("the TV did not turn on")
	ErrDidNotTurnOff  = errors.New("the TV did not turn off")
	ErrNoMAC          = errors.New("no network card address, so no Wake on LAN")
	ErrNotSupported   = errors.New("this TV cannot do that")
	ErrUnknownInput   = errors.New("the TV has no such input")
	ErrAmbiguousInput = errors.New("more than one input has that name")
	ErrUnconfirmed    = errors.New("sent, but the TV does not say whether it was done")
)

// Certificate, identity and pairing do not get better by trying again.
func Final(err error) bool {
	for _, final := range []error{ErrCertificate, ErrOtherTV, ErrNotPaired, ErrNotPrivate} {
		if errors.Is(err, final) {
			return true
		}
	}
	return false
}

// FindInput picks the input a person means: the TV's own id, its name, or a HDMI number ("2", "hdmi2", "HDMI 2").
func FindInput(inputs []Input, wanted string) (Input, error) {
	w := plain(wanted)
	if w == "" {
		return Input{}, ErrUnknownInput
	}
	for _, in := range inputs {
		if plain(in.ID) == w {
			return in, nil
		}
	}
	for _, same := range []func(Input) bool{
		func(in Input) bool { return plain(in.Name) == w },
		func(in Input) bool {
			return in.Port > 0 && strings.HasPrefix(plain(in.ID), "hdmi") && strings.TrimPrefix(w, "hdmi") == fmt.Sprint(in.Port)
		},
	} {
		var hits []Input
		for _, in := range inputs {
			if same(in) {
				hits = append(hits, in)
			}
		}
		switch {
		case len(hits) == 1:
			return hits[0], nil
		case len(hits) > 1:
			return Input{}, ErrAmbiguousInput
		}
	}
	return Input{}, ErrUnknownInput
}

func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// Clean makes a text from the network safe to show and to keep: no control characters, no direction marks, not long.
func Clean(s string) string {
	var out []rune
	for _, r := range strings.ToValidUTF8(s, "") {
		if unicode.IsPrint(r) {
			out = append(out, r)
		}
		if len(out) == 80 {
			break
		}
	}
	return strings.TrimSpace(string(out))
}
