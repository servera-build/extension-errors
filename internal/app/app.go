package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/servera-build/extension-errors/internal/page"
	"github.com/servera-build/extension-errors/internal/servera"
)

type App struct {
	api  *servera.Client
	file string
	now  func() time.Time
	pace time.Duration // between two calls for logs

	// Taken in this order: reading, sending, mu. mu is never held while Servera is asked something.
	reading  sync.Mutex
	replicas map[string]*replica

	sending sync.Mutex // one page at a time, so that an old one never replaces a newer one
	sent    map[string]sent
	writes  []time.Time
	anew    bool // Servera may have none of the pages and lines
	swept   bool // what an earlier run left in What Needs You is gone

	mu       sync.Mutex
	state    *State
	projects int
	leaving  bool
	dirty    bool
}

// sent is a page as Servera has it, for this run of the program.
type sent struct {
	is [32]byte
	at time.Time
}

// Pages may be written 60 times a minute. The rest is left for what somebody presses.
const maxWrites = 40

func New(api *servera.Client, file string, now func() time.Time) (*App, error) {
	state, err := Load(file, now())
	if err != nil {
		return nil, err
	}
	return &App{api: api, file: file, now: now, pace: api.Pause / 2, state: state,
		replicas: map[string]*replica{}, sent: map[string]sent{}, dirty: true}, nil
}

// Run works until ctx ends, and keeps what it knows.
func (a *App) Run(ctx context.Context) error {
	var all sync.WaitGroup
	ready := make(chan struct{})
	all.Go(func() {
		select {
		case <-ready:
			a.follow(ctx)
		case <-ctx.Done():
		}
	})
	all.Go(func() {
		select {
		case <-ready:
		case <-ctx.Done():
			return
		}
		saved := a.now()
		for servera.Sleep(ctx, 5*a.api.Pause) {
			a.complete(ctx, a.now())
			a.publish(ctx)
			if a.now().Sub(saved) > time.Minute {
				a.save()
				saved = a.now()
			}
		}
	})
	var once sync.Once
	err := a.api.Run(ctx, servera.Extension{
		Changed: func(ctx context.Context, topics []string) error {
			err := a.look(ctx)
			if err == nil {
				if len(topics) > 1 { // every topic: a Servera that began anew, maybe from a backup
					a.sending.Lock()
					clear(a.sent)
					a.anew = true
					a.sending.Unlock()
				}
				once.Do(func() { close(ready) })
			}
			return err
		},
		Press: a.press,
		Leave: a.leave,
	})
	all.Wait()
	a.save()
	return err
}

func (a *App) save() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.state.expire(a.now())
	if !a.dirty {
		return
	}
	err := a.state.Save(a.file)
	if err != nil {
		slog.Error("cannot keep what was read", "error", err)
	}
	a.dirty = err != nil // tried again in a minute
}

