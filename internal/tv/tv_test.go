package tv

import (
	"errors"
	"strings"
	"testing"
)

func TestFindInput(t *testing.T) {
	inputs := []Input{
		{ID: "HDMI_1", Name: "Fodbold", Port: 1},
		{ID: "HDMI_2", Name: "HDMI 2", Port: 2},
		{ID: "HDMI_3", Name: "PC", Port: 3},
		{ID: "HDMI_4", Name: "PC", Port: 4},
		{ID: "AV_1", Name: "AV", Port: 1},
	}
	for wanted, id := range map[string]string{
		"HDMI_1": "HDMI_1", "hdmi1": "HDMI_1", "1": "HDMI_1", "fodbold": "HDMI_1", "HDMI 2": "HDMI_2", "2": "HDMI_2", "hdmi-4": "HDMI_4", "av": "AV_1",
	} {
		if got, err := FindInput(inputs, wanted); err != nil || got.ID != id {
			t.Errorf("%q: got %q, %v, want %q", wanted, got.ID, err, id)
		}
	}
	for wanted, want := range map[string]error{"pc": ErrAmbiguousInput, "5": ErrUnknownInput, "": ErrUnknownInput, "--": ErrUnknownInput, "hdmi": ErrUnknownInput} {
		if _, err := FindInput(inputs, wanted); !errors.Is(err, want) {
			t.Errorf("%q: got %v, want %v", wanted, err, want)
		}
	}
}

func TestClean(t *testing.T) {
	if got := Clean("  Bar\x1b[2J\r\n ‮TV\xff "); got != "Bar[2J TV" {
		t.Errorf("got %q", got)
	}
	if got := Clean(strings.Repeat("ø", 500)); got != strings.Repeat("ø", 80) {
		t.Errorf("got %d letters", len([]rune(got)))
	}
}
