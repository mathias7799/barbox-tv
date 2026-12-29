package main

import (
	"bytes"
	"os"
	"runtime"
	"testing"

	"github.com/mathias7799/barbox-tv/internal/store"
)

func TestOwnCertificateIsMadeOnce(t *testing.T) {
	settings := store.At(t.TempDir())
	first, err := ownCertificate(settings)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ownCertificate(settings)
	if err != nil || !bytes.Equal(first.Certificate[0], again.Certificate[0]) {
		t.Error("another certificate the second time", err)
	}
	if info, err := os.Stat(settings.File()); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Error(info, err)
	}
}
