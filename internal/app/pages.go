package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/servera-build/extension-errors/internal/page"
)

const (
	resolve = "resolve"
	ignore  = "ignore"
	back    = "back"
)

func pageOf(g *Group) string { return "error." + g.ID }

// shown are the errors that have a page, the most important first: what is new, what goes on, and then
// what somebody put aside. The oldest quiet ones have none.
func (s *State) shown() []*Group {
	var list []*Group
	for _, g := range s.Groups {
		if sv := s.Services[g.Service]; sv != nil && !sv.Gone {
			list = append(list, g)
		}
	}
	rank := func(g *Group) int {
		switch {
		case g.open() && s.fresh(g):
			return 0
		case g.open():
			return 1
		case g.Ignored:
			return 2
		}
		return 3
	}
	slices.SortFunc(list, func(a, b *Group) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), b.Last.Compare(a.Last), cmp.Compare(a.ID, b.ID))
	})
	return list[:min(len(list), maxPages)]
}

func (s *State) learning(now time.Time) bool {
	return !s.CaughtUp || now.Sub(s.Installed) < learning
}

// untilLearned says when that ends, in steps of ten minutes: the page is not sent again for every one.
func (s *State) untilLearned(now time.Time) string {
	left := learning - now.Sub(s.Installed)
	switch tens := int((left + 10*time.Minute - 1) / (10 * time.Minute)); {
	case left <= 0:
		return "soon" // it still reads what was logged before
	case tens >= 6:
		return "in an hour"
	default:
		return fmt.Sprintf("in %d minutes", 10*tens)
	}
}

// home is the first page.
func (s *State) home(now time.Time, projects int) *page.Page {
	p := &page.Page{Blocks: []page.Block{}}
	if projects == 0 {
		p.State = &page.State{Is: "off", Text: "No projects chosen", Note: "choose some in its settings"}
		return p
	}
	var fresh, old, ignored []page.Row
	for _, g := range s.shown() {
		row := page.Row{ID: g.ID, Title: title(g, 120), Note: s.name(g)}
		if g.Paged {
			row.Opens = page.Opens("page", pageOf(g))
		}
		switch {
		case g.Ignored:
			ignored = append(ignored, row)
		case g.Resolved != nil:
		case s.fresh(g):
			row.State, row.Value = "broken", page.Moment(g.Last)
			row.Note += ", " + times(g.Count)
			if g.Back {
				row.Note += ", came back"
			}
			fresh = append(fresh, row)
		default:
			// Amber while it goes on, grey once it was quiet for an hour.
			row.State = "off"
			if now.Sub(g.Last) < time.Hour {
				row.State = "waiting"
			}
			if today := sum(since(g.Recent, slotOf(now)-slots+1)); today > 0 {
				row.Note += ", " + times(today) + " in 24 hours"
			} else {
				row.Note += ", " + times(sum(g.Days)) + " in 30 days"
			}
			old = append(old, row)
		}
	}
	news, backs := 0, 0 // of all, also of those there is no room to show
	for _, g := range s.Groups {
		if sv := s.Services[g.Service]; g.open() && s.fresh(g) && !sv.Gone {
			backs += btoi(g.Back)
			news += btoi(!g.Back)
		}
	}
	p.State = &page.State{Is: "fine", Text: "No new errors", Note: "since the last deploy"}
	switch {
	case news+backs > 0:
		p.State.Is = "broken"
		var said []string
		if news > 0 {
			said = append(said, plural(news, "new error", "new errors"))
		}
		if backs > 0 {
			said = append(said, plural(backs, "came back", "came back"))
		}
		p.State.Text = strings.Join(said, ", ")
	case s.learning(now):
		p.State = &page.State{Is: "working", Text: "Learning your errors", Note: s.untilLearned(now) + " it can tell which are new"}
	}
	if len(fresh) > 0 {
		p.Blocks = append(p.Blocks, page.Block{ID: "new", Kind: "rows", Title: "New", Rows: fresh})
	}
	if c, ok := s.chart(now); ok {
		p.Blocks = append(p.Blocks, c)
	}
	if s.learning(now) {
		p.Blocks = append(p.Blocks, page.Block{ID: "old", Kind: "rows", Title: "So Far", Rows: old, Empty: "No errors"})
	} else if len(old) > 0 {
		p.Blocks = append(p.Blocks, page.Block{ID: "old", Kind: "rows", Title: "Seen Before", Rows: old})
	}
	if len(ignored) > 0 {
		p.Blocks = append(p.Blocks, page.Block{ID: "more", Kind: "rows", Rows: []page.Row{{
			ID: "ignored", Title: "Ignored", Value: page.Count(len(ignored)), Opens: page.Opens("page", "ignored"),
		}}})
	}
	return p
}

