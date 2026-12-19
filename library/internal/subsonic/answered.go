package subsonic

import (
	"net/http"
	"time"
)

// Answered is one /rest/ request as the metrics count it.
type Answered struct {
	// Endpoint is /rest/<method>, or /rest/ for a method that does not
	// exist: anyone can make up paths, and each would be a series of its own.
	Endpoint   string
	HTTPMethod string
	// Client is the app's `c`, only once it signed in, for the same reason.
	Client string
	// Status is the Subsonic error code, 0 for success, or the HTTP status
	// of an answer that is no Subsonic answer (a stream, a cover, an
	// unknown method).
	Status int
	Took   time.Duration
}

// OnRequest is called after each /rest/ request.
func (s *Server) OnRequest(f func(Answered)) { s.onRequest = f }

// recorder notes what was answered, for OnRequest.
type recorder struct {
	http.ResponseWriter
	status   int
	subsonic int // -1 until a Subsonic answer is written
}

func (w *recorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *recorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the connection beneath.
func (w *recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *recorder) answered(method string, r *request, took time.Duration) Answered {
	a := Answered{Endpoint: "/rest/" + method, HTTPMethod: r.Method, Status: w.subsonic, Took: took}
	// A made-up method is answered with Subsonic's generic error, code 0,
	// which would count it as a success.
	if a.Status < 0 || method == "" {
		a.Status = w.status
		if a.Status == 0 {
			a.Status = http.StatusOK
		}
	}
	if r.user != nil {
		a.Client = r.FormValue("c")
	}
	return a
}
