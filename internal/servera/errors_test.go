package servera_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/servera-build/extension-errors/internal/app"
	"github.com/servera-build/extension-errors/internal/extui"
)

const trace = "TypeError: Cannot read properties of undefined (reading 'total')\n    at priceOf (/app/src/checkout.ts:48:21)\n    at POST /checkout (/app/src/routes.ts:112:9)"

// run starts Errors and returns how to stop it.
func run(t *testing.T, f *Fake, file string) func() {
	t.Helper()
	a, err := app.New(client(f), file, f.Now)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = a.Run(ctx); close(done) }()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

// learned is Errors in a shop with two services after its first hour, with one old error.
func learned(t *testing.T) (*Fake, string, func()) {
	f := newFake(t)
	f.AddService(1, "api")
	f.AddService(2, "worker")
	f.Deploy(1, 101, "First", "Grace")
	f.Deploy(2, 201, "First", "Grace")
	f.Log(2, 201, "error", "connect ECONNREFUSED redis:6379")
	file := filepath.Join(t.TempDir(), "errors.json")
	stop := run(t, f, file)
	f.Shows("home", "(warning, busy) | Learning your errors | in an hour it can tell which are new", "## rows | So Far", "connect ECONNREFUSED redis:6379")
	f.Skip(41 * time.Minute)
	f.Shows("home", "in 20 minutes it can tell which are new")
	f.Skip(20 * time.Minute)
	f.Shows("home", "(success) | No new errors | since the last deploy")
	return f, file, stop
}

func (f *Fake) errorPage(title string) (page string) {
	f.t.Helper()
	f.Until("a page about "+title, func() bool {
		for id, p := range f.Pages {
			if p.Title == title {
				page = id
				return true
			}
		}
		return false
	})
	return page
}

const title = "TypeError: Cannot read properties of undefined (reading 'total')"

func TestNewSinceTheDeploy(t *testing.T) {
	f, _, _ := learned(t)
	f.Deploy(1, 102, "Add gift cards to checkout\n\nAnd more", "Ada")
	f.Log(1, 102, "info", "POST /checkout user signed in, 2 items", "info", "cart 8813 not found", "error", trace)
	f.Log(2, 201, "error", "connect ECONNREFUSED redis:6379")
	home := f.Shows("home", "(danger) | 1 new error | since the last deploy", title+" | ~ api, once", "## chart | Last 24 Hours", "api | 288 values", "worker, 2 times in 24 hours")
	if strings.Index(home, title) > strings.Index(home, "Seen Before") {
		t.Errorf("it is not under New:\n%s", home)
	}
	page := f.errorPage(title)
	f.Shows("home", "-> page "+page)
	said := f.Shows(page, "[[Resolve]] | [Ignore]", "Service | = api | -> service", "Began With | = Add gift cards to checkout, by Ada | -> deployment",
		"> TypeError: ", ">     at priceOf (/app/src/checkout.ts:48:21)", "Just Before", "> 0 s  cart 8813 not found")
	if strings.Count(said, "TypeError") != 2 { // in the title and in the trace
		t.Errorf("the error stands before itself:\n%s", said)
	}
	t.Logf("\n%s\n%s", home, said)
	f.Until("a line in What Needs You", func() bool {
		for _, n := range f.Needs {
			return n["title"] == "1 new error in api" && n["detail"] == title && n["page"] == page && n["rank"] == "waiting"
		}
		return false
	})

	// The next deployment has it too, on another line: that is not a new error.
	f.Deploy(1, 103, "Blue buttons", "Ada")
	f.Log(1, 103, "error", strings.Replace(trace, "48:21", "61:3", 1))
	f.Shows("home", "No new errors", title+" | ~ api, 2 times in 24 hours")
	f.Until("the line says it goes on", func() bool {
		for _, n := range f.Needs {
			return n["title"] == "1 error in api"
		}
		return false
	})
	f.Skip(61 * time.Minute)
	f.Until("an hour of quiet takes the line away", func() bool { return len(f.Needs) == 0 })
}

// Servera is put back from a backup of before.
func TestServeraBeginsAnew(t *testing.T) {
	f, _, _ := learned(t)
	f.Deploy(1, 102, "Add gift cards to checkout", "Ada")
	f.Log(1, 102, "error", trace)
	page := f.errorPage(title)
	f.Until("a line in What Needs You", func() bool { return len(f.Needs) == 1 })
	f.mu.Lock()
	f.Pages, f.Needs = map[string]*extui.Page{}, map[string]map[string]any{"3": {"title": "Of long ago"}}
	f.mu.Unlock()
	f.Tell("services", func() { f.topics["variables"], f.topics["settings"] = true, true })
	f.Shows("home", title)
	f.Shows(page, "[[Resolve]]")
	f.Until("the line is there again, and the old one is not", func() bool { return len(f.Needs) == 1 && f.Needs["3"] == nil })
}

