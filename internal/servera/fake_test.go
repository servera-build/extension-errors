package servera_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/servera-build/extension-errors/internal/extui"
)

// Fake is Servera as an extension sees it: the routes of the contract with their limits, and the real
// rules for pages. What breaks one of them fails the test. Its clock runs 300 times as fast as the wall's
// and can jump, so an hour does not have to be waited for.
type Fake struct {
	t      *testing.T
	server *httptest.Server
	Links  []string

	mu        sync.Mutex
	changed   *sync.Cond
	began     time.Time
	jumped    time.Duration
	topics    map[string]bool
	cursor    int
	presses   []map[string]any
	results   map[string]map[string]any
	Leaving   bool
	Left      bool
	calls     []time.Time
	writes    []time.Time
	Pages     map[string]*extui.Page
	Needs     map[string]map[string]any
	Projects  []obj
	Services  []obj
	Deploys   []obj // newest first
	Lines     []obj
	asked     int // the place in Lines from which it last asked
	Elsewhere int // how many of the next answers of the logs found only lines of other projects
	open      int // calls that are not answered yet
	PublicURL string
	Trouble   int           // how many of the next calls fail with 502
	Patience  time.Duration // of Until: 10 s, but a real program takes its time
}

type obj = map[string]any

const (
	token  = "srvx_test"
	faster = 300
)

var start = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func id(n int) string { return fmt.Sprintf("0198c1d2-7a10-7c3e-9b1f-%012d", n) }

func newFake(t *testing.T) *Fake {
	f := &Fake{t: t, began: time.Now(), topics: map[string]bool{}, results: map[string]map[string]any{},
		Pages: map[string]*extui.Page{}, Needs: map[string]map[string]any{}, Projects: []obj{{"id": id(900), "name": "Shop"}}}
	f.changed = sync.NewCond(&f.mu)
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now()
}
func (f *Fake) now() time.Time { return start.Add(time.Since(f.began)*faster + f.jumped) }

// Skip lets time pass at once.
func (f *Fake) Skip(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.jumped += d
}

// Tell changes something and says so to the extension.
func (f *Fake) Tell(topic string, change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
	f.topics[topic] = true
	f.changed.Broadcast()
}

// AddService puts a service into the first project, in production.
func (f *Fake) AddService(n int, name string) { f.AddServiceTo(0, n, name) }

// AddServiceTo puts a service into one of the projects, in production.
func (f *Fake) AddServiceTo(project, n int, name string) {
	f.Tell("services", func() {
		f.Services = append(f.Services, obj{"id": id(n), "name": name, "project": f.Projects[project], "kind": "app", "state": "online",
			"environment": obj{"id": id(800), "name": "production", "production": true}, "addresses": []string{}})
	})
}

// Deploy makes a deployment of a service live.
func (f *Fake) Deploy(service, deployment int, message, by string) {
	f.Tell("services", func() {
		now := f.now()
		d := obj{"id": id(deployment), "service": id(service), "environment": id(800), "status": "active", "message": message, "commit": "3f2a",
			"by": by, "createdAt": now.Add(-time.Second), "activeAt": now}
		f.Deploys = append([]obj{d}, f.Deploys...)
		for _, s := range f.Services {
			if s["id"] == id(service) {
				s["deployment"] = d
			}
		}
	})
}

// Log writes lines of a service, a level and a text by turns.
func (f *Fake) Log(service, deployment int, lines ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := 0; i < len(lines); i += 2 {
		f.Lines = append(f.Lines, obj{"at": f.now().Add(time.Duration(i) * time.Microsecond), "service": id(service), "environment": id(800), "deployment": id(deployment),
			"replica": "r1", "stream": "stderr", "level": lines[i], "text": lines[i+1]})
	}
	f.changed.Broadcast()
}

// Press presses a button the way a person does, if the page has it, and returns how that ended.
func (f *Fake) Press(page, action, block, row string, input obj) obj {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.Pages[page]
	if p == nil {
		f.t.Fatalf("there is no page %q", page)
	}
	if extui.Seen(p, action, block, row) == "" {
		f.t.Fatalf("%q has no button %q there:\n%s", page, action, f.outline(page))
	}
	answers, wrong := p.Actions[action].Input(input)
	if len(wrong) > 0 {
		f.t.Fatalf("wrong answers: %v", wrong)
	}
	press := "p" + strconv.Itoa(len(f.results)+len(f.presses)+1)
	f.presses = append(f.presses, obj{"id": press, "page": page, "action": action, "block": block, "row": row, "input": answers,
		"by": obj{"id": "u_1", "name": "Ada"}, "at": f.now()})
	f.changed.Broadcast()
	for end := time.Now().Add(10 * time.Second); f.results[press] == nil; f.wait() {
		if time.Now().After(end) {
			f.t.Fatal("the press was not answered")
		}
	}
	return f.results[press]
}

