// Package app is Errors: what it remembers (state.go), how it reads the logs (read.go), what it shows
// (pages.go) and when (app.go).
package app

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/servera-build/extension-errors/internal/trace"
)

const (
	slot      = 5 * time.Minute
	slots     = 288 // a day
	day       = 24 * time.Hour
	remember  = 30 * day
	learning  = time.Hour
	maxGroups = 2000
	maxKnown  = 50_000
	maxPages  = 98 // and home, and Ignored: Servera keeps 100
)

// State is all that is kept in /data. The place in the logs is saved together with what was read up to it.
type State struct {
	Cursor    string
	Installed time.Time
	CaughtUp  bool      // the kept logs were read to their end once
	Since     time.Time // the oldest line that was read
	Services  map[string]*Service
	Groups    map[string]*Group
	// Known are the errors there was no room for, with when they were last seen: they are not new either.
	Known map[string]int64
	Needs map[string]Told // the lines in "What needs you", by their key there: 1, 2 or 3
}

// Told is a line as it was sent, and what it is about.
type Told struct {
	About string
	Need
}

// Service is a service in one environment.
type Service struct {
	ID, Environment, Project string
	ProjectName              string
	Name, In                 string // In is the environment where it is not production
	Latest                   string // its newest deployment and how that is: another one means looking again
	LearnUntil               time.Time
	Deployments              []Deployment // newest first
	Gone                     bool

	asked time.Time
}

type Deployment struct {
	ID, Status, Message, By string
	CreatedAt               time.Time
	ActiveAt                *time.Time
}

// Group is one error, however often it happens.
type Group struct {
	ID, Service   string // Service is a key of State.Services
	Kind, Message string
	First, Last   time.Time // First is zero when it was there before it could be told when
	Total         int

	// Learned: it was there before Errors could tell what is new, and is never called that.
	Learned bool
	Began   Began // the deployment it was first seen in, or came back in
	Back    bool
	Count   int  // since it began
	Settled bool // a later deployment was quiet: it no longer needs anybody

	Resolved *Resolved
	Ignored  bool

	Recent, Days  []Bucket // for each 5 minutes of a day, for each day of 30
	Trace, Before []string
	Paged         bool // Servera has its page
}

type Began struct {
	Deployment, Message string
	At                  time.Time // when that deployment was made; zero until Servera said so
}

type Resolved struct{ At, Deployment time.Time }

type Bucket struct {
	Slot int64
	N    int
}

func (g *Group) open() bool { return g.Resolved == nil && !g.Ignored }

func add(b []Bucket, slot int64) []Bucket {
	i := len(b)
	for i > 0 && b[i-1].Slot > slot {
		i--
	}
	if i > 0 && b[i-1].Slot == slot {
		b[i-1].N++
		return b
	}
	return slices.Insert(b, i, Bucket{slot, 1})
}

func since(b []Bucket, slot int64) []Bucket {
	i := 0
	for i < len(b) && b[i].Slot < slot {
		i++
	}
	if i > 0 {
		b = slices.Clone(b[i:])
	}
	return b
}

func sum(b []Bucket) (n int) {
	for _, x := range b {
		n += x.N
	}
	return n
}

func slotOf(t time.Time) int64 { return t.Unix() / int64(slot/time.Second) }
func dayOf(t time.Time) int64  { return t.Unix() / int64(day/time.Second) }

// live is the newest deployment that ran, also when it crashed since.
func (s *Service) live() *Deployment {
	for i := range s.Deployments {
		if s.Deployments[i].ActiveAt != nil {
			return &s.Deployments[i]
		}
	}
	return nil
}

func (s *Service) deployment(id string) *Deployment {
	for i := range s.Deployments {
		if s.Deployments[i].ID == id {
			return &s.Deployments[i]
		}
	}
	return nil
}

// fresh says whether an error is new since the deploy: it began with the live deployment, or with a later
// one that never went live, perhaps because of it.
func (s *State) fresh(g *Group) bool {
	sv := s.Services[g.Service]
	if g.Learned || g.Began.At.IsZero() || sv == nil {
		return false
	}
	live := sv.live()
	return live != nil && !g.Began.At.Before(live.CreatedAt)
}

