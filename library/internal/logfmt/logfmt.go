// Package logfmt writes the library's log the way connect writes its own
// (connect/main.py), so the two read as one in `docker logs`:
//
//	14:27:53 INFO    scanner   scan done library=Music files=2
//
// the time, the level coloured and padded, the logger's name, the message
// and its values.
package logfmt

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
)

// nameKey is the attribute Named sets; it heads the line instead of
// following the message.
const nameKey = "logger"

// Named is log under a name of its own, as connect's loggers have.
func Named(log *slog.Logger, name string) *slog.Logger {
	return log.With(nameKey, name)
}

// The colours of connect's levels.
var levelColours = map[slog.Level]string{
	slog.LevelDebug: "\033[34m",       // blue
	slog.LevelInfo:  "\033[32m",       // green
	slog.LevelWarn:  "\033[38;5;208m", // orange
	slog.LevelError: "\033[31m",       // red
}

const colourReset = "\033[0m"

// Sink is one place the lines go: the terminal shows the time of day in
// colour, connect's log file the date as well and no colour, as connect
// writes them there.
type Sink struct {
	W      io.Writer
	Dated  bool
	Colour bool
}

// Handler is a slog.Handler for that format.
type Handler struct {
	out   *output
	level slog.Leveler
	name  string
	attrs string // the values of With, already formatted
	group string
}

type output struct {
	mu    sync.Mutex
	sinks []Sink
}

// New writes to every sink from level up, under name until Named gives
// another.
func New(level slog.Leveler, name string, sinks ...Sink) *Handler {
	return &Handler{out: &output{sinks: sinks}, level: level, name: name}
}

func (h *Handler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.level.Level()
}

func (h *Handler) Handle(_ context.Context, r slog.Record) error {
	t := r.Time
	if t.IsZero() {
		t = time.Now()
	}
	var rest strings.Builder
	fmt.Fprintf(&rest, " %-9s %s", h.name, r.Message)
	rest.WriteString(h.attrs)
	r.Attrs(func(a slog.Attr) bool {
		writeAttr(&rest, h.group, a)
		return true
	})
	rest.WriteByte('\n')
	level := fmt.Sprintf("%-7s", levelName(r.Level))

	h.out.mu.Lock()
	defer h.out.mu.Unlock()
	var first error
	for _, s := range h.out.sinks {
		stamp := t.Format("15:04:05")
		if s.Dated {
			stamp = t.Format("2006-01-02 15:04:05")
		}
		lv := level
		if c, ok := levelColours[r.Level]; ok && s.Colour {
			lv = c + level + colourReset
		}
		// One write a line: the file is shared with connect.
		if _, err := io.WriteString(s.W, stamp+" "+lv+rest.String()); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	var b strings.Builder
	for _, a := range attrs {
		if a.Key == nameKey && h.group == "" {
			c.name = a.Value.String()
			continue
		}
		writeAttr(&b, h.group, a)
	}
	c.attrs += b.String()
	return &c
}

func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	c := *h
	c.group = h.group + name + "."
	return &c
}

// levelName is Python's name for it: WARNING, not WARN.
func levelName(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return "ERROR"
	case l >= slog.LevelWarn:
		return "WARNING"
	case l >= slog.LevelInfo:
		return "INFO"
	default:
		return "DEBUG"
	}
}

func writeAttr(b *strings.Builder, prefix string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		p := prefix
		if a.Key != "" {
			p += a.Key + "."
		}
		for _, g := range a.Value.Group() {
			writeAttr(b, p, g)
		}
		return
	}
	b.WriteByte(' ')
	b.WriteString(prefix + a.Key)
	b.WriteByte('=')
	b.WriteString(quoted(a.Value.String()))
}

// quoted leaves a plain value as it is and quotes one a reader could not
// tell where it ends.
func quoted(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\n\"=") {
		return strconv.Quote(s)
	}
	return s
}