func (f *Fake) wait() {
	f.mu.Unlock()
	time.Sleep(time.Millisecond)
	f.mu.Lock()
}

// Until waits for something to become true.
func (f *Fake) Until(what string, is func() bool) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for end := time.Now().Add(max(f.Patience, 10*time.Second)); !is(); f.wait() {
		if time.Now().After(end) {
			for page := range f.Pages {
				f.t.Log(f.outline(page))
			}
			f.t.Fatalf("not in time: %s\nneeds: %v", what, f.Needs)
		}
	}
}

// Shows waits until a page has all these words, and returns its outline.
func (f *Fake) Shows(page string, words ...string) string {
	f.t.Helper()
	var said string
	f.Until(fmt.Sprintf("%q shows %q", page, words), func() bool {
		said = f.outline(page)
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(said, w) })
	})
	return said
}

func (f *Fake) Outline(page string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.outline(page)
}

func (f *Fake) outline(page string) string {
	p := f.Pages[page]
	if p == nil {
		return ""
	}
	return extui.Outline(extui.Compile(page, "Extension", p, names{f}, extui.Level))
}

type names struct{ f *Fake }

func (n names) Service(is uuid.UUID) (string, extui.ViewPlace, bool) {
	for _, s := range n.f.Services {
		if s["id"] == is.String() {
			return s["name"].(string), extui.ViewPlace{ServiceID: &is}, true
		}
	}
	return "", extui.ViewPlace{}, false
}
func (n names) Project(is uuid.UUID) (string, extui.ViewPlace, bool) {
	return "Shop", extui.ViewPlace{ProjectID: &is}, is.String() == id(900)
}
func (n names) Deployment(is uuid.UUID) (extui.ViewPlace, bool) {
	return extui.ViewPlace{DeploymentID: &is}, slices.ContainsFunc(n.f.Deploys, func(d obj) bool { return d["id"] == is.String() })
}

// ---- the routes ----------------------------------------------------------------------------------

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	if r.Header.Get("Authorization") != "Bearer "+token {
		f.t.Error("a call without the token")
		no(w, 401, "token", "")
		return
	}
	if f.Trouble > 0 {
		f.Trouble--
		http.Error(w, "<html>restarting", 502)
		return
	}
	if f.open++; f.open > 10 {
		f.t.Error("more than 10 calls at a time")
	}
	defer func() { f.open-- }()
	if !f.within(&f.calls, 300) {
		f.t.Error("more than 300 calls a minute")
	}
	page, isPage := strings.CutPrefix(r.URL.Path, "/pages/")
	need, isNeed := strings.CutPrefix(r.URL.Path, "/needs/")
	press, isPress := strings.CutPrefix(r.URL.Path, "/presses/")
	switch route := r.Method + " " + r.URL.Path; {
	case route == "GET /":
		yes(w, obj{"servera": "v1.0.0", "contract": 1, "level": 1, "projects": f.Projects, "publicUrl": f.PublicURL})
	case route == "POST /next":
		f.next(w, r, body)
	case f.Leaving && r.Method == "PUT":
		no(w, 409, "leaving", "")
	case isPage && r.Method == "PUT":
		if !f.within(&f.writes, 60) {
			f.t.Error("more than 60 pages a minute")
		}
		if f.store(page, body) != nil {
			no(w, 422, "invalid", "")
			return
		}
		w.WriteHeader(204)
	case isPage && r.Method == "DELETE":
		f.within(&f.writes, 60)
		delete(f.Pages, page)
		w.WriteHeader(204)
	case isPress:
		var result struct {
			Result, Say, Open string
			Errors            map[string]string
			Pages             map[string]json.RawMessage
		}
		if json.Unmarshal(body, &result) != nil || result.Result != "done" && result.Result != "failed" || len([]rune(result.Say)) > 160 {
			f.t.Errorf("no result: %s", body)
		}
		for page, raw := range result.Pages {
			_ = f.store(page, raw)
		}
		if result.Open != "" && f.Pages[result.Open] == nil {
			f.t.Errorf("a press opens %q, which is not there", result.Open)
		}
		f.results[press] = obj{"result": result.Result, "say": result.Say, "open": result.Open, "errors": result.Errors}
		w.WriteHeader(204)
	case isNeed && r.Method == "PUT":
		var n struct{ Rank, Title, Detail, Page, Project string }
		if json.Unmarshal(body, &n) != nil || n.Rank != "broken" && n.Rank != "waiting" || n.Title == "" || len([]rune(n.Title)) > 80 || len([]rune(n.Detail)) > 160 {
			f.t.Errorf("no line: %s", body)
		}
		if f.Needs[need] == nil && len(f.Needs) == 3 {
			f.t.Error("a fourth line in What Needs You")
		}
		if n.Page != "" && f.Pages[n.Page] == nil {
			f.t.Errorf("a line leads to %q, which is not there", n.Page)
		}
		f.Needs[need] = obj{"rank": n.Rank, "title": n.Title, "detail": n.Detail, "page": n.Page, "project": n.Project}
		w.WriteHeader(204)
	case isNeed && r.Method == "DELETE":
		delete(f.Needs, need)
		w.WriteHeader(204)
	case route == "GET /services":
		yes(w, f.Services)
	case route == "GET /deployments":
		out := []obj{}
		for _, d := range f.Deploys {
			if d["service"] == r.URL.Query().Get("service") && d["environment"] == r.URL.Query().Get("environment") {
				out = append(out, d)
			}
		}
		yes(w, out[:min(len(out), 20)])
	case route == "GET /logs":
		f.logs(w, r)
	case route == "POST /left":
		f.Left = true
		w.WriteHeader(204)
	default:
		f.t.Errorf("no such route: %s", route)
		no(w, 404, "not-found", "")
	}
}

