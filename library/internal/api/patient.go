package api

import (
	"context"
	"fmt"
	"net/http"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// Planning thousands of files over a network share can take longer than a
// proxy in front waits for an answer (nginx a minute, Cloudflare 100 s). A
// call that does is answered {"pending": id} after patience and asked again
// until it is done.
//
// The caller names the call itself (?call=id), so that asking again is safe
// from the first request on: when the connection broke, the answer is still
// there, and nothing runs twice. Asking again it says how long ago it asked
// first (&age=ms): a change that is not known here is only begun if it never
// got here, and not when it was given up or a restart forgot it.

const (
	patience = 20 * time.Second
	// How long nobody has to ask for one before it is given up, and how
	// long its answer is kept.
	abandoned = time.Minute
	// A call that waits for its turn says so soon, and is asked how it
	// stands this often.
	firstWord = 400 * time.Millisecond
	nextWord  = time.Second
)

type patient struct {
	mu   sync.Mutex
	jobs map[string]*patientJob
	// For tests; 0 is patience and abandoned.
	wait, keep time.Duration
}

type patientJob struct {
	cancel context.CancelFunc
	done   chan struct{}
	answer any
	err    error
	until  time.Time
	// Its place in line once it had to get into one; told says that the
	// caller knows. Both under patient.mu.
	turn *turn
	told bool
}

type patientKey struct{}

// patientJobOf is the call do runs for.
func patientJobOf(ctx context.Context) *placed { return ctx.Value(patientKey{}).(*placed) }

type placed struct {
	p   *patient
	job *patientJob
}

// line gives the call a place for the line.
func (c *placed) line() *turn {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	c.job.turn = &turn{}
	return c.job.turn
}

// Pending answers a call that is still at it.
type Pending struct {
	Pending string `json:"pending"`
	// Waiting is nil while it works.
	Waiting *Waiting `json:"waiting,omitempty"`
}

var errCancelled = &Error{Status: http.StatusConflict, Key: KeyCancelled}

var errCallLost = &Error{Status: http.StatusConflict, Key: KeyCallLost}

// onTheWay allows for the time a request takes to get here.
const onTheWay = 5 * time.Second

// mayBeLost says whether a call not known here could have been before.
func (s *Server) mayBeLost(r *http.Request) bool {
	ms, _ := strconv.ParseInt(r.URL.Query().Get("age"), 10, 64)
	age := time.Duration(ms) * time.Millisecond
	if age <= 0 {
		return false
	}
	wait, keep := s.patient.times()
	return age+onTheWay > min(wait+keep, time.Since(s.begun))
}

// patiently answers with what do does, or that it is still at it. do's
// context ends when it is cancelled or nobody asks any more.
func (s *Server) patiently(r *http.Request, do func(context.Context) (any, error)) (any, error) {
	return s.call(r, false, do)
}

// call is patiently; once refuses one that may have run before.
func (s *Server) call(r *http.Request, once bool, do func(context.Context) (any, error)) (any, error) {
	p := &s.patient
	id := r.URL.Query().Get("call")
	switch {
	case id == "":
		id = store.NewID()
	case len(id) > 64:
		return nil, badBody("call")
	}
	wait, _ := p.times()
	p.mu.Lock()
	job := p.jobs[id]
	if job == nil {
		if once && s.mayBeLost(r) {
			p.mu.Unlock()
			return nil, errCallLost
		}
		ctx, cancel := context.WithCancel(s.ctx)
		job = &patientJob{cancel: cancel, done: make(chan struct{})}
		p.add(id, job)
		go s.run(context.WithValue(ctx, patientKey{}, &placed{p, job}), job, do)
	}
	p.asked(job)
	soon := firstWord
	if job.told {
		soon = nextWord
	}
	p.mu.Unlock()
	word, late := time.After(min(soon, wait)), time.After(wait)
	for {
		select {
		case <-job.done:
			return job.answer, job.err
		case <-word:
			// One that waited says as soon when it is at it now.
			if waiting, told := s.word(job); waiting != nil || told {
				return Pending{Pending: id, Waiting: waiting}, nil
			}
		case <-late:
			return Pending{Pending: id}, nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
}

// word is what the call waits for, and whether its caller was told before
// that it waits.
func (s *Server) word(job *patientJob) (*Waiting, bool) {
	s.patient.mu.Lock()
	me, told := job.turn, job.told
	s.patient.mu.Unlock()
	if me == nil {
		return nil, told
	}
	waiting := s.waiting(me)
	s.patient.mu.Lock()
	job.told = waiting != nil
	s.patient.mu.Unlock()
	return waiting, told
}

func (s *Server) run(ctx context.Context, job *patientJob, do func(context.Context) (any, error)) {
	defer job.cancel()
	defer close(job.done)
	// Outside a request nothing else catches it, and the whole service ends.
	defer func() {
		if v := recover(); v != nil {
			s.log.Error("a long call failed", "err", v, "stack", string(debug.Stack()))
			job.answer, job.err = nil, fmt.Errorf("a long call failed: %v", v)
		}
	}()
	job.answer, job.err = do(ctx)
	if job.err != nil && ctx.Err() != nil {
		job.err = errCancelled // however what it was at put it
	}
}

// callCancel is DELETE /tagging/calls/{id}. The call itself then answers
// that it was cancelled, or what it did when it was too late for that.
func (s *Server) callCancel(r *http.Request, _ *caller) (any, error) {
	p, id := &s.patient, r.PathValue("id")
	if len(id) > 64 {
		return nil, badBody("call")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if job := p.jobs[id]; job != nil {
		job.cancel()
		return map[string]any{}, nil
	}
	// It overtook the call: that is not to start any more.
	job := &patientJob{cancel: func() {}, done: make(chan struct{}), err: errCancelled}
	close(job.done)
	p.add(id, job)
	p.asked(job)
	return map[string]any{}, nil
}

func (p *patient) times() (wait, keep time.Duration) {
	wait, keep = p.wait, p.keep
	if wait == 0 {
		wait = patience
	}
	if keep == 0 {
		keep = abandoned
	}
	return wait, keep
}

// asked and add are called with mu held.
func (p *patient) asked(job *patientJob) {
	wait, keep := p.times()
	job.until = time.Now().Add(wait + keep)
}

func (p *patient) add(id string, job *patientJob) {
	if p.jobs == nil {
		p.jobs = map[string]*patientJob{}
	}
	p.jobs[id] = job
	wait, keep := p.times()
	time.AfterFunc(wait+keep, func() { p.expire(id, job) })
}

// expire gives a call up, or looks again later when it was asked for since.
func (p *patient) expire(id string, job *patientJob) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if left := time.Until(job.until); left > 0 {
		time.AfterFunc(left, func() { p.expire(id, job) })
		return
	}
	job.cancel()
	delete(p.jobs, id)
}