func TestTheFirstHourAndWhatWasThere(t *testing.T) {
	f := newFake(t)
	f.AddService(1, "api")
	f.Deploy(1, 101, "First", "Grace")
	file := filepath.Join(t.TempDir(), "errors.json")
	run(t, f, file)
	f.Shows("home", "Learning")
	f.Log(1, 101, "error", trace)
	page := f.errorPage(title)
	f.Shows("home", "## rows | So Far", title)
	f.Shows(page, "First Seen")
	f.Skip(2 * time.Hour)
	f.Deploy(1, 102, "Next", "Ada")
	f.Log(1, 102, "error", trace)
	f.Shows(page, "2 times")
	if home := f.Shows("home", "No new errors", "2 times in 24 hours"); strings.Contains(home, "| New") {
		t.Errorf("an old error is called new:\n%s", home)
	}
	if len(f.Needs) > 0 {
		t.Errorf("%v", f.Needs)
	}

	// A service that comes later with a history is learned too, one that was made today is not.
	f.AddService(3, "old")
	f.mu.Lock()
	f.Deploys = append(f.Deploys, obj{"id": id(301), "service": id(3), "environment": id(800), "status": "active", "message": "Long ago", "by": "Ada",
		"createdAt": f.now().Add(-1000 * time.Hour), "activeAt": f.now().Add(-1000 * time.Hour)})
	f.Services[1]["deployment"] = f.Deploys[len(f.Deploys)-1]
	f.mu.Unlock()
	f.Tell("services", func() {})
	f.AddService(4, "young")
	f.Deploy(4, 401, "First", "Ada")
	time.Sleep(50 * time.Millisecond)
	f.Log(3, 301, "error", "Error: from the old one")
	f.Log(4, 401, "error", "Error: from the young one")
	home := f.Shows("home", "1 new error", "from the old one", "from the young one")
	if strings.Index(home, "from the old one") < strings.Index(home, "Seen Before") {
		t.Errorf("the old service's error is called new:\n%s", home)
	}
}

func TestResolveAndComeBack(t *testing.T) {
	f, file, stop := learned(t)
	f.Deploy(1, 102, "Add gift cards", "Ada")
	f.Log(1, 102, "error", trace)
	page := f.errorPage(title)
	f.Until("a line", func() bool { return len(f.Needs) == 1 })
	if r := f.Press(page, "resolve", "", "", nil); r["result"] != "done" || r["open"] != "home" {
		t.Fatalf("%v", r)
	}
	if home := f.Outline("home"); strings.Contains(home, title) || !strings.Contains(home, "No new errors") {
		t.Errorf("home was not sent along:\n%s", home)
	}
	f.Until("the line goes", func() bool { return len(f.Needs) == 0 })

	// The deployment that has the error goes on having it: nobody is told again.
	f.Log(1, 102, "error", trace)
	f.Shows(page, "Resolved | 2 times", "[[Reopen]]")
	if strings.Contains(f.Outline("home"), title) {
		t.Error("it is back without a deployment")
	}
	stop()
	run(t, f, file) // it is kept

	f.Deploy(1, 103, "Fix it", "Ada")
	f.Log(1, 103, "error", trace)
	f.Shows("home", "(danger) | 1 came back", title+" | ~ api, once, came back")
	f.Shows(page, "came back", "Came Back With | = Fix it, by Ada")
	f.Until("a line again", func() bool {
		for _, n := range f.Needs {
			return n["title"] == "1 error came back in api"
		}
		return false
	})

	f.Press(page, "ignore", "", "", nil)
	f.Shows("home", "No new errors", "Ignored | = 1 | -> page ignored")
	f.Shows("ignored", title)
	f.Deploy(1, 104, "Again", "Ada")
	f.Log(1, 104, "error", trace)
	f.Shows(page, "Ignored | 4 times")
	f.Press(page, "back", "", "", nil)
	f.Shows("home", title+" | ~ api, ")
	f.Until("nothing is ignored", func() bool { return f.Pages["ignored"] == nil })
}

func TestManyErrors(t *testing.T) {
	f, _, _ := learned(t)
	f.Deploy(1, 102, "Break everything", "Ada")
	words := strings.Fields("ant bee cat dog elk fox gnu hen ibis jay kite lark")
	for _, a := range words {
		for _, b := range words {
			f.Log(1, 102, "error", "Error: no "+a+" for the "+b+strings.Repeat(" ş\u202e<>&", 60)+"\n    at x (/app/a.js:1:1)")
		}
	}
	// 144 and the old one: 98 have a page. The fake fails when there are over 100, or too many calls.
	f.Until("as many pages as may be", func() bool { return len(f.Pages) == 99 })
	f.Shows("home", "144 new errors")
	f.Until("all of them can be opened", func() bool { return strings.Count(f.outline("home"), "-> page") == 98 })
	if len(f.Needs) != 1 {
		t.Errorf("%d lines for one deployment", len(f.Needs))
	}
}

