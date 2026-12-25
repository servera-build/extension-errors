package trace

import (
	"regexp"
	"slices"
	"strings"
)

// Error is one error as it was written.
type Error struct {
	Kind    string // "TypeError"; empty where only a message was logged
	Message string
	Frame   string // the first frame that is the app's own, without its line
	Lines   []string
}

// Parse reads the lines of one error.
func Parse(lines []string) *Error {
	e := &Error{Lines: lines, Frame: ownFrame(lines)}
	head := clean(strings.TrimSpace(lines[0]))
	if e.kindOf(head) {
		return e
	}
	// A logger's own line says less than what was thrown under it. Python writes that last.
	said := lines[1:]
	if i := lastTraceback(lines); i >= 0 {
		said = nil
		for j := i + 1; j < len(lines); j++ {
			if lines[j] != "" && !indented(lines[j]) {
				said = lines[j : j+1]
				break
			}
		}
		if len(said) == 1 && !typed.MatchString(said[0]) {
			// Any name may be an exception there: "KeyboardInterrupt", "app.models.User.DoesNotExist: …".
			e.Kind, e.Message, _ = strings.Cut(said[0], ": ")
			e.Kind = lastName(e.Kind)
			return e
		}
	}
	for _, l := range said {
		if e.kindOf(strings.TrimPrefix(strings.TrimSpace(l), "---> ")) {
			return e
		}
	}
	if len(lines) > 1 && category.MatchString(head) { // .NET: "fail: Shop.Checkout[0]", and then what it is
		head = strings.TrimSpace(lines[1])
	}
	e.Message = head
	return e
}

func (e *Error) kindOf(head string) bool {
	if m := laravel.FindStringSubmatch(head); m != nil {
		e.Kind, e.Message = lastName(m[2]), m[1]
	} else if m := typed.FindStringSubmatch(head); m != nil {
		e.Kind, e.Message = lastName(m[1]), m[2]+m[3]
		e.Message = thrownAt.ReplaceAllString(e.Message, "")
	} else if m := rubyHead.FindStringSubmatch(head); m != nil {
		e.Kind, e.Message = lastName(m[3]), m[2]
	} else if _, after, ok := strings.Cut(head, "http: panic serving "); ok {
		_, after, _ = strings.Cut(after, ": ")
		e.Kind, e.Message = "panic", after
	} else if kind, after, ok := strings.Cut(head, ": "); ok && (kind == "panic" || kind == "fatal error") {
		e.Kind, e.Message = kind, after
	}
	return e.Kind != ""
}

func lastTraceback(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "Traceback (most recent call last)") {
			return i
		}
	}
	return -1
}