// look reads which projects and services there are.
func (a *App) look(ctx context.Context) error {
	var about struct{ Projects []struct{ ID string } }
	if err := a.api.Call(ctx, "GET", "/", nil, &about); err != nil {
		return err
	}
	var list []struct {
		ID, Name    string
		Project     struct{ ID, Name string }
		Environment struct {
			ID, Name   string
			Production bool
		}
		Deployment *struct{ ID, Status string }
	}
	if err := a.api.Call(ctx, "GET", "/services", nil, &list); err != nil {
		return err
	}
	a.mu.Lock()
	a.projects = len(about.Projects)
	here := map[string]bool{}
	var ask, added []string
	for _, s := range list {
		key := s.ID + "/" + s.Environment.ID
		here[key] = true
		sv := a.state.Services[key]
		if sv == nil || sv.Gone {
			// Gone and given back, it is learned again: nobody read its logs meanwhile.
			sv = &Service{ID: s.ID, Environment: s.Environment.ID}
			a.state.Services[key] = sv
			added = append(added, key)
		}
		sv.Name, sv.Project, sv.ProjectName, sv.In = s.Name, s.Project.ID, s.Project.Name, ""
		if !s.Environment.Production {
			sv.In = s.Environment.Name
		}
		latest := ""
		if s.Deployment != nil {
			latest = s.Deployment.ID + " " + s.Deployment.Status
		}
		if sv.Latest != latest || sv.Deployments == nil && latest != "" {
			sv.Latest = latest
			ask = append(ask, key)
		}
	}
	for key, sv := range a.state.Services {
		sv.Gone = !here[key]
	}
	a.dirty = true
	a.mu.Unlock()
	for _, key := range ask {
		if err := a.deployments(ctx, key); err != nil {
			a.mu.Lock()
			a.state.Services[key].Latest = "" // asked again the next time
			a.mu.Unlock()
			return err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	for _, key := range added {
		// A service that was there before Errors saw it has errors that are not new.
		sv := a.state.Services[key]
		if slices.ContainsFunc(sv.Deployments, func(d Deployment) bool { return now.Sub(d.CreatedAt) > 15*time.Minute }) {
			sv.LearnUntil = now.Add(learning)
		}
		if first := a.state.Installed.Add(learning); sv.LearnUntil.Before(first) {
			sv.LearnUntil = first
		}
	}
	return nil
}

func (a *App) deployments(ctx context.Context, key string) error {
	a.mu.Lock()
	sv := a.state.Services[key]
	sv.asked = a.now()
	path := "/deployments?limit=20&service=" + url.QueryEscape(sv.ID) + "&environment=" + url.QueryEscape(sv.Environment)
	a.mu.Unlock()
	var list []Deployment
	if err := a.api.Call(ctx, "GET", path, nil, &list); err != nil {
		return err
	}
	for i := range list {
		first, _, _ := strings.Cut(strings.TrimSpace(list[i].Message), "\n")
		list[i].Message = page.Plain(first, 100)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.Services[key] != nil {
		a.state.deployed(key, list)
		a.dirty = true
	}
	return nil
}

// ---- what people see ---------------------------------------------------------------------------

type draft struct {
	id string
	is [32]byte
	*page.Page
}

func drafted(id string, p *page.Page) draft {
	b, _ := json.Marshal(p)
	return draft{id, sha256.Sum256(b), p}
}

// publish sends the pages that changed: first those that Servera does not have yet, then home, then those
// it has had the longest. A page that changes all the time goes once a minute.
func (a *App) publish(ctx context.Context) {
	now := a.now()
	a.mu.Lock()
	if a.leaving {
		a.mu.Unlock()
		return
	}
	shown := map[string]bool{"home": true}
	var drafts []draft
	for _, g := range a.state.shown() {
		shown[pageOf(g)] = true
		drafts = append(drafts, drafted(pageOf(g), a.state.page(g, now)))
	}
	if p := a.state.ignored(); p != nil {
		shown["ignored"] = true
		drafts = append(drafts, drafted("ignored", p))
	}
	var gone []*Group
	for _, g := range a.state.Groups {
		if !shown[pageOf(g)] {
			g.Trace, g.Before = nil, nil
			if g.Paged {
				gone = append(gone, g)
			}
		}
	}
	paged := map[string]bool{}
	for _, g := range a.state.Groups {
		paged[pageOf(g)] = g.Paged
	}
	a.mu.Unlock()

	// Room first: Servera keeps 100 pages.
	for _, g := range gone {
		if !a.write(ctx, "DELETE", draft{id: pageOf(g)}) {
			break
		}
	}
	if !shown["ignored"] && !a.lastSent("ignored").IsZero() {
		a.write(ctx, "DELETE", draft{id: "ignored"})
	}
	slices.SortStableFunc(drafts, func(x, y draft) int {
		return cmp.Or(cmp.Compare(btoi(paged[x.id]), btoi(paged[y.id])), a.lastSent(x.id).Compare(a.lastSent(y.id)))
	})
	home := false
	for _, d := range drafts {
		if paged[d.id] && !home {
			a.home(ctx)
			home = true
		}
		if a.due(d, time.Minute) && !a.write(ctx, "PUT", d) {
			break
		}
	}
	a.home(ctx)
	a.putNeeds(ctx)
}

func (a *App) home(ctx context.Context) {
	a.mu.Lock()
	d := drafted("home", a.state.home(a.now(), a.projects))
	a.mu.Unlock()
	if a.due(d, 10*time.Second) {
		a.write(ctx, "PUT", d)
	}
}

func (a *App) lastSent(id string) time.Time {
	a.sending.Lock()
	defer a.sending.Unlock()
	return a.sent[id].at
}

func (a *App) due(d draft, every time.Duration) bool {
	a.sending.Lock()
	defer a.sending.Unlock()
	was, ok := a.sent[d.id]
	return !ok || was.is != d.is && a.now().Sub(was.at) >= every
}

// write sends or deletes a page, and says false when no more can be sent now.
func (a *App) write(ctx context.Context, method string, d draft) bool {
	a.sending.Lock()
	defer a.sending.Unlock()
	now := a.now()
	a.writes = slices.DeleteFunc(a.writes, func(t time.Time) bool { return now.Sub(t) > time.Minute })
	if len(a.writes) >= maxWrites && d.id != "home" {
		return false
	}
	a.mu.Lock()
	var g *Group
	for _, x := range a.state.Groups {
		if pageOf(x) == d.id {
			g = x
		}
	}
	if method == "PUT" && d.id != "home" {
		// Drawn again: a press may have changed it since.
		switch {
		case g != nil:
			d = drafted(d.id, a.state.page(g, now))
		case d.id == "ignored":
			if p := a.state.ignored(); p != nil {
				d = drafted(d.id, p)
			}
		}
	}
	a.mu.Unlock()
	a.writes = append(a.writes, now)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var body any
	if method == "PUT" {
		body = d.Page
	}
	if err := a.api.Call(ctx, method, "/pages/"+d.id, body, nil); err != nil {
		if ctx.Err() == nil {
			slog.Error("a page was not taken", "page", d.id, "error", err)
		}
		if servera.Code(err) == "" {
			return false
		}
		// Servera will say the same again until the page is another one.
	}
	if method == "PUT" {
		a.sent[d.id] = sent{d.is, now}
	} else {
		delete(a.sent, d.id)
	}
	if g != nil {
		a.mu.Lock()
		g.Paged, a.dirty = method == "PUT", true
		a.mu.Unlock()
	}
	return true
}

// putNeeds brings the three lines in line with what is wanted. They have fixed names, so that one can
// never be left behind: at the start those that are not known are taken back.
func (a *App) putNeeds(ctx context.Context) {
	a.sending.Lock()
	anew := a.anew
	a.anew = false
	a.sending.Unlock()
	done := false
	defer func() {
		if anew && !done {
			a.sending.Lock()
			a.anew = true
			a.sending.Unlock()
		}
	}()
	a.mu.Lock()
	want := a.state.needs(a.now())
	had := maps.Clone(a.state.Needs)
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var free []string
	for _, key := range needKeys {
		told, there := had[key]
		if n, ok := want[told.About]; there && ok {
			if (anew || n != told.Need) && a.tell(ctx, key, told.About, n) != nil {
				return
			}
			delete(want, told.About)
			continue
		}
		if there || anew || !a.swept {
			if a.api.Call(ctx, "DELETE", "/needs/"+key, nil, nil) != nil {
				return
			}
			a.mu.Lock()
			delete(a.state.Needs, key)
			a.dirty = true
			a.mu.Unlock()
		}
		free = append(free, key)
	}
	a.swept = true
	for about, n := range want {
		if a.tell(ctx, free[0], about, n) != nil {
			return
		}
		free = free[1:]
	}
	done = true
}

var needKeys = []string{"1", "2", "3"}

func (a *App) tell(ctx context.Context, key, about string, n Need) error {
	if err := a.api.Call(ctx, "PUT", "/needs/"+key, n, nil); err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.Error("a line for What Needs You was not taken", "error", err)
		}
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.state.Needs[key], a.dirty = Told{about, n}, true
	return nil
}

// press does what somebody pressed on the page of an error.
func (a *App) press(_ context.Context, p servera.Press) servera.Result {
	a.sending.Lock() // until Servera has the pages that go with the answer
	r := a.pressed(p)
	r.Ended = a.ended
	return r
}

func (a *App) ended(err error) {
	if err != nil {
		clear(a.sent)
	}
	a.sending.Unlock()
}

// pressed is called with sending held.
func (a *App) pressed(p servera.Press) servera.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	var g *Group
	for _, x := range a.state.Groups {
		if pageOf(x) == p.Page && a.state.Services[x.Service] != nil {
			g = x
		}
	}
	if g == nil {
		return servera.Failed("This error is not there any more.")
	}
	r := servera.Result{Result: "done", Open: "home"}
	switch p.Action {
	case resolve:
		g.Resolved = &Resolved{At: now, Deployment: now}
		if live := a.state.Services[g.Service].live(); live != nil {
			g.Resolved.Deployment = live.CreatedAt
		}
		r.Say = "Resolved"
	case ignore:
		g.Ignored, r.Say = true, "Ignored"
	case back:
		g.Ignored, g.Resolved, r.Say, r.Open = false, nil, "Shown again", ""
	default:
		return servera.Failed("There is no such button.")
	}
	a.dirty = true
	r.Pages = map[string]*page.Page{"home": a.state.home(now, a.projects), pageOf(g): a.state.page(g, now)}
	for id, p := range r.Pages {
		a.sent[id] = sent{is: drafted(id, p).is}
	}
	return r
}

// leave takes back the lines; there is nothing of it elsewhere.
func (a *App) leave(ctx context.Context) error {
	a.mu.Lock()
	a.leaving = true
	a.mu.Unlock()
	for _, key := range needKeys {
		if err := a.api.Call(ctx, "DELETE", "/needs/"+key, nil, nil); err != nil {
			return err
		}
	}
	return nil
}
