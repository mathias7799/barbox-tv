package cli

import (
	"context"
	"errors"

	"github.com/mathias7799/barbox-tv/internal/store"
	"github.com/mathias7799/barbox-tv/internal/tv"
)

var (
	errNotAddress   = errors.New("not an address")
	errNotMAC       = errors.New("not a network card address")
	errNoKnownTV    = errors.New("no known TV")
	errUnknownBrand = errors.New("unknown brand")
	errCannotLook   = errors.New("cannot look")
	errNoCode       = errors.New("no code")
)

// aboutTV carries which TV an error is about, for what is said to the person.
type aboutTV struct {
	set tv.Set
	error
}

func (e *aboutTV) Unwrap() error { return e.error }

func about(set tv.Set, err error) error {
	if err == nil {
		return nil
	}
	return &aboutTV{set, err}
}

// explain says what went wrong and what to do about it, and then the technical part for whoever is asked for help.
func (a *App) explain(err error) {
	name, brand := a.pick("Fjernsynet", "The TV"), ""
	var one *aboutTV
	if errors.As(err, &one) {
		name, brand = one.set.Name, one.set.Brand
	}
	is := func(target error) bool { return errors.Is(err, target) }
	switch {
	case is(context.Canceled):
		a.say("Afbrudt.", "Cancelled.")
		return
	case is(store.ErrUnknownTV):
		a.say("Det fjernsyn kender jeg ikke. Se dem med: barbox-tv list", "I do not know that TV. See them with: barbox-tv list")
		return
	case is(store.ErrNameTaken):
		a.say("Et andet fjernsyn hedder allerede det.", "Another TV already has that name.")
		return
	case is(store.ErrBadName):
		a.say("Navnet skal være andet end et tal eller en adresse, og må ikke begynde med en bindestreg.",
			"The name must be more than a number or an address, and may not begin with a dash.")
		return
	case is(store.ErrTooMany):
		a.say("Der er ikke plads til flere fjernsyn. Glem et først.", "There is no room for more TVs. Forget one first.")
		return
	case is(store.ErrDamaged):
		a.say("Filen med fjernsynene kan ikke læses. Den er ikke ændret: %s", "The file with the TVs cannot be read. It was not changed: %s", a.Store.File())
	case is(errNotAddress):
		a.say("Skriv fjernsynets adresse, fx 192.168.1.20. Find den med: barbox-tv find", "Give the TV's address, such as 192.168.1.20. Find it with: barbox-tv find")
		return
	case is(errNotMAC):
		a.say("En MAC-adresse ser sådan ud: aa:bb:cc:dd:ee:ff", "A MAC address looks like this: aa:bb:cc:dd:ee:ff")
		return
	case is(errUnknownBrand):
		a.say("Det mærke kender programmet ikke. Skriv lg eller googletv.", "The program does not know that brand. Use lg or googletv.")
	case is(errNoCode):
		a.say("Der kom ingen kode. Fjernsynet er ikke parret.", "No code came. The TV is not paired.")
		return
	case is(errCannotLook):
		a.say("Der kan ikke ledes på netværket. Er computeren på barens netværk?", "The network cannot be searched. Is the computer on the bar's network?")
	case is(tv.ErrNotPrivate):
		a.say("Den adresse er ikke på et privat netværk. Programmet taler kun med fjernsyn på jeres eget.",
			"That address is not on a private network. The program only talks to TVs on your own.")
	case is(errNoKnownTV):
		a.say("Der er intet LG eller Google TV på den adresse. Fjernsynet skal være tændt og på samme netværk som computeren.",
			"There is no LG or Google TV at that address. The TV must be on, and on the same network as the computer.")
	case is(tv.ErrRefused):
		a.say("Fjernsynet sagde nej til parringen. Prøv igen, og svar ja på skærmen.", "The TV refused the pairing. Try again, and say yes on the screen.")
	case is(tv.ErrWrongCode):
		a.say("Koden passede ikke. Kør pair igen for at få en ny.", "The code did not fit. Run pair again to get a new one.")
	case is(tv.ErrCertificate):
		a.say(`%s viser et andet certifikat, end da det blev parret, så der er ikke sendt noget.
Er fjernsynet nulstillet eller opdateret, så par det igen. Ellers er det måske et andet apparat, der har fået adressen: barbox-tv find`,
			`%s shows another certificate than when it was paired, so nothing was sent.
If the TV was reset or updated, pair it again. Otherwise another device may have been given its address: barbox-tv find`, name)
	case is(tv.ErrOtherTV):
		a.say("Der svarer et andet fjernsyn på den adresse, %s havde. Kør: barbox-tv find", "Another TV answers at the address %s had. Run: barbox-tv find", name)
		return
	case is(tv.ErrNotPaired):
		a.say("%s kender ikke længere denne computer. Par det igen.", "%s no longer knows this computer. Pair it again.", name)
	case is(tv.ErrDidNotTurnOn):
		a.say("%s blev ikke tændt inden for 20 sekunder.", "%s did not turn on within 20 seconds.", name)
		if brand == "lg" {
			a.say(`Tjek, at Wake on LAN er slået til i fjernsynets menu, og at det er på samme netværk som computeren, helst med kabel.
Har det fået en ny adresse, så tænd det med fjernbetjeningen og kør: barbox-tv find`,
				`Check that Wake on LAN is enabled in the TV's menu, and that it is on the same network as the computer, preferably by cable.
If it has a new address, turn it on with the remote control and run: barbox-tv find`)
		}
	case is(tv.ErrDidNotTurnOff):
		a.say("%s er stadig tændt.", "%s is still on.", name)
	case is(tv.ErrNoMAC):
		a.say("%s kan ikke tændes herfra, fordi dets MAC-adresse mangler. Find den i fjernsynets netværksmenu, og par igen med --mac.",
			"%s cannot be turned on from here, because its MAC address is missing. Find it in the TV's network menu, and pair again with --mac.", name)
		return
	case is(tv.ErrOff):
		a.say("%s er slukket.", "%s is off.", name)
		return
	case is(tv.ErrUnknownInput):
		a.say("Den indgang har %s ikke. Se dem med: barbox-tv input <tv>", "%s has no such input. See them with: barbox-tv input <tv>", name)
		return
	case is(tv.ErrAmbiguousInput):
		a.say("Flere indgange hedder det. Brug navnet i første kolonne af: barbox-tv input <tv>", "More than one input has that name. Use the one in the first column of: barbox-tv input <tv>")
		return
	case is(tv.ErrNotSupported):
		a.say("Det kan %s ikke herfra.", "%s cannot do that from here.", name)
		return
	case is(tv.ErrTimeout):
		a.say("%s svarede ikke i tide. Prøv igen.", "%s did not answer in time. Try again.", name)
	case is(tv.ErrUnreachable):
		a.say("%s svarer ikke. Det er slukket, uden netværk eller har fået en ny adresse: barbox-tv find",
			"%s does not answer. It is off, without network, or has a new address: barbox-tv find", name)
		if brand == "googletv" {
			a.say("Nogle Google TV forlader netværket, når de slukkes. På TCL hjælper det at slå Screenless service til.",
				"Some Google TV sets leave the network when they are turned off. On TCL it helps to enable Screenless service.")
		}
	case is(tv.ErrProtocol):
		a.say("%s svarede noget, programmet ikke forstår.", "%s answered something the program does not understand.", name)
	default:
		a.say("Det gik ikke.", "That did not work.")
	}
	a.say("Teknisk: %s", "Technical: %s", printable(err.Error()))
}