// ignored is the way back to what somebody ignored; nil where nobody did.
func (s *State) ignored() *page.Page {
	var rows []page.Row
	for _, g := range s.shown() {
		if g.Ignored {
			row := page.Row{ID: g.ID, Title: title(g, 120), Note: s.name(g), Value: page.Moment(g.Last)}
			if g.Paged {
				row.Opens = page.Opens("page", pageOf(g))
			}
			rows = append(rows, row)
		}
	}
	if rows == nil {
		return nil
	}
	return &page.Page{Title: "Ignored", Blocks: []page.Block{{ID: "ignored", Kind: "rows", Rows: rows}}}
}

// chart is a day of errors of the four services with the most. Before the first line that was read it
// has gaps: nothing was measured there.
func (s *State) chart(now time.Time) (page.Block, bool) {
	from := slotOf(now) - slots + 1
	type line struct {
		name   string
		total  int
		values [slots]int
	}
	lines := map[string]*line{}
	for _, g := range s.Groups {
		if sv := s.Services[g.Service]; g.Ignored || sv == nil || sv.Gone {
			continue
		}
		for _, b := range g.Recent {
			if b.Slot < from || b.Slot >= from+slots {
				continue
			}
			l := lines[g.Service]
			if l == nil {
				l = &line{name: s.name(g)}
				lines[g.Service] = l
			}
			l.values[b.Slot-from] += b.N
			l.total += b.N
		}
	}
	list := mapValues(lines)
	slices.SortFunc(list, func(a, b *line) int { return cmp.Or(cmp.Compare(b.total, a.total), cmp.Compare(a.name, b.name)) })
	start := time.Unix(from*int64(slot/time.Second), 0).UTC()
	c := page.Block{ID: "chart", Kind: "chart", Title: "Last 24 Hours", Unit: "count", From: &start, Step: int(slot / time.Second)}
	names := map[string]bool{}
	for _, l := range list[:min(len(list), 4)] {
		name := page.Plain(l.name, 40)
		for i := 2; names[name]; i++ {
			name = fmt.Sprintf("%s %d", page.Plain(l.name, 36), i)
		}
		names[name] = true
		values := make([]*float64, slots)
		for i, n := range l.values {
			if from+int64(i) >= slotOf(s.Since) {
				v := float64(n)
				values[i] = &v
			}
		}
		c.Series = append(c.Series, page.Series{Name: name, Values: values})
	}
	return c, len(list) > 0
}

// page is that of one error.
func (s *State) page(g *Group, now time.Time) *page.Page {
	p := &page.Page{Title: title(g, 200), State: &page.State{Is: "off", Text: headed(g.Total)}}
	switch {
	case g.Ignored:
		p.State.Text, p.State.Note = "Ignored", times(g.Total)
		p.Main, p.Actions = back, map[string]page.Action{back: {Label: "Show Again"}}
	case g.Resolved != nil:
		p.State.Text, p.State.Note = "Resolved", times(g.Total)
		p.Main, p.Actions = back, map[string]page.Action{back: {Label: "Reopen"}}
	default:
		p.Main, p.Menu = resolve, []string{ignore}
		p.Actions = map[string]page.Action{resolve: {Label: "Resolve"}, ignore: {Label: "Ignore"}}
		if s.fresh(g) {
			p.State.Is, p.State.Text = "broken", headed(g.Count)
		} else if now.Sub(g.Last) < time.Hour {
			p.State.Is = "waiting"
		}
		if g.Back {
			p.State.Note = "came back"
		}
	}
	sv := s.Services[g.Service]
	facts := []page.Row{{ID: "service", Title: "Service", Value: page.Service(sv.ID), Opens: page.Opens("service", sv.ID)}}
	facts[0].Note = s.place(sv)
	if b := g.Began; !b.At.IsZero() && !g.Learned {
		label := "Began With"
		if g.Back {
			label = "Came Back With"
		}
		facts = append(facts, page.Row{ID: "deploy", Title: label, Value: b.Message, Opens: page.Opens("deployment", b.Deployment)})
	} else if !g.First.IsZero() {
		facts = append(facts, page.Row{ID: "first", Title: "First Seen", Value: page.Moment(g.First)})
	}
	facts = append(facts, page.Row{ID: "last", Title: "Last Seen", Value: page.Moment(g.Last)})
	p.Blocks = []page.Block{{ID: "facts", Kind: "rows", Rows: facts}}
	for _, l := range []struct {
		id, title string
		lines     []string
	}{{"trace", "Trace", g.Trace}, {"before", "Just Before", g.Before}} {
		if len(l.lines) > 0 {
			lines := make([]string, len(l.lines))
			for i := range l.lines {
				lines[i] = page.Line(l.lines[i], 400)
			}
			p.Blocks = append(p.Blocks, page.Block{ID: l.id, Kind: "log", Title: l.title, Lines: lines})
		}
	}
	return p
}

