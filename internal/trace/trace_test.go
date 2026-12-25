package trace

import (
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

// read runs a log through a reader. A line that begins with ! has the level error.
func read(log string) []*Error {
	var r Reader
	var out []*Error
	for i, l := range strings.Split(strings.Trim(log, "\n"), "\n") {
		level := "info"
		if strings.HasPrefix(l, "!") {
			level, l = "error", l[1:]
		}
		if e := r.Read(noon.Add(time.Duration(i)*time.Millisecond), level, l); e != nil {
			out = append(out, e)
		}
	}
	if e := r.End(); e != nil {
		out = append(out, e)
	}
	return out
}

func TestTraces(t *testing.T) {
	for _, c := range []struct {
		name, log            string
		kind, message, frame string
		lines                int
	}{
		{"javascript", `
listening on 3000
!TypeError: Cannot read properties of undefined (reading 'total')
    at Object.get (/app/node_modules/lib/index.js:3:1)
    at priceOf (/app/src/checkout.ts:48:21)
    at async POST /checkout (/app/src/routes.ts:112:9)
GET /health 200`, "TypeError", "Cannot read properties of undefined (reading 'total')", "priceOf /app/src/checkout.ts", 4},
		{"javascript, uncaught", `
/app/server.js:12
    throw new Error('no card');
    ^

!Error: no card
    at pay (/app/server.js:12:11)
    at node:internal/main/run_main_module:36:49 {
  code: 'E_CARD',
  [cause]: undefined
}

Node.js v22.1.0`, "Error", "no card", "pay /app/server.js", 6},
		{"javascript, a logger before it", `
![2026-12-25T12:00:00.123Z] ERROR: checkout failed
!TypeError: x is not a function
    at /app/dist/a.js:4:5`, "TypeError", "x is not a function", "/app/dist/a.js", 3},
		{"javascript, a bundle", `
!Error: boom
    at r (/app/.next/server/chunks/8234.js:1:2345)`, "Error", "boom", "/app/.next/server/chunks/#.js", 2},
		{"javascript, the first line is no error", `
Something happened
    at pay (/app/server.js:12:11)`, "", "Something happened", "pay /app/server.js", 2},
		{"python", `
!ERROR:root:order 12 failed
!Traceback (most recent call last):
  File "/app/shop/views.py", line 12, in pay
    charge(card)
  File "/usr/local/lib/python3.13/site-packages/stripe/api.py", line 90, in charge
    raise CardError(m)
!stripe.error.CardError: Your card was declined.
INFO next`, "CardError", "Your card was declined.", "pay /app/shop/views.py", 7},
		{"python, one after another", `
!Traceback (most recent call last):
  File "/app/a.py", line 1, in a
    x["k"]
KeyError: 'k'

During handling of the above exception, another exception occurred:

!Traceback (most recent call last):
  File "/app/b.py", line 9, in b
    a()
app.models.User.DoesNotExist: User matching query does not exist.`, "DoesNotExist", "User matching query does not exist.", "b /app/b.py", 11},
		{"go", `
!panic: runtime error: index out of range [5] with length 3

goroutine 1 [running]:
main.(*Shop).Pay(0xc000012345, {0x1, 0x2})
	/src/shop/pay.go:33 +0x1d
main.main()
	/src/main.go:9 +0x25
exit status 2
starting again`, "panic", "runtime error: index out of range [5] with length 3", "main.(*Shop).Pay /src/shop/pay.go", 8},
		{"go, in a request", `
!2026/12/25 12:00:00 http: panic serving 10.0.0.1:4312: assignment to entry in nil map
goroutine 34 [running]:
net/http.(*conn).serve.func1()
	/usr/local/go/src/net/http/server.go:1903 +0xbe
panic({0x104, 0x105})
	/usr/local/go/src/runtime/panic.go:770 +0x132
example.com/shop/cart.Add(...)
	/src/cart/cart.go:12
created by net/http.(*Server).Serve in goroutine 1
	/usr/local/go/src/net/http/server.go:3285 +0x4b4`, "panic", "assignment to entry in nil map", "example.com/shop/cart.Add /src/cart/cart.go", 10},
		{"php", `
!PHP Fatal error:  Uncaught TypeError: pay(): Argument #1 must be of type int, null given, called in /app/public/index.php on line 8 and defined in /app/src/pay.php:3
Stack trace:
#0 /app/public/index.php(8): pay(NULL)
#1 {main}
  thrown in /app/src/pay.php on line 3`, "TypeError", "pay(): Argument #1 must be of type int, null given, called in /app/public/index.php on line 8 and defined", "/app/public/index.php", 5},
		{"php, laravel", `
![2026-12-25 12:00:00] production.ERROR: No card {"exception":"[object] (App\\Exceptions\\CardException(code: 0): No card at /app/app/Pay.php:12)
[stacktrace]
#0 /app/vendor/laravel/framework/src/Router.php(4): App->run()
#1 /app/app/Http/Pay.php(9): x()
"}`, "CardException", "No card", "/app/app/Pay.php", 5},
		{"java", `
!2026-12-25 12:00:00,123 ERROR [main] com.shop.Checkout - failed
!java.lang.IllegalStateException: no card
	at org.springframework.web.Servlet.run(Servlet.java:88)
	at com.shop.Checkout.pay(Checkout.java:42)
!Caused by: java.io.IOException: closed
	at java.base/java.net.Socket.read(Socket.java:9)
	... 12 more`, "IllegalStateException", "no card", "com.shop.Checkout.pay", 7},
		{"kotlin", `
!Exception in thread "main" java.lang.IllegalArgumentException: Failed requirement.
	at shop.MainKt.main(Main.kt:4)`, "IllegalArgumentException", "Failed requirement.", "shop.MainKt.main", 2},
		{"ruby", `
!/app/lib/pay.rb:12:in 'Shop#pay': no card (ArgumentError)
	from /usr/local/bundle/gems/rack-3/lib/rack.rb:4:in 'call'
	from /app/config.ru:3:in '<main>'`, "ArgumentError", "no card", "Shop#pay /app/lib/pay.rb", 3},
		{"ruby, rails", "\n!NoMethodError (undefined method `total' for nil):\n\napp/controllers/pay_controller.rb:12:in `create'\nStarted GET", "NoMethodError", "undefined method `total' for nil", "create app/controllers/pay_controller.rb", 3},
		{".net", `
!Unhandled exception. System.NullReferenceException: Object reference not set to an instance of an object.
   at System.Linq.Enumerable.First[T](IEnumerable source)
   at Shop.Checkout.Pay(Card card) in /src/Checkout.cs:line 12
   --- End of stack trace from previous location ---`, "NullReferenceException", "Object reference not set to an instance of an object.", "Shop.Checkout.Pay /src/Checkout.cs", 4},
		{".net, its logger", `
!fail: Microsoft.AspNetCore.Server.Kestrel[13]
      Connection id "0HN", Request id "0HN:1": An unhandled exception was thrown.
      System.InvalidOperationException: no card
         at Shop.Checkout.Pay(Card card) in /src/Checkout.cs:line 12
info: Shop[0]`, "InvalidOperationException", "no card", "Shop.Checkout.Pay /src/Checkout.cs", 4},
		{"a line", "\n!2026-12-25 12:00:00 [error] connect ECONNREFUSED redis:6379\nGET / 200", "", "connect ECONNREFUSED redis:6379", "", 1},
		{"logfmt", `
!time=2026-12-25T12:00:00Z level=ERROR msg="query failed" err="timeout after 5s"`, "", "query failed: timeout after 5s", "", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := read(c.log)
			if len(got) != 1 {
				for _, e := range got {
					t.Logf("%q %q\n%s", e.Kind, e.Message, strings.Join(e.Lines, "\n"))
				}
				t.Fatalf("%d errors", len(got))
			}
			if e := got[0]; e.Kind != c.kind || e.Message != c.message || e.Frame != c.frame || len(e.Lines) != c.lines {
				t.Errorf("kind    %q\nmessage %q\nframe   %q\n%d lines:\n%s", e.Kind, e.Message, e.Frame, len(e.Lines), strings.Join(e.Lines, "\n"))
			}
		})
	}
}