// record counts an error of a service, seen at a time in a deployment. It is known to Servera, and may
// not be here yet.
func (s *State) record(service, deployment string, at, now time.Time, e *trace.Error, before []string) {
	sv := s.Services[service]
	id := groupID(service, e)
	g := s.Groups[id]
	d := sv.deployment(deployment)
	if deployment == "" {
		d = sv.live()
	}
	began := Began{Deployment: deployment}
	if d != nil {
		began = beganWith(d)
	}
	switch {
	case g == nil:
		last, known := s.Known[id]
		known = known && at.Sub(time.Unix(last, 0)) < remember
		delete(s.Known, id)
		g = &Group{ID: id, Service: service, Kind: e.Kind, Message: e.Message, First: at, Began: began}
		if known {
			g.First = time.Time{}
		}
		// With no room left to remember what was there before, it is better to say too little.
		g.Learned = known || !s.CaughtUp || at.Before(sv.LearnUntil) || len(s.Known) >= maxKnown
		s.Groups[id] = g
	case g.Resolved != nil && d != nil && d.CreatedAt.After(g.Resolved.Deployment):
		g.Resolved, g.Back, g.Learned, g.Settled = nil, true, false, false
		g.Began, g.Count, g.Trace = began, 0, nil
	}
	if g.Trace == nil {
		g.Trace, g.Before = bounded(e.Lines, 8<<10), bounded(before, 5<<10)
	}
	g.Total++
	g.Count++
	if at.After(g.Last) {
		g.Last = at
	}
	g.Recent = since(add(g.Recent, slotOf(at)), slotOf(now)-slots+1)
	g.Days = since(add(g.Days, dayOf(at)), dayOf(now)-29)
	if len(s.Groups) > maxGroups {
		s.forget()
	}
}

func beganWith(d *Deployment) Began { return Began{d.ID, say(d), d.CreatedAt} }

// deployed takes what Servera says of a service's deployments, also for the errors that waited for it.
func (s *State) deployed(service string, list []Deployment) {
	sv := s.Services[service]
	sv.Deployments = list
	for _, g := range s.Groups {
		if g.Service == service && g.Began.At.IsZero() {
			if d := sv.deployment(g.Began.Deployment); d != nil {
				g.Began = beganWith(d)
			}
		}
	}
}

// forget makes room: the errors that were quiet the longest keep only that they existed.
func (s *State) forget() {
	list := make([]*Group, 0, len(s.Groups))
	for _, g := range s.Groups {
		list = append(list, g)
	}
	slices.SortFunc(list, func(a, b *Group) int {
		if a.Ignored != b.Ignored {
			return cmp.Compare(btoi(a.Ignored), btoi(b.Ignored))
		}
		return a.Last.Compare(b.Last)
	})
	for _, g := range list[:maxGroups/10] {
		if len(s.Known) < maxKnown {
			s.Known[g.ID] = g.Last.Unix()
		}
		delete(s.Groups, g.ID)
	}
}

// expire drops what was not seen for 30 days: seen again, it is new again.
func (s *State) expire(now time.Time) {
	for id, g := range s.Groups {
		if now.Sub(g.Last) > remember && !g.Ignored {
			delete(s.Groups, id)
		}
		g.Recent, g.Days = since(g.Recent, slotOf(now)-slots+1), since(g.Days, dayOf(now)-29)
	}
	for id, last := range s.Known {
		if now.Sub(time.Unix(last, 0)) > remember {
			delete(s.Known, id)
		}
	}
	for key, sv := range s.Services {
		if sv.Gone && !slices.ContainsFunc(mapValues(s.Groups), func(g *Group) bool { return g.Service == key }) {
			delete(s.Services, key)
		}
	}
}

func groupID(service string, e *trace.Error) string {
	return key8(service, e.Kind, e.Same(), e.Frame)
}

// key8 is a short name for what belongs together.
func key8(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func bounded(lines []string, most int) []string {
	for i, l := range lines {
		if most -= len(l); most < 0 {
			return slices.Clone(lines[:i])
		}
	}
	return slices.Clone(lines)
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func mapValues[K comparable, V any](m map[K]V) []V {
	out := make([]V, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// Load reads the state, or begins one.
func Load(file string, now time.Time) (*State, error) {
	s := &State{Installed: now}
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, s)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if s.Services == nil {
		s.Services = map[string]*Service{}
	}
	if s.Groups == nil {
		s.Groups = map[string]*Group{}
	}
	if s.Known == nil {
		s.Known = map[string]int64{}
	}
	if s.Needs == nil {
		s.Needs = map[string]Told{}
	}
	return s, err
}

// Save writes it beside the old one first, so that a power cut leaves one of the two.
func (s *State) Save(file string) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(file+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}