// Need is a line in "What needs you".
type Need struct {
	Rank    string `json:"rank"`
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Page    string `json:"page"`
	Project string `json:"project"`
}

// needs are the lines wanted now: one for each service and the deployment its errors began with, until
// they are resolved or a later deployment was quiet for an hour. There is room for three; one that is
// there keeps its place.
func (s *State) needs(now time.Time) map[string]Need {
	type key struct{ service, deployment string }
	all := map[key][]*Group{}
	for _, g := range s.Groups {
		sv := s.Services[g.Service]
		if !g.open() || g.Learned || g.Began.At.IsZero() || g.Settled || sv == nil || sv.Gone {
			continue
		}
		if live := sv.live(); live != nil && live.CreatedAt.After(g.Began.At) {
			quiet := *live.ActiveAt
			if g.Last.After(quiet) {
				quiet = g.Last
			}
			if now.Sub(quiet) >= time.Hour {
				g.Settled = true
				continue
			}
		}
		k := key{g.Service, g.Began.Deployment}
		all[k] = append(all[k], g)
	}
	type line struct {
		id string
		at time.Time
		Need
	}
	there := map[string]bool{}
	for _, t := range s.Needs {
		there[t.About] = true
	}
	var lines []line
	for k, groups := range all {
		slices.SortFunc(groups, func(a, b *Group) int { return cmp.Or(a.First.Compare(b.First), cmp.Compare(a.ID, b.ID)) })
		g := groups[0]
		backs := 0
		for _, g := range groups {
			backs += btoi(g.Back)
		}
		what := plural(len(groups), "new error", "new errors")
		if backs == len(groups) {
			what = plural(backs, "error came back", "errors came back")
		}
		if !s.fresh(g) { // deployed since, and it went on
			what = strings.Replace(what, "new ", "", 1)
		}
		// The count first: what does not fit is cut at the end.
		n := Need{Rank: "waiting", Title: page.Plain(what+" in "+s.name(g), 80), Detail: title(g, 160), Page: "home", Project: s.Services[k.service].Project}
		if len(groups) == 1 && g.Paged {
			n.Page = pageOf(g)
		}
		lines = append(lines, line{key8(k.service, k.deployment), g.Began.At, n})
	}
	slices.SortFunc(lines, func(a, b line) int {
		return cmp.Or(cmp.Compare(btoi(there[b.id]), btoi(there[a.id])), b.at.Compare(a.at), cmp.Compare(a.id, b.id))
	})
	out := map[string]Need{}
	for _, l := range lines[:min(len(lines), 3)] {
		out[l.id] = l.Need
	}
	return out
}

// name is a service as people tell it from others: "api", "api in staging".
func (s *State) name(g *Group) string {
	sv := s.Services[g.Service]
	if place := s.place(sv); place != "" {
		return page.Plain(sv.Name, 40) + " " + place
	}
	return page.Plain(sv.Name, 80)
}

// place says where a service is, as far as its name does not: "in staging", and with its project where
// another one has a service of that name too, "in Shop" or "in staging of Shop".
func (s *State) place(sv *Service) string {
	project := ""
	for _, x := range s.Services {
		if !x.Gone && x.Project != sv.Project && strings.EqualFold(x.Name, sv.Name) {
			project = page.Plain(sv.ProjectName, 30)
		}
	}
	in := page.Plain(sv.In, 30)
	switch {
	case in != "" && project != "":
		return "in " + in + " of " + project
	case in+project != "":
		return "in " + in + project
	}
	return ""
}

// title is an error as programs write it: "KeyError: 'total'".
func title(g *Group, n int) string {
	if g.Kind != "" && g.Message != "" {
		return page.Plain(g.Kind+": "+g.Message, n)
	}
	return cmp.Or(page.Plain(g.Message, n), page.Plain(g.Kind, n), "An error without words")
}

func say(d *Deployment) string {
	by := page.Plain(d.By, 20)
	if by != "" {
		by = ", by " + by
	}
	return cmp.Or(page.Plain(d.Message, 80-len([]rune(by))), "A deployment") + by
}

func times(n int) string {
	if n == 1 {
		return "once"
	}
	return count(n) + " times"
}

func headed(n int) string {
	if n == 1 {
		return "Once"
	}
	return times(n)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return count(n) + " " + many
}

func count(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