func TestSeparate(t *testing.T) {
	for name, c := range map[string]struct {
		log  string
		want int
	}{
		"two lines":           {"!ERROR a\n!ERROR b", 2},
		"two traces":          {"!TypeError: a\n    at a (/a.js:1:1)\n!TypeError: b\n    at b (/b.js:1:1)", 2},
		"two python traces":   {"!Traceback (most recent call last):\n  File \"/a.py\", line 1, in a\n!ValueError: a\n!Traceback (most recent call last):\n  File \"/b.py\", line 1, in b\n!ValueError: b", 2},
		"no error":            {"  indented\n\tat rest\nWarning: old\n    at x (/a.js:1:1)", 0},
		"typed one by one":    {"!TypeError: a\n!RangeError: b", 2},
		"an ordinary line in": {"!Error: a\nPOST /pay 500\n!Error: b", 2},
	} {
		if got := read(c.log); len(got) != c.want {
			t.Errorf("%s: %d errors, not %d", name, len(got), c.want)
		}
	}

	var r Reader
	r.Read(noon, "error", "Error: a")
	if e := r.Read(noon.Add(3*time.Second), "info", "    indented"); e == nil {
		t.Error("what comes 3 s later is taken for a part of it")
	}
}

func TestSame(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"No such customer: cus_9f2", "No such customer: cus_NffrFeUfNV2Hib", true},
		{"connect ECONNREFUSED 10.0.0.4:6379", "connect ECONNREFUSED 10.0.12.99:6379", true},
		{"connect ECONNREFUSED ::1:6379", "connect ECONNREFUSED ::1:6380", true},
		{`invalid input syntax for type uuid: "abc"`, `invalid input syntax for type uuid: "x \" y"`, true},
		{"row 0198c1d2-7a10-7c3e-9b1f-2f6f0f3f1a01 is locked", "row 3f2504e0-4f89-11d3-9a0c-0305e82c3301 is locked", true},
		{"timeout at 2026-12-25T12:00:00.123Z", "timeout at 2026-01-02T01:59:59Z", true},
		{"mail to ada@example.com failed", "mail to grace.h@mail.example.org failed", true},
		{"GET https://a.example/x?y=z failed", "GET https://b.example/q failed", true},
		{"at 0xc000012 of 12", "at 0xdeadbeef1 of 9", true},
		{"can't pay", "can't ship", false},
		{"user not found", "order not found", false},
	} {
		a, b := (&Error{Message: c.a}).Same(), (&Error{Message: c.b}).Same()
		if (a == b) != c.same {
			t.Errorf("%q and %q: %q, %q", c.a, c.b, a, b)
		}
	}
}

