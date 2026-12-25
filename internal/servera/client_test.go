package servera_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/servera-build/extension-errors/internal/page"
	"github.com/servera-build/extension-errors/internal/servera"
)

func client(f *Fake) *servera.Client {
	c := servera.New(f.server.URL+"/", token)
	c.Pause = time.Second / faster
	return c
}

func TestCallTriesAgain(t *testing.T) {
	f := newFake(t)
	f.Trouble = 3
	if err := client(f).Call(t.Context(), "GET", "/services", nil, nil); err != nil {
		t.Errorf("three failures were too many: %v", err)
	}
	f.Trouble = 100
	if err := client(f).Call(t.Context(), "GET", "/services", nil, nil); err == nil || f.Trouble != 95 {
		t.Errorf("it gave up after %d tries with %v", 100-f.Trouble, err)
	}
}

func TestCallWaitsWhenAskedTo(t *testing.T) {
	for _, status := range []int{429, 503} { // asked too often, and Servera starts anew
		calls := 0
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls++; calls == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(status)
				return
			}
			w.WriteHeader(204)
		}))
		c, began := servera.New(s.URL, token), time.Now()
		c.Pause = time.Millisecond
		if err := c.Call(t.Context(), "DELETE", "/pages/x", nil, nil); err != nil || time.Since(began) < time.Second || calls != 2 {
			t.Errorf("%d: %v after %v and %d calls", status, err, time.Since(began), calls)
		}
		s.Close()
	}
}

// Some limits are for an hour. Whoever called does something else meanwhile, and is told how long.
func TestCallDoesNotWaitForAnHour(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "3000")
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`{"error":{"code":"limit","message":"At most 20 changes of a variable an hour"}}`))
	}))
	defer s.Close()
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	err := servera.New(s.URL, token).Call(ctx, "PUT", "/variables/a/b/C", nil, nil)
	if ctx.Err() != nil || servera.Code(err) != "limit" || servera.After(err) != 50*time.Minute || calls != 1 {
		t.Errorf("%v, again after %v, after %d calls", err, servera.After(err), calls)
	}
}

func TestCallGivesUpAtOnce(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(422)
		_, _ = w.Write([]byte(`{"error":{"code":"invalid","message":"at most 100","path":"blocks[0].rows"}}`))
	}))
	defer s.Close()
	err := servera.New(s.URL, token).Call(t.Context(), "PUT", "/pages/x", page.Page{}, nil)
	if servera.Code(err) != "invalid" || !strings.HasPrefix(err.Error(), "blocks[0].rows: at most 100") || calls != 1 {
		t.Errorf("%v after %d calls", err, calls)
	}
}

func TestRun(t *testing.T) {
	f := newFake(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	looked := make(chan []string, 10)
	fails := 1
	done := make(chan error, 1)
	go func() {
		c := client(f)
		done <- c.Run(ctx, servera.Extension{
			Changed: func(ctx context.Context, topics []string) error {
				looked <- topics
				if fails--; fails == 0 {
					return context.DeadlineExceeded
				}
				return c.Call(ctx, "PUT", "/pages/home", &page.Page{Main: "go", Blocks: []page.Block{}, Actions: map[string]page.Action{"go": {Label: "Go"}}}, nil)
			},
			Press: func(ctx context.Context, p servera.Press) servera.Result {
				return servera.Result{Result: "done", Say: p.Action + " by " + p.By.Name}
			},
			Leave: func(ctx context.Context) error { return nil },
		})
	}()
	for range 2 { // the first look fails, and everything is asked for again
		if topics := <-looked; len(topics) != 3 {
			t.Errorf("not every topic: %v", topics)
		}
	}
	f.Until("a page", func() bool { return f.Pages["home"] != nil })
	if r := f.Press("home", "go", "", "", nil); r["say"] != "go by Ada" {
		t.Errorf("%v", r)
	}
	f.Tell("services", func() {})
	if topics := <-looked; len(topics) != 1 || topics[0] != "services" {
		t.Errorf("%v", topics)
	}
	f.Tell("settings", func() { f.Leaving = true })
	f.Until("it left", func() bool { return f.Left })
	stop()
	if err := <-done; err != context.Canceled {
		t.Error(err)
	}
}

func TestRunDoesNotSpin(t *testing.T) {
	var calls atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"cursor":"c1","changed":[]}`))
	}))
	defer s.Close()
	c := servera.New(s.URL, token)
	c.Pause = 50 * time.Millisecond
	ctx, stop := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer stop()
	_ = c.Run(ctx, servera.Extension{Changed: func(context.Context, []string) error { return nil }})
	if n := calls.Load(); n < 2 || n > 11 {
		t.Errorf("%d calls in half a second", n)
	}
}
