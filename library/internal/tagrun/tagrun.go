// Package tagrun is what the two runs over many songs share (tagbulk and
// sorting): waiting for their turn at the files, and telling a page what
// changed since it asked last. What is written, and in which order, is
// theirs.
package tagrun

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
)

// Rules are the API's: when files may be written, and how a refusal is
// named to the app.
type Rules struct {
	Guard tagging.Guard
	Busy  func(error) bool
	Name  func(error) (key, detail string)
}

// ErrHalted: the change was called off before its turn came.
var ErrHalted = errors.New("called off")

// Turn is a run's place in the line for the files.
type Turn struct {
	Rules
	// Patience is how long until it is tried again.
	Patience time.Duration
	// Entered is called whenever the run is let at the files.
	Entered func()

	mu            sync.Mutex
	held, atFiles bool
}

// State is for the list of tasks: whether a change waits for the files, and
// whether it is at them.
func (t *Turn) State() (held, atFiles bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.held, t.atFiles
}

// Hold says whether a change waits.
func (t *Turn) Hold(on bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.held = on
}

func (t *Turn) enter(files bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.atFiles, t.held = files, false
}

// Guard is the rules', with the list of tasks told when it lets in.
func (t *Turn) Guard(f func() error) error {
	return t.Rules.Guard(func() error {
		t.enter(true)
		defer t.enter(false)
		if t.Entered != nil {
			t.Entered()
		}
		return f()
	})
}

// Take starts a change once nothing else is under way, and answers its id
// when it is over. A scan of a large library or a measuring can take hours,
// so an end of ctx and halted are heard meanwhile.
func (t *Turn) Take(ctx context.Context, halted func() bool, start func(tagging.Guard) (string, error)) (string, error) {
	defer t.Hold(false)
	for {
		over := make(chan struct{})
		id, err := start(func(f func() error) error {
			defer close(over)
			return t.Guard(f)
		})
		if err == nil {
			<-over
			return id, nil
		}
		if !t.Busy(err) {
			return "", err
		}
		if halted() {
			return "", ErrHalted
		}
		t.Hold(true)
		select {
		case <-ctx.Done():
			return "", ErrHalted
		case <-time.After(t.Patience):
		}
	}
}

// Revision is the state of a run a page has seen. Nonce is another one
// whenever the page has to get all of it.
type Revision struct {
	Nonce string
	N     uint64
}

func (r Revision) String() string { return fmt.Sprintf("%s.%d", r.Nonce, r.N) }

// Since is the state a page names, and whether that says nothing and it gets
// all.
func (r Revision) Since(page string) (after uint64, all bool) {
	nonce, n, ok := strings.Cut(page, ".")
	if !ok || nonce != r.Nonce {
		return 0, true
	}
	v, err := strconv.ParseUint(n, 10, 64)
	if err != nil || v > r.N {
		return 0, true
	}
	return v, false
}

// Reached: every library with some of the songs can be looked into. What is
// not found there says nothing otherwise.
func Reached(ctx context.Context, s *store.Store, songs, albums []string) error {
	of, err := s.TagSongs(ctx, songs, albums)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, song := range of {
		if !seen[song.LibraryPath] && !ondisk.Reachable(song.LibraryPath) {
			return ondisk.ErrOutOfReach
		}
		seen[song.LibraryPath] = true
	}
	return nil
}

// Poke wakes a worker that waits, and is no news to one that does not.
func Poke(wake chan struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}