func TestSameAfterDeploy(t *testing.T) {
	one := read("!Error: x\n    at pay (/app/dist/index-Bx9aQ2kL.js:48:21)")[0]
	two := read("!Error: x\n    at pay (/app/dist/index-Zk29slQw.js:51:3)")[0]
	if one.Frame != two.Frame {
		t.Errorf("%q and %q", one.Frame, two.Frame)
	}
}

func TestBounds(t *testing.T) {
	log := "!Traceback (most recent call last):\n" + strings.Repeat("  File \"/app/a.py\", line 3, in deep\n    deep("+strings.Repeat("x", 1000)+")\n", 5000) + "!RecursionError: too deep"
	got := read(log)
	if len(got) != 1 || got[0].Kind != "RecursionError" || len(got[0].Lines) != maxLines {
		t.Fatalf("%d errors, %q with %d lines", len(got), got[0].Kind, len(got[0].Lines))
	}
	for _, l := range got[0].Lines {
		if len(l) > maxLine+3 {
			t.Fatalf("a line of %d", len(l))
		}
	}
}

func FuzzReader(f *testing.F) {
	f.Add("!panic: x\n\ngoroutine 1 [running]:\nmain.a()\n\t/a.go:1")
	f.Add("!Traceback (most recent call last):\n\nx")
	f.Fuzz(func(t *testing.T, log string) {
		for _, e := range read(log) {
			e.Same()
		}
	})
}

func TestStructured(t *testing.T) {
	stack := "TypeError: no total\n    at priceOf (/app/src/checkout.ts:48:21)"
	for name, c := range map[string]struct {
		message           string
		fields            map[string]any
		kind, says, frame string
		lines             int
	}{
		"pino":      {"request failed", map[string]any{"err": map[string]any{"type": "TypeError", "message": "no total", "stack": stack}}, "TypeError", "no total", "priceOf /app/src/checkout.ts", 2},
		"winston":   {"no total", map[string]any{"stack": stack, "service": "api"}, "TypeError", "no total", "priceOf /app/src/checkout.ts", 2},
		"slog":      {"query failed", map[string]any{"err": "timeout", "table": "users"}, "", "query failed: timeout", "", 1},
		"zap":       {"query failed", map[string]any{"stacktrace": "main.query\n\t/src/db.go:12\nmain.main\n\t/src/main.go:4"}, "", "query failed", "main.query /src/db.go", 5},
		"structlog": {"order failed", map[string]any{"exception": "Traceback (most recent call last):\n  File \"/app/a.py\", line 1, in pay\nValueError: no"}, "ValueError", "no", "pay /app/a.py", 3},
		"only text": {"it broke", nil, "", "it broke", "", 1},
	} {
		if e := Structured(c.message, c.fields); e.Kind != c.kind || e.Message != c.says || e.Frame != c.frame || len(e.Lines) != c.lines {
			t.Errorf("%s: %+v", name, e)
		}
	}
}
