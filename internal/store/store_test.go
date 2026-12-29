package store

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mathias7799/barbox-tv/internal/tv"
)

func set(address, identity string) tv.Set {
	return tv.Set{Brand: "lg", Address: netip.MustParseAddr(address), Identity: identity, Key: "key-" + identity}
}

func TestOnlyTheUserMayRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the rights come from the folder there")
	}
	folder := filepath.Join(t.TempDir(), "a", "barbox-tv")
	s := At(folder)
	add := func(c *Settings) error { _, err := c.Add(set("192.168.1.2", "a"), ""); return err }
	if err := s.Update(add); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{folder: 0o700, s.File(): 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", path, info.Mode().Perm(), err)
		}
	}
	// Opened up by hand: closed again at the next reading.
	os.Chmod(s.File(), 0o644)
	if _, err := s.Load(); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(s.File()); info.Mode().Perm() != 0o600 {
		t.Errorf("still %v", info.Mode().Perm())
	}
	left, _ := filepath.Glob(filepath.Join(folder, "*"))
	if len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}
}

func TestDamagedFileIsLeftAlone(t *testing.T) {
	for _, content := range []string{"{", "", `{"version":2}`, "[]", `{"version":1,"tvs":[{"address":"nonsense"}]}`, strings.Repeat(" ", maxFile+1)} {
		s := At(t.TempDir())
		os.WriteFile(s.File(), []byte(content), 0o600)
		if err := s.Update(func(*Settings) error { return nil }); !errors.Is(err, ErrDamaged) {
			t.Errorf("%.20q: %v", content, err)
		}
		if now, _ := os.ReadFile(s.File()); string(now) != content {
			t.Errorf("%.20q was changed", content)
		}
	}
}

func TestManyAtOnce(t *testing.T) {
	s := At(t.TempDir())
	var wait sync.WaitGroup
	for i := range 20 {
		wait.Go(func() {
			if err := s.Update(func(c *Settings) error {
				_, err := c.Add(tv.Set{Brand: "lg", Address: netip.AddrFrom4([4]byte{10, 0, 0, byte(i + 1)})}, "")
				return err
			}); err != nil {
				t.Error(err)
			}
		})
	}
	wait.Wait()
	if c, err := s.Load(); err != nil || len(c.Sets) != 20 {
		t.Errorf("%d TVs, %v", len(c.Sets), err)
	}
}

func TestLeftoverLock(t *testing.T) {
	s := At(t.TempDir())
	lock := filepath.Join(s.folder, "tvs.lock")
	os.WriteFile(lock, nil, 0o600)
	old := time.Now().Add(-time.Minute)
	os.Chtimes(lock, old, old)
	if err := s.Update(func(*Settings) error { return nil }); err != nil {
		t.Error(err)
	}
}

func TestList(t *testing.T) {
	var c Settings
	first, _ := c.Add(set("192.168.1.2", "a"), "")
	second, err := c.Add(set("192.168.1.3", "b"), "Over baren")
	if err != nil || first.Number != 1 || first.Name != "TV 1" || second.Number != 2 {
		t.Fatal(first, second, err)
	}
	for _, who := range []string{"2", "over BAREN", "192.168.1.3", " 2 "} {
		if got, err := c.Find(who); err != nil || got.Identity != "b" {
			t.Errorf("%q: %v %v", who, got.Identity, err)
		}
	}
	if _, err := c.Find("3"); !errors.Is(err, ErrUnknownTV) {
		t.Error(err)
	}
	for name, want := range map[string]error{"over baren": ErrNameTaken, "7": ErrBadName, "": ErrBadName, "\x1b": ErrBadName, "10.0.0.1": ErrBadName, "--x": ErrBadName} {
		if _, err := c.Rename("1", name); !errors.Is(err, want) {
			t.Errorf("%q: %v", name, err)
		}
	}
	// The same TV at a new address, paired again: same number, same name.
	again, err := c.Add(set("192.168.1.99", "b"), "")
	if err != nil || again.Number != 2 || again.Name != "Over baren" || len(c.Sets) != 2 {
		t.Error(again, err, len(c.Sets))
	}
	if gone, err := c.Forget("1"); err != nil || gone.Number != 1 || len(c.Sets) != 1 {
		t.Error(gone, err)
	}
	// The free number is used again.
	if third, _ := c.Add(set("192.168.1.4", "c"), ""); third.Number != 1 || c.Sets[0].Number != 1 {
		t.Error(third, c.Sets)
	}
}