func TestThreeLines(t *testing.T) {
	f, _, _ := learned(t)
	for i := 10; i < 16; i++ {
		f.AddService(i, fmt.Sprint("service ", i))
		f.Deploy(i, 100*i, "First", "Ada")
		f.Log(i, 100*i, "error", "Error: boom")
	}
	f.Shows("home", "6 new errors")
	f.Until("three of them are said", func() bool { return len(f.Needs) == 3 })
}

func TestStopsAndTrouble(t *testing.T) {
	f, file, stop := learned(t)
	stop()
	f.Deploy(1, 102, "While it was away", "Ada")
	f.Log(1, 102, "error", trace)
	f.mu.Lock()
	f.Trouble = 12
	f.mu.Unlock()
	run(t, f, file)
	f.Shows("home", "1 new error", title)

	f.Tell("settings", func() { f.Leaving = true })
	f.Until("it takes its lines back and leaves", func() bool { return f.Left && len(f.Needs) == 0 })
}

func TestNoProjects(t *testing.T) {
	f := newFake(t)
	f.Projects = []obj{}
	run(t, f, filepath.Join(t.TempDir(), "errors.json"))
	f.Shows("home", "(neutral) | No projects chosen")
}

func TestJSONLines(t *testing.T) {
	f, _, _ := learned(t)
	f.Deploy(1, 102, "Next", "Ada")
	line := func(text string, fields any) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.Lines = append(f.Lines, obj{"at": f.now(), "service": id(1), "environment": id(800), "deployment": id(102), "replica": "r1", "stream": "stdout",
			"level": "error", "text": text, "fields": fields})
	}
	line("request failed", obj{"err": obj{"type": "TypeError", "message": "no total", "stack": "TypeError: no total\n    at priceOf (/app/a.ts:4:2)"}, "pid": 1})
	// Servera gives no fields where a secret could be put together from them.
	line(`{"level":50,"msg":"charge failed","err":{"message":"${STRIPE_KEY} is wrong"}}`, nil)
	f.Shows("home", "no total", "charge failed: ${STRIPE_KEY} is wrong", "2 new errors")
	f.Shows(f.errorPage("TypeError: no total"), ">     at priceOf (/app/a.ts:4:2)")
}

// Two projects with a service of the same name: each is said with its project, and no other service is.
func TestTheSameNameInTwoProjects(t *testing.T) {
	f, _, _ := learned(t)
	f.Tell("settings", func() { f.Projects = append(f.Projects, obj{"id": id(901), "name": "Blog"}) })
	f.AddService(3, "web")
	f.Deploy(3, 301, "First", "Ada")
	f.Log(3, 301, "error", "KeyError: 'shipping_address_2'")
	f.Shows("home", "KeyError: 'shipping_address_2' | ~ web, once")
	f.AddServiceTo(1, 4, "web")
	f.Deploy(4, 401, "First", "Ada")
	f.Log(4, 401, "error", "ValueError: no title")
	f.Shows("home", "KeyError: 'shipping_address_2' | ~ web in Shop, once", "ValueError: no title | ~ web in Blog, once",
		"redis:6379 | ~ worker, ", "web in Shop | 288 values", "web in Blog | 288 values")
	f.Shows(f.errorPage("ValueError: no title"), "Service | ~ in Blog | = web")
	f.Until("a line for each", func() bool {
		said := map[any]any{}
		for _, n := range f.Needs {
			said[n["title"]] = n["detail"]
		}
		return said["1 new error in web in Shop"] == "KeyError: 'shipping_address_2'" && said["1 new error in web in Blog"] == "ValueError: no title"
	})
	// Alone again, it needs no project.
	f.Tell("services", func() { f.Services = f.Services[:3] })
	f.Shows("home", "KeyError: 'shipping_address_2' | ~ web, once")
}

// However long a name is, how many errors there are stands before it and is not cut.
func TestALongName(t *testing.T) {
	f, _, _ := learned(t)
	f.Tell("services", func() { f.Services[0]["name"] = strings.Repeat("checkout-and-", 7) + "billing" })
	f.Deploy(1, 102, "Next", "Ada")
	f.Log(1, 102, "error", "Error: boom", "error", "Error: bang")
	f.Until("the count and the word", func() bool {
		for _, n := range f.Needs {
			return strings.HasPrefix(n["title"].(string), "2 new errors in checkout-and-checkout-and-")
		}
		return false
	})
}

// What was logged before is read to its end before anything is called new, also where Servera finds only
// lines of other projects for a while.
func TestItReadsOnWhileThereIsMore(t *testing.T) {
	f := newFake(t)
	f.AddService(1, "api")
	f.Deploy(1, 101, "First", "Grace")
	f.Log(1, 101, "error", trace)
	f.Elsewhere = 200
	run(t, f, filepath.Join(t.TempDir(), "errors.json"))
	f.Shows("home", "Learning your errors")
	f.Skip(61 * time.Minute)
	f.Shows("home", "soon it can tell which are new")
	f.Until("it has read the lines", func() bool { return f.asked > 0 })
	f.Shows("home", "No new errors", title)
}
