// Package command is where orders from outside will come in: from BarBox, once that connection is built. Nothing is
// connected here yet. The rules are, so that whoever brings the orders cannot go around them:
//
//   - only the verbs below, with nothing beside them: no address, no key press, no raw order
//   - only TVs in the program's own list
//   - one order at a time for each TV, and a few a minute
//   - an order older than ten seconds is dropped, so that no TV turns on at night because the internet came back
//   - a line in the log for each, done or not
package command

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/mathias7799/barbox-tv/internal/tv"
)

// Verb is everything that can be asked for. BarBox and Other are the two inputs the owner has chosen for the TV.
type Verb string

const (
	On         Verb = "on"
	Off        Verb = "off"
	BarBox     Verb = "barbox"
	Other      Verb = "other"
	VolumeUp   Verb = "volume-up"
	VolumeDown Verb = "volume-down"
	Mute       Verb = "mute"
	Unmute     Verb = "unmute"
)

func (v Verb) valid() bool {
	switch v {
	case On, Off, BarBox, Other, VolumeUp, VolumeDown, Mute, Unmute:
		return true
	}
	return false
}

type Command struct {
	ID   string
	TV   int // the number in the program's own list
	Verb Verb
	From string // which screen asked, for the log
	// Given is when it was given, by this computer's clock. The connection must work that out from how old BarBox says it
	// is: a bar's computer may have the wrong time.
	Given time.Time
}

// Source is the connection the orders come through. Answer may be called from several goroutines.
type Source interface {
	// Next waits for an order. An error ends Run.
	Next(ctx context.Context) (Command, error)
	Answer(ctx context.Context, id string, err error)
}

// Doer does what is asked. It returns ErrUnknownTV for a TV that is not in the list.
type Doer func(ctx context.Context, tv int, verb Verb) error

var (
	ErrUnknownVerb = errors.New("no such order")
	ErrUnknownTV   = errors.New("no such TV")
	ErrTooOld      = errors.New("too old")
	ErrTooMany     = errors.New("too many orders for this TV")
)

const (
	MaxAge    = 10 * time.Second
	PerMinute = 6
	waiting   = 2                // orders that may wait for the one before them
	maxTVs    = 64               // so that made-up numbers cannot fill the memory
	limit     = 40 * time.Second // for one order; turning on may take 20 seconds by itself
)

// Gate stands between the source and the TVs.
type Gate struct {
	Do  Doer
	Log *slog.Logger
	Now func() time.Time // time.Now, but for the tests
}

type lane struct {
	queue  chan Command
	recent []time.Time
}

// Run takes orders until the source ends or ctx does, and waits for those under way.
func (g Gate) Run(ctx context.Context, source Source) error {
	ctx, cancel := context.WithCancel(ctx)
	var wait sync.WaitGroup
	defer wait.Wait()
	defer cancel()
	lanes := map[int]*lane{}
	for {
		c, err := source.Next(ctx)
		if err != nil {
			return err
		}
		if err := g.check(c); err != nil {
			g.finish(ctx, source, c, err)
			continue
		}
		l := lanes[c.TV]
		if l == nil {
			if len(lanes) >= maxTVs {
				g.finish(ctx, source, c, ErrTooMany)
				continue
			}
			l = &lane{queue: make(chan Command, waiting)}
			lanes[c.TV] = l
			wait.Go(func() { g.work(ctx, source, l.queue) })
		}
		if !l.room(g.Now()) {
			g.finish(ctx, source, c, ErrTooMany)
			continue
		}
		select {
		case l.queue <- c:
			l.recent = append(l.recent, g.Now())
		default:
			g.finish(ctx, source, c, ErrTooMany)
		}
	}
}

func (l *lane) room(now time.Time) bool {
	kept := l.recent[:0]
	for _, at := range l.recent {
		if now.Sub(at) < time.Minute {
			kept = append(kept, at)
		}
	}
	l.recent = kept
	return len(kept) < PerMinute
}

func (g Gate) check(c Command) error {
	if !c.Verb.valid() {
		return ErrUnknownVerb
	}
	// One from the future is a clock that is wrong, and then its age says nothing.
	if age := g.Now().Sub(c.Given); age > MaxAge || age < -MaxAge {
		return ErrTooOld
	}
	return nil
}

func (g Gate) work(ctx context.Context, source Source, queue <-chan Command) {
	for {
		select {
		case <-ctx.Done():
			return
		case c := <-queue:
			err := g.check(c) // it may have grown old while it waited
			if err == nil {
				limited, cancel := context.WithTimeout(ctx, limit)
				err = g.Do(limited, c.TV, c.Verb)
				cancel()
			}
			g.finish(ctx, source, c, err)
		}
	}
}

func (g Gate) finish(ctx context.Context, source Source, c Command, err error) {
	outcome := "done"
	if err != nil {
		outcome = err.Error()
	}
	g.Log.Info("order", "tv", c.TV, "verb", tv.Clean(string(c.Verb)), "from", tv.Clean(c.From), "outcome", tv.Clean(outcome))
	source.Answer(ctx, c.ID, err)
}
