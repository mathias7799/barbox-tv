package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type line struct {
	orders chan Command
	mu     sync.Mutex
	said   map[string]error
}

func newLine() *line { return &line{orders: make(chan Command), said: map[string]error{}} }

func (l *line) Next(ctx context.Context) (Command, error) {
	select {
	case c, ok := <-l.orders:
		if !ok {
			return c, io.EOF
		}
		return c, nil
	case <-ctx.Done():
		return Command{}, ctx.Err()
	}
}

func (l *line) Answer(_ context.Context, id string, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.said[id] = err
}

func (l *line) answer(id string) (error, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	err, ok := l.said[id]
	return err, ok
}

func run(t *testing.T, do Doer) (*line, *bytes.Buffer) {
	l, log := newLine(), &bytes.Buffer{}
	var wait sync.WaitGroup
	wait.Go(func() {
		if err := (Gate{Do: do, Log: slog.New(slog.NewTextHandler(log, nil)), Now: time.Now}).Run(context.Background(), l); !errors.Is(err, io.EOF) {
			t.Error(err)
		}
	})
	t.Cleanup(func() { close(l.orders); wait.Wait() })
	return l, log
}

func TestRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		done := 0
		l, log := run(t, func(_ context.Context, tv int, _ Verb) error {
			if tv != 1 {
				return ErrUnknownTV
			}
			done++
			return nil
		})
		now := time.Now()
		for id, c := range map[string]struct {
			Command
			want error
		}{
			"ok":       {Command{TV: 1, Verb: Off, Given: now.Add(-9 * time.Second)}, nil},
			"old":      {Command{TV: 1, Verb: On, Given: now.Add(-11 * time.Second)}, ErrTooOld},
			"never":    {Command{TV: 1, Verb: On}, ErrTooOld},
			"future":   {Command{TV: 1, Verb: On, Given: now.Add(time.Hour)}, ErrTooOld},
			"verb":     {Command{TV: 1, Verb: "ssap://system/turnOff", Given: now}, ErrUnknownVerb},
			"nothing":  {Command{TV: 1, Given: now}, ErrUnknownVerb},
			"stranger": {Command{TV: 7, Verb: On, Given: now, From: "bar\nfake line"}, ErrUnknownTV},
		} {
			c.ID = id
			l.orders <- c.Command
			synctest.Wait()
			if got, ok := l.answer(id); !ok || !errors.Is(got, c.want) {
				t.Errorf("%s: %v, answered %v", id, got, ok)
			}
		}
		if done != 1 {
			t.Errorf("%d done", done)
		}
		if lines := strings.Count(log.String(), "\n"); lines != 7 {
			t.Errorf("%d lines in the log:\n%s", lines, log)
		}
	})
}

func TestOneAtATimeForEachTV(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var busy [3]atomic.Int32
		var both atomic.Int32
		l, _ := run(t, func(_ context.Context, tv int, _ Verb) error {
			if busy[tv].Add(1) > 1 {
				t.Error("two at once for one TV")
			}
			if busy[1].Load()+busy[2].Load() == 2 {
				both.Store(1)
			}
			time.Sleep(4 * time.Second)
			busy[tv].Add(-1)
			return nil
		})
		// Three for each: one under way and two waiting. The fourth is one too many.
		for i := range 4 {
			for tv := 1; tv <= 2; tv++ {
				l.orders <- Command{ID: fmt.Sprint(tv, i), TV: tv, Verb: VolumeUp, Given: time.Now()}
				synctest.Wait()
			}
		}
		time.Sleep(20 * time.Second)
		for i, want := range []error{nil, nil, nil, ErrTooMany} {
			if got, ok := l.answer(fmt.Sprint(1, i)); !ok || !errors.Is(got, want) {
				t.Errorf("order %d: %v, answered %v", i, got, ok)
			}
		}
		if both.Load() == 0 {
			t.Error("one TV waited for the other")
		}
	})
}

func TestGrowsOldWhileItWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		done := 0
		l, _ := run(t, func(context.Context, int, Verb) error { done++; time.Sleep(20 * time.Second); return nil })
		l.orders <- Command{ID: "a", TV: 1, Verb: On, Given: time.Now()}
		l.orders <- Command{ID: "b", TV: 1, Verb: Off, Given: time.Now()}
		time.Sleep(time.Minute)
		if got, _ := l.answer("b"); !errors.Is(got, ErrTooOld) || done != 1 {
			t.Errorf("%v, %d done", got, done)
		}
	})
}

func TestAFewAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		done := 0
		l, _ := run(t, func(context.Context, int, Verb) error { done++; return nil })
		for range 100 {
			l.orders <- Command{TV: 1, Verb: Mute, Given: time.Now()}
			synctest.Wait()
		}
		if done != PerMinute {
			t.Errorf("%d done", done)
		}
		time.Sleep(time.Minute)
		l.orders <- Command{TV: 1, Verb: Mute, Given: time.Now()}
		synctest.Wait()
		if done != PerMinute+1 {
			t.Errorf("a minute later: %d done", done)
		}
	})
}
