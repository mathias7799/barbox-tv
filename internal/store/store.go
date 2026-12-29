// Package store keeps the paired TVs and their keys in one file in the user's own settings folder.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mathias7799/barbox-tv/internal/tv"
)

const (
	version = 1
	// MaxSets is more than any bar has, and keeps a mistake from growing the file for ever.
	MaxSets = 64
	maxFile = 1 << 20
)

var (
	ErrUnknownTV = errors.New("no such TV")
	ErrNameTaken = errors.New("another TV has that name")
	ErrBadName   = errors.New("a name needs a letter, and is not an address")
	ErrTooMany   = errors.New("too many TVs")
	ErrDamaged   = errors.New("the settings file cannot be read")
	ErrBusy      = errors.New("the settings file is in use")
)

type Settings struct {
	Version int      `json:"version"`
	Sets    []tv.Set `json:"tvs"`
	// Certificate and PrivateKey are this computer's own, in PEM. Google TV knows us by them.
	Certificate string `json:"certificate,omitempty"`
	PrivateKey  string `json:"private_key,omitempty"`
}

type Store struct{ folder string }

func At(folder string) *Store { return &Store{folder} }

// Default is ~/.config/barbox-tv on Linux and %AppData%\barbox-tv on Windows. A folder in %AppData% is open to that user,
// the system and administrators; on Linux the rights are set here.
func Default() (*Store, error) {
	folder, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	return At(filepath.Join(folder, "barbox-tv")), nil
}

func (s *Store) File() string { return filepath.Join(s.folder, "tvs.json") }

func (s *Store) Load() (Settings, error) {
	empty := Settings{Version: version}
	f, err := os.Open(s.File())
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	defer f.Close()
	if runtime.GOOS != "windows" {
		// A file that was copied back from somewhere may have become readable by others.
		if info, err := f.Stat(); err == nil && info.Mode().Perm()&0o077 != 0 {
			if err := f.Chmod(0o600); err != nil {
				return empty, err
			}
		}
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return empty, err
	}
	if len(raw) > maxFile {
		return empty, fmt.Errorf("%w: too big", ErrDamaged)
	}
	var got Settings
	if err := json.Unmarshal(raw, &got); err != nil {
		return empty, fmt.Errorf("%w: %w", ErrDamaged, err)
	}
	if got.Version != version {
		return empty, fmt.Errorf("%w: version %d", ErrDamaged, got.Version)
	}
	return got, nil
}

// Update reads, changes and writes with nobody else in between. A damaged file is left as it is.
func (s *Store) Update(change func(*Settings) error) error {
	if err := os.MkdirAll(s.folder, 0o700); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(s.folder, 0o700); err != nil {
			return err
		}
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	settings, err := s.Load()
	if err != nil {
		return err
	}
	if err := change(&settings); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return s.write(append(raw, '\n'))
}

// write puts a whole new file in the old one's place, so that a power cut leaves one of them and never half of either.
func (s *Store) write(raw []byte) (err error) {
	f, err := os.CreateTemp(s.folder, "tvs-*.tmp") // made readable by the user only
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if _, err = f.Write(raw); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), s.File()); err != nil {
		return err
	}
	if folder, err := os.Open(s.folder); err == nil {
		folder.Sync() // not possible on every system; the file itself is safe
		folder.Close()
	}
	return nil
}

// lock holds for the few milliseconds a change takes. One left behind by a program that was killed is taken over.
func (s *Store) lock() (func(), error) {
	path := filepath.Join(s.folder, "tvs.lock")
	for start := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(path) }, nil
		}
		if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > 10*time.Second {
			os.Remove(path)
			continue
		}
		// On Windows a lock that is just being removed answers "access denied", so every error is tried again.
		if time.Since(start) > 3*time.Second {
			return nil, fmt.Errorf("%w: %w", ErrBusy, err)
		}
	}
}

// Find takes a number from the list, a name, or an address.
func (s Settings) Find(who string) (tv.Set, error) {
	i, err := s.index(who)
	if err != nil {
		return tv.Set{}, err
	}
	return s.Sets[i], nil
}

func (s Settings) index(who string) (int, error) {
	who = strings.TrimSpace(who)
	number, numberErr := strconv.Atoi(who)
	address, addressErr := netip.ParseAddr(who)
	for i, set := range s.Sets {
		if strings.EqualFold(set.Name, who) || (numberErr == nil && set.Number == number) || (addressErr == nil && set.Address == address) {
			return i, nil
		}
	}
	return 0, ErrUnknownTV
}

// Add puts a newly paired TV in the list. One that is there already keeps its number, its name, and the network cards if
// none were given now. An empty name gives "TV 1", "TV 2" and so on.
func (s *Settings) Add(set tv.Set, name string) (tv.Set, error) {
	i := slices.IndexFunc(s.Sets, func(old tv.Set) bool {
		if old.Brand == set.Brand && old.Identity != "" && set.Identity != "" {
			return old.Identity == set.Identity
		}
		return old.Address == set.Address
	})
	if i >= 0 {
		set.Number, set.Name = s.Sets[i].Number, s.Sets[i].Name
		if len(set.MACs) == 0 && s.Sets[i].Brand == set.Brand {
			set.MACs = s.Sets[i].MACs
		}
	} else {
		if len(s.Sets) >= MaxSets {
			return tv.Set{}, ErrTooMany
		}
		for set.Number = 1; slices.ContainsFunc(s.Sets, func(o tv.Set) bool { return o.Number == set.Number }); set.Number++ {
		}
		for n := set.Number; ; n++ {
			set.Name = fmt.Sprintf("TV %d", n)
			if s.nameFree(set.Name, set.Number) {
				break
			}
		}
	}
	if name != "" {
		clean, err := s.checkName(name, set.Number)
		if err != nil {
			return tv.Set{}, err
		}
		set.Name = clean
	}
	// Whatever else was at this address has moved on; its own entry is found again by "find".
	if i >= 0 {
		s.Sets[i] = set
	} else {
		s.Sets = append(s.Sets, set)
	}
	slices.SortFunc(s.Sets, func(a, b tv.Set) int { return a.Number - b.Number })
	return set, nil
}

func (s *Settings) Rename(who, name string) (tv.Set, error) {
	i, err := s.index(who)
	if err != nil {
		return tv.Set{}, err
	}
	clean, err := s.checkName(name, s.Sets[i].Number)
	if err != nil {
		return tv.Set{}, err
	}
	s.Sets[i].Name = clean
	return s.Sets[i], nil
}

func (s *Settings) Forget(who string) (tv.Set, error) {
	i, err := s.index(who)
	if err != nil {
		return tv.Set{}, err
	}
	gone := s.Sets[i]
	s.Sets = slices.Delete(s.Sets, i, i+1)
	return gone, nil
}

// CheckName is for asking before a pairing rather than after it.
func (s Settings) CheckName(name string) error {
	_, err := s.checkName(name, 0)
	return err
}

func (s Settings) checkName(name string, number int) (string, error) {
	clean := tv.Clean(name)
	_, isAddress := netip.ParseAddr(clean)
	// A bare number is a place in the list, and a dash is an option.
	if _, err := strconv.Atoi(clean); clean == "" || err == nil || isAddress == nil || strings.HasPrefix(clean, "-") {
		return "", ErrBadName
	}
	if !s.nameFree(clean, number) {
		return "", ErrNameTaken
	}
	return clean, nil
}

func (s Settings) nameFree(name string, number int) bool {
	return !slices.ContainsFunc(s.Sets, func(o tv.Set) bool { return o.Number != number && strings.EqualFold(o.Name, name) })
}
