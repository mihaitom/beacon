package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// Planning thousands of files over a network share can take longer than a
// proxy in front waits for an answer (nginx a minute, Cloudflare 100 s). A
// call that does is answered {"pending": id} after patience and asked again
// with ?pending=id until it is done.

const (
	patience = 20 * time.Second
	// How long nobody has to ask for one before it is given up.
	abandoned = time.Minute
)

type patient struct {
	mu   sync.Mutex
	jobs map[string]*patientJob
	// For tests; 0 is patience.
	wait time.Duration
}

type patientJob struct {
	done   chan struct{}
	answer any
	err    error
	forget *time.Timer
}

// Pending answers a call that is still at it.
type Pending struct {
	Pending string `json:"pending"`
}

// patiently answers with what do does, or that it is still at it. do's
// context ends when nobody asks any more.
func (s *Server) patiently(r *http.Request, do func(context.Context) (any, error)) (any, error) {
	p := &s.patient
	id := r.URL.Query().Get("pending")
	p.mu.Lock()
	job := p.jobs[id]
	if id != "" && job == nil {
		p.mu.Unlock()
		return nil, store.ErrNotFound
	}
	if job == nil {
		id = store.NewID()
		ctx, cancel := context.WithCancel(s.ctx)
		job = &patientJob{done: make(chan struct{})}
		job.forget = time.AfterFunc(abandoned, func() {
			cancel()
			p.drop(id)
		})
		if p.jobs == nil {
			p.jobs = map[string]*patientJob{}
		}
		p.jobs[id] = job
		go func() {
			defer cancel()
			job.answer, job.err = do(ctx)
			close(job.done)
		}()
	}
	wait := p.wait
	p.mu.Unlock()
	if wait == 0 {
		wait = patience
	}
	job.forget.Reset(wait + abandoned)
	select {
	case <-job.done:
		job.forget.Stop()
		p.drop(id)
		return job.answer, job.err
	case <-time.After(wait):
		return Pending{id}, nil
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
}

func (p *patient) drop(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.jobs, id)
}