func (f *Fake) next(w http.ResponseWriter, r *http.Request, body []byte) {
	var ask struct {
		After string
		Wait  int
	}
	_ = json.Unmarshal(body, &ask)
	unknown := ask.After != "c"+strconv.Itoa(f.cursor)
	if unknown {
		f.topics = map[string]bool{"services": true, "variables": true, "settings": true}
	}
	f.hold(r.Context(), ask.Wait, func() bool { return len(f.topics) > 0 || len(f.presses) > 0 || f.Leaving && !f.Left })
	changed := []string{}
	for topic := range f.topics {
		changed = append(changed, topic)
	}
	f.cursor++
	yes(w, obj{"cursor": "c" + strconv.Itoa(f.cursor), "changed": changed, "leaving": f.Leaving, "presses": f.presses, "something": "new"})
	f.topics, f.presses = map[string]bool{}, nil
}

func (f *Fake) logs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from := len(f.Lines)
	switch after := q.Get("after"); after {
	case "":
	case "start":
		from = 0
	default:
		from, _ = strconv.Atoi(after)
	}
	f.asked = from
	wait, _ := strconv.Atoi(q.Get("wait"))
	f.hold(r.Context(), wait, func() bool { return len(f.Lines) > from || f.Elsewhere > 0 })
	if f.Elsewhere > 0 {
		f.Elsewhere--
		yes(w, obj{"cursor": strconv.Itoa(from), "lines": []obj{}, "more": true})
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	to := min(len(f.Lines), from+limit)
	yes(w, obj{"cursor": strconv.Itoa(to), "lines": f.Lines[from:to], "more": to < len(f.Lines)})
}

// hold waits as Servera does, in the time of the test.
func (f *Fake) hold(ctx context.Context, seconds int, ready func() bool) {
	for end := time.Now().Add(time.Duration(seconds) * time.Second / faster); !ready() && time.Now().Before(end) && ctx.Err() == nil; {
		f.wait()
	}
}

func (f *Fake) within(calls *[]time.Time, most int) bool {
	now := f.now()
	*calls = append(slices.DeleteFunc(*calls, func(t time.Time) bool { return now.Sub(t) > time.Minute }), now)
	return len(*calls) <= most
}

func (f *Fake) store(page string, raw []byte) error {
	p, err := extui.Parse(page, raw, extui.Rules{Links: f.Links})
	if err != nil {
		f.t.Errorf("Servera refuses the page %q: %v\n%s", page, err, raw)
		return err
	}
	if f.Pages[page] = p; len(f.Pages) > 100 {
		f.t.Error("more than 100 pages")
	}
	return nil
}

func yes(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
func no(w http.ResponseWriter, status int, code, path string) {
	w.WriteHeader(status)
	yes(w, obj{"error": obj{"code": code, "message": "No: " + code, "path": path}})
}
