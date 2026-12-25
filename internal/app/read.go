package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/servera-build/extension-errors/internal/page"
	"github.com/servera-build/extension-errors/internal/servera"
	"github.com/servera-build/extension-errors/internal/trace"
)

const (
	batch       = 500
	maxReplicas = 500
	linesBefore = 20
	// settle is how long after its last line an error is taken for complete.
	settle = 3 * time.Second
)

type Line struct {
	At          time.Time      `json:"at"`
	Service     string         `json:"service"`
	Environment string         `json:"environment"`
	Deployment  string         `json:"deployment"`
	Replica     string         `json:"replica"`
	Stream      string         `json:"stream"`
	Level       string         `json:"level"`
	Text        string         `json:"text"`
	Fields      map[string]any `json:"fields"`
}

// replica is what one running copy of a service wrote last.
type replica struct {
	touched time.Time
	last    []written
	streams map[string]*stream
}

type written struct {
	at   time.Time
	text string
}

// stream is where the lines of a trace are joined.
type stream struct {
	trace.Reader
	service, deployment string
	began               time.Time
	before              []string
}

// follow reads the logs until ctx ends, first those that Servera still has.
func (a *App) follow(ctx context.Context) {
	for ctx.Err() == nil {
		a.mu.Lock()
		after := a.state.Cursor
		a.mu.Unlock()
		if after == "" {
			after = "start"
		}
		wait := 50
		if !a.state.CaughtUp { // only this loop changes it
			wait = 0 // an answer at once that has no lines is then the end
		}
		var got struct {
			Cursor string
			Lines  []Line
		}
		asked := time.Now()
		err := a.api.Call(ctx, "GET", fmt.Sprintf("/logs?after=%s&limit=%d&wait=%d", url.QueryEscape(after), batch, wait), nil, &got)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("cannot read the logs", "error", err)
				servera.Sleep(ctx, a.pace*10)
			}
			continue
		}
		a.read(ctx, got.Lines)
		a.mu.Lock()
		if a.state.Cursor != got.Cursor {
			a.state.Cursor, a.dirty = got.Cursor, true
		}
		// Servera looks for two seconds at most: an empty answer after that long only means that it goes on.
		if n := len(got.Lines); n == 0 && time.Since(asked) < 1500*time.Millisecond || n > 0 && a.now().Sub(got.Lines[n-1].At) < time.Minute {
			a.state.CaughtUp = true
		}
		a.mu.Unlock()
		// Where much is written, each call brings more: a few calls a second would use up the limit.
		if len(got.Lines) < batch {
			servera.Sleep(ctx, 4*a.pace)
		} else {
			servera.Sleep(ctx, a.pace)
		}
	}
}

func (a *App) read(ctx context.Context, lines []Line) {
	a.reading.Lock()
	defer a.reading.Unlock()
	if len(lines) > 0 {
		a.mu.Lock()
		if first := lines[0].At; a.state.Since.IsZero() || first.Before(a.state.Since) {
			a.state.Since = first
		}
		a.mu.Unlock()
	}
	for i := range lines {
		a.line(ctx, &lines[i])
	}
}

func (a *App) line(ctx context.Context, l *Line) {
	now := a.now()
	service := l.Service + "/" + l.Environment
	id := service + "/" + l.Replica
	r := a.replicas[id]
	if r == nil {
		if len(a.replicas) >= maxReplicas {
			a.dropReplica(ctx)
		}
		r = &replica{streams: map[string]*stream{}}
		a.replicas[id] = r
	}
	r.touched = now
	if l.Fields == nil && l.Level == "error" && strings.HasPrefix(l.Text, "{") {
		// A JSON line whose fields Servera left out, because a secret could be put together from them.
		if json.Unmarshal([]byte(l.Text), &l.Fields) == nil {
			l.Text = trace.Message(l.Fields)
		}
	}
	if l.Fields != nil {
		if l.Level == "error" {
			a.found(ctx, service, l.Deployment, l.At, trace.Structured(l.Text, l.Fields), r.before(l.At))
		}
		r.wrote(l.At, l.Text)
		return
	}
	s := r.streams[l.Stream]
	if s == nil {
		if len(r.streams) >= 4 { // stdout and stderr; a name nobody foresaw is no reason to grow
			return
		}
		s = &stream{}
		r.streams[l.Stream] = s
	}
	for text := range strings.SplitSeq(l.Text, "\n") {
		was := *s
		open := s.Open()
		e := s.Read(l.At, l.Level, text)
		if e != nil {
			a.found(ctx, was.service, was.deployment, was.began, e, was.before)
		}
		if s.Open() && (!open || e != nil) {
			s.service, s.deployment, s.began, s.before = service, l.Deployment, l.At, r.before(l.At)
		}
		r.wrote(l.At, text)
	}
}

func (r *replica) wrote(at time.Time, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if len(r.last) == linesBefore {
		copy(r.last, r.last[1:])
		r.last = r.last[:linesBefore-1]
	}
	// Cloned: a short piece would otherwise keep the whole answer it came in.
	r.last = append(r.last, written{at, strings.Clone(page.Line(text, 300))})
}

// before are the lines before an error, each with how long before: a page does not know the time zone of
// who reads it.
func (r *replica) before(at time.Time) []string {
	ago, wide := make([]string, len(r.last)), 0
	for i, w := range r.last {
		ago[i] = "0"
		if d := at.Sub(w.at); d >= 100*time.Millisecond {
			ago[i] = fmt.Sprintf("-%.1f", d.Seconds())
		}
		wide = max(wide, len(ago[i]))
	}
	out := make([]string, len(r.last))
	for i, w := range r.last {
		out[i] = fmt.Sprintf("%*s s  %s", wide, ago[i], w.text)
	}
	return out
}

// complete ends the errors after which nothing came.
func (a *App) complete(ctx context.Context, now time.Time) {
	a.reading.Lock()
	defer a.reading.Unlock()
	for id, r := range a.replicas {
		if now.Sub(r.touched) < settle {
			continue
		}
		a.end(ctx, r)
		if now.Sub(r.touched) > time.Hour {
			delete(a.replicas, id)
		}
	}
}

func (a *App) end(ctx context.Context, r *replica) {
	for _, s := range r.streams {
		if e := s.End(); e != nil {
			a.found(ctx, s.service, s.deployment, s.began, e, s.before)
		}
	}
}

func (a *App) dropReplica(ctx context.Context) {
	oldest := ""
	for id, r := range a.replicas {
		if oldest == "" || r.touched.Before(a.replicas[oldest].touched) {
			oldest = id
		}
	}
	a.end(ctx, a.replicas[oldest])
	delete(a.replicas, oldest)
}

// found records an error, after asking about a deployment it does not know yet.
func (a *App) found(ctx context.Context, service, deployment string, at time.Time, e *trace.Error, before []string) {
	now := a.now()
	a.mu.Lock()
	sv := a.state.Services[service]
	unknown := sv != nil && deployment != "" && sv.deployment(deployment) == nil && now.Sub(sv.asked) > 10*time.Second
	a.mu.Unlock()
	if sv == nil {
		return // of a project it was not given
	}
	if unknown {
		if err := a.deployments(ctx, service); err != nil {
			slog.Error("cannot read the deployments", "error", err)
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if n := len(before); n > 0 && strings.HasSuffix(before[n-1], page.Line(e.Lines[0], 300)) {
		before = before[:n-1] // it turned out to be the first line of the trace
	}
	a.state.record(service, deployment, at, now, e, before)
	a.dirty = true
}