// lastName is a kind without where it comes from: java.io.IOException is an IOException.
func lastName(s string) string { return s[strings.LastIndexAny(s, `.:\`)+1:] }

var (
	category = regexp.MustCompile(`^[\w.]+\[\d+\]$`)
	laravel  = regexp.MustCompile(`^(.*?) \{"exception":"\[object\] \(([\w\\]+)\(code: `)
	thrownAt = regexp.MustCompile(`,? in /\S+(?::\d+| on line \d+)$`) // PHP says the place in the message

	// What loggers write before a message: a time, a level, a name or a process in brackets.
	before = []*regexp.Regexp{
		regexp.MustCompile(`^\[?\d{4}[-/]\d\d[-/]\d\d[T ]\d\d:\d\d(?::\d\d)?(?:[.,]\d+)?(?: ?(?:Z|UTC|[+-]\d\d:?\d\d))?\]?\s*`),
		regexp.MustCompile(`^\[?\d\d?[-/]\w{3}[-/]\d{4}[: ]\d\d:\d\d:\d\d(?: [\w+/-]+)?\]?\s*`),
		regexp.MustCompile(`^\[?\d\d:\d\d:\d\d(?:[.,]\d+)?\]?\s*`),
		regexp.MustCompile(`^\[[^\]\s]{0,40}\]:?\s*`),
		regexp.MustCompile(`^\(node:\d+\)\s*(?:UnhandledPromiseRejectionWarning:\s*)?`),
		regexp.MustCompile(`^(?:NOTICE: )?PHP message:\s*`),
		regexp.MustCompile(`^(?:PHP )?(?:Fatal|Parse) error:\s*`),
		regexp.MustCompile(`^(?:Uncaught|Unhandled exception\.|Unhandled Exception:|Exception in thread "[^"]*")\s+`),
		regexp.MustCompile(`^\w{0,20}\.?(?:ERROR|FATAL|CRITICAL|SEVERE|PANIC|ERRO|ERR|CRIT|FATA)(?:\b\s*:?|:[\w.]{1,40}:)\s*(?:--- |-+ )?`),
		regexp.MustCompile(`^(?:error|fatal|fail|critical|crit|severe|err):\s*`),
		regexp.MustCompile(`^[IWEF]\d{4} \d\d:\d\d:\d\d\S*\s+\d+ \S+:\d+\]\s*`),
		regexp.MustCompile(`^E, \[[^\]]*\]\s+ERROR -- [^:]*:\s*`),
	}
	logfmt = regexp.MustCompile(`(?:^|\s)(?:msg|message)=(?:"((?:[^"\\]|\\.)*)"|(\S+))`)
	reason = regexp.MustCompile(`(?:^|\s)(?:err|error)=(?:"((?:[^"\\]|\\.)*)"|(\S+))`)
)

// clean takes from a line what its logger put before the message.
func clean(s string) string {
	if strings.Contains(s, "level=") || strings.Contains(s, "lvl=") {
		if m := logfmt.FindStringSubmatch(s); m != nil {
			said := m[1] + m[2]
			if m := reason.FindStringSubmatch(s); m != nil {
				said += ": " + m[1] + m[2]
			}
			return strings.ReplaceAll(said, `\"`, `"`)
		}
	}
	for again := true; again; {
		again = false
		for _, b := range before {
			if at := b.FindStringIndex(s); at != nil && at[1] > 0 && at[1] < len(s) {
				s, again = s[at[1]:], true
			}
		}
	}
	return s
}

// ---- where it happened ------------------------------------------------------------------------

type frame struct{ fn, file string }

var (
	jsFrame     = regexp.MustCompile(`^at (?:async )?(?:(.+?) \()?((?:file://)?[^\s()]+?):\d+(?::\d+)?\)?$`)
	javaFrame   = regexp.MustCompile(`^at (?:[\w.@-]*/+)*([\w.$<>-]+)\(([^()]*)\)$`)
	dotnetFrame = regexp.MustCompile(`^at ([^\s(]+)\(.*\)(?: in (.+):line \d+)?$`)
	pythonFrame = regexp.MustCompile(`^File "(.+)", line \d+(?:, in (.+))?$`)
	phpFrame    = regexp.MustCompile(`^#\d+ (/.+)\(\d+\): ([^(]+)`)
	phpPlace    = regexp.MustCompile(`(?: in | at )(/[^\s:()]+\.php)(?::| on line )\d+`)
	rubyFrame   = regexp.MustCompile("^(?:from )?(\\S+\\.rb):\\d+:in [`'](.+?)'")
	goFile      = regexp.MustCompile(`^(\S+\.go):\d+(?: \+0x[0-9a-f]+)?$`)
	goFunc      = regexp.MustCompile(`^(?:created by )?([\w./*()\[\]·~%-]+?)(?:\([^()]*\)| in goroutine \d+)?$`)

	// Paths and names that are not the app's own.
	foreign = regexp.MustCompile(`node_modules/|^node:|^internal/|^native$|<anonymous>|site-packages/|dist-packages/|/lib/python|^<|/vendor/|/gems/|/lib/ruby/|` +
		`/pkg/mod/|@v\d|/usr/local/go/|/go/src/|golang\.org/toolchain`)
	foreignName = regexp.MustCompile(`^(?:javax?|jdk|sun|com\.sun|kotlinx?|scala|akka|reactor|okhttp3|retrofit2|org\.(?:springframework|apache|hibernate|eclipse|jboss|postgresql|junit|jooq|slf4j)|` +
		`io\.(?:netty|ktor|micronaut|quarkus|undertow|vertx|lettuce|grpc)|com\.(?:fasterxml|zaxxer|mysql|google|mongodb)|ch\.qos|redis\.clients|` +
		`System|Microsoft|Npgsql|Newtonsoft|MySql|StackExchange|Dapper)\.`)
	goStd = regexp.MustCompile(`^(?:panic$|(?:runtime|net|os|sync|reflect|encoding|database|io|testing|context|fmt|strings|bytes|bufio|time|syscall|internal|text|html|crypto|sort|slices|errors|log|regexp|strconv|math|main\.init)[./])`)
	build = regexp.MustCompile(`[-.][A-Za-z0-9_]{8,}(\.m?js)$`) // what a bundler adds to a file's name
)

// ownFrame is the place in the app that is nearest to the error. It has no line: the same error a few
// lines further down after a deployment is not a new one.
func ownFrame(lines []string) string {
	from := 0
	python := lastTraceback(lines)
	if python >= 0 {
		from = python // the last of several is the one that was not caught
	}
	var frames []frame
	if m := phpPlace.FindStringSubmatch(lines[0]); m != nil {
		frames = append(frames, frame{"", m[1]})
	}
	for i := from; i < len(lines); i++ {
		if f, ok := frameOf(lines, i); ok {
			frames = append(frames, f)
		}
	}
	if python >= 0 {
		slices.Reverse(frames) // Python writes the nearest one last
	}
	for _, f := range frames {
		if foreign.MatchString(f.file) || f.file == "" && foreignName.MatchString(f.fn) {
			continue
		}
		file := numbers(build.ReplaceAllString(f.file, "$1"))
		if len(f.fn) <= 2 && strings.HasSuffix(file, "js") { // made short by a bundler, and another one each time
			return file
		}
		return strings.TrimSpace(numbers(f.fn) + " " + file)
	}
	return ""
}

func frameOf(lines []string, i int) (frame, bool) {
	l := strings.TrimSpace(lines[i])
	switch {
	case strings.HasPrefix(l, "at "):
		if m := javaFrame.FindStringSubmatch(l); m != nil && !strings.Contains(m[2], "/") && (strings.Contains(m[2], ".java:") || strings.Contains(m[2], ".kt:") || foreignName.MatchString(m[1]) || m[2] == "Native Method" || m[2] == "Unknown Source") {
			return frame{fn: m[1]}, true
		}
		if m := jsFrame.FindStringSubmatch(l); m != nil {
			return frame{m[1], strings.TrimPrefix(m[2], "file://")}, true
		}
		if m := dotnetFrame.FindStringSubmatch(l); m != nil {
			if foreignName.MatchString(m[1]) {
				return frame{fn: m[1]}, true
			}
			return frame{m[1], m[2]}, true
		}
	case strings.HasPrefix(l, "File "):
		if m := pythonFrame.FindStringSubmatch(l); m != nil {
			return frame{m[2], m[1]}, true
		}
	case strings.HasPrefix(l, "#"):
		if m := phpFrame.FindStringSubmatch(l); m != nil {
			return frame{"", m[1]}, true
		}
	case strings.Contains(l, ".rb:"):
		if m := rubyFrame.FindStringSubmatch(l); m != nil {
			return frame{m[2], m[1]}, true
		}
	case i > 0:
		// Go writes the function first and its file under it.
		m := goFile.FindStringSubmatch(l)
		fn := goFunc.FindStringSubmatch(strings.TrimSpace(lines[i-1]))
		if m != nil && fn != nil && !goStd.MatchString(fn[1]) {
			return frame{fn[1], m[1]}, true
		}
	}
	return frame{}, false
}

// ---- what makes two errors the same ------------------------------------------------------------

var (
	quoted  = regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"|`[^`']*[`']|“[^”]*”|‘[^’]*’")
	single  = regexp.MustCompile(`(^|[^\w])'[^']*'`)
	address = regexp.MustCompile(`\b[a-z][a-z0-9+.-]*://[^\s"')]+|[\w.+-]+@[\w-]+(?:\.[\w-]+)+`)
	digits  = regexp.MustCompile(`[\w-]*\d[\w-]*`)
	runs    = regexp.MustCompile(`#(?:[.:,/+-]+#)+`)
)

func numbers(s string) string { return runs.ReplaceAllString(digits.ReplaceAllString(s, "#"), "#") }

// Same is the message without what differs each time: numbers, ids, addresses, times and what is quoted.
func (e *Error) Same() string {
	s := quoted.ReplaceAllString(cut(e.Message, 1000), "'…'")
	s = single.ReplaceAllString(s, "$1'…'")
	return strings.Join(strings.Fields(numbers(address.ReplaceAllString(s, "#"))), " ")
}
