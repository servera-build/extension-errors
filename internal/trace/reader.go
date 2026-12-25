// Package trace finds errors in the lines of a log: which lines belong to one error, what kind it is, what
// it says and where in the app it happened. It knows JavaScript, Python, Go, PHP, Java, Kotlin, Ruby and .NET.
package trace

import (
	"regexp"
	"strings"
	"time"
)

const (
	gap      = 2 * time.Second        // a trace is written at once: what comes later is something else
	together = 100 * time.Millisecond // a logger's own line and the trace it was given
	maxLines = 80
	maxLine  = 400
)

// Reader joins the lines of one stream of one replica. Its zero value is ready.
type Reader struct {
	lines  []string
	last   time.Time
	typed  bool // the kind is known: "TypeError: …"
	python bool // inside a traceback, whose kind comes last
	golang bool
	blank  int // empty lines that belong to it only if it goes on after them

	before   string // the line before, when it was no error
	beforeAt time.Time
}

// Read takes the next line and returns the error that ended with the line before it, if one did.
func (r *Reader) Read(at time.Time, level, text string) *Error {
	text = strings.TrimRight(ansi.ReplaceAllString(text, ""), " \t\r")
	var done *Error
	if r.Open() && !r.goesOn(at, text) {
		done = r.End()
	}
	switch {
	case r.Open():
		r.add(at, text)
	case text == "":
	case level == "error":
		r.add(at, text)
	case frameLine.MatchString(text) && r.before != "" && at.Sub(r.beforeAt) <= together && !strings.Contains(r.before, "Warning"):
		// A trace whose first line did not call itself an error.
		r.add(r.beforeAt, r.before)
		r.add(at, text)
	default:
		r.before, r.beforeAt = text, at
	}
	return done
}

// Open says whether an error is being read; Quiet, since when nothing was added to it.
func (r *Reader) Open() bool       { return len(r.lines) > 0 }
func (r *Reader) Quiet() time.Time { return r.last }

// End returns the error read so far, or nil.
func (r *Reader) End() *Error {
	lines := r.lines
	*r = Reader{}
	if len(lines) == 0 {
		return nil
	}
	return Parse(lines)
}

func (r *Reader) add(at time.Time, text string) {
	r.last = at
	if text == "" {
		r.blank++
		return
	}
	switch bare := strings.TrimSpace(text); {
	case strings.HasPrefix(bare, "Traceback (most recent call last)"):
		r.python, r.typed = true, true
	case r.python && !indented(text) && len(r.lines) > 0:
		r.python = false
		if len(r.lines) >= maxLines { // the kind stands at the end, however deep it went
			r.lines = r.lines[:maxLines-1]
		}
	case goHead.MatchString(bare):
		r.golang, r.typed = true, true
	case typed.MatchString(clean(bare)):
		r.typed = true
	}
	for ; r.blank > 0 && len(r.lines) < maxLines; r.blank-- {
		r.lines = append(r.lines, "")
	}
	r.blank = 0
	if len(r.lines) < maxLines {
		r.lines = append(r.lines, cut(text, maxLine))
	}
}

// goesOn says whether a line belongs to the error that is open.
func (r *Reader) goesOn(at time.Time, text string) bool {
	if at.Sub(r.last) > gap {
		return false
	}
	bare := strings.TrimSpace(text)
	switch {
	case bare == "":
		return r.blank < 3
	case more.MatchString(bare):
		return true
	case r.golang && goLine.MatchString(bare):
		return true
	case r.python:
		return true
	case strings.HasPrefix(bare, "Traceback (most recent call last)"):
		return !r.typed || chained.MatchString(r.lines[len(r.lines)-1])
	case r.blank > 0:
		return frameLine.MatchString(text)
	case indented(text), strings.Trim(bare, "}])>,;\"") == "":
		return true
	}
	// "ERROR checkout failed", and then what was thrown.
	return !r.typed && len(r.lines) == 1 && at.Sub(r.last) <= together && typed.MatchString(bare)
}

func indented(s string) bool { return strings.HasPrefix(s, "  ") || strings.HasPrefix(s, "\t") }

var (
	ansi = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

	// typed is the first line of what was thrown: "java.io.IOException: closed", "NoMethodError (undefined …):".
	typed = regexp.MustCompile(`^((?:[A-Za-z_$][\w$]*(?:\.|::|\\))*(?:[A-Z][\w$]*)?(?:Error|Exception|Throwable))(?:\s*\[[^\]]*\])?(?::\s*(.*)|\s+\((.*)\):?|\s*\{?)$`)
	// Ruby says it the other way round: "/app/a.rb:3:in 'pay': no card (ArgumentError)".
	rubyHead = regexp.MustCompile(`^(\S+\.rb:\d+:in .+?): (.*) \(([A-Z]\w*(?:::\w+)*)\)$`)
	goHead   = regexp.MustCompile(`^(?:panic: |fatal error: |.*http: panic serving )`)

	// frameLine is a line that only a trace has.
	frameLine = regexp.MustCompile(`^\s*(?:at .+(?::\d+\)?|\(.*\)| in .+:line \d+)$|from \S+:\d+:in |#\d+ .+\(\d+\): |File ".+", line \d+|\S+\.rb:\d+:in |goroutine \d+ \[)`)
	// more are lines that carry a trace on without being indented.
	more = regexp.MustCompile(`^(?:at \S.*[:(]|Caused by: |Suppressed: |\.\.\. \d+ (?:more|common)|During handling of the above |The above exception was |` +
		`Stack trace:|\[stacktrace\]|#\d+ |thrown in |Next [\w\\]+: |from \S+:\d+:in |\S+\.rb:\d+:in [^:]+$|--- End of |---> )`)
	chained = regexp.MustCompile(`^(?:During handling of the above |The above exception was )`)
	goLine  = regexp.MustCompile(`^(?:goroutine \d+|created by |\[signal |\[recovered|panic: |exit status \d|runtime: |[\w./*()\[\]{}·~%-]+\(.*\)$)`)
)

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n-3], "") + "…"
}
