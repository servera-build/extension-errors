package trace

import "strings"

// Structured reads an error from a JSON line, whose message Servera has taken out of its fields. The
// trace is one of them, with its lines in one text; every logger calls it something else.
func Structured(message string, fields map[string]any) *Error {
	var e *Error
	if stack := find(fields, "stack", "stack_trace", "stacktrace", "stackTrace", "exception.stacktrace", "exc_info", "exception", "traceback", "trace"); strings.Contains(stack, "\n") {
		lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(stack), "\r", ""), "\n")
		if i := lastTraceback(lines); len(lines) > maxLines && i >= 0 {
			lines = append(lines[:maxLines-1:maxLines-1], lines[len(lines)-1])
		}
		lines = lines[:min(len(lines), maxLines)]
		for i, l := range lines {
			lines[i] = cut(l, maxLine)
		}
		e = Parse(lines)
		if e.Kind == "" && message != "" { // zap's has no first line
			e.Message, e.Lines = message, append([]string{cut(message, maxLine)}, lines[:min(len(lines), maxLines-1)]...)
		}
	} else {
		e = Parse([]string{cut(message, maxLine)})
		if why := find(fields, "message", "error", "err", "reason"); why != "" && !strings.Contains(e.Message, why) {
			e.Message += ": " + cut(why, maxLine)
			e.Lines = []string{e.Message}
		}
	}
	if kind := find(fields, "type", "name", "error_type", "exception.type"); kind != "" && e.Kind == "" && isKind(kind) {
		e.Kind = lastName(kind)
	}
	return e
}

// Message is what a JSON line says, where Servera did not take it out.
func Message(fields map[string]any) string {
	for _, name := range []string{"msg", "message", "event", "text", "@message"} {
		if s, ok := fields[name].(string); ok && s != "" {
			return s
		}
	}
	return "An error without words"
}

func isKind(s string) bool { return typed.MatchString(s) }

// find looks for one of the names in the fields, and in the error that one of them may be.
func find(fields map[string]any, names ...string) string {
	inner := []map[string]any{}
	for _, name := range []string{"err", "error", "exception", "exc"} {
		if m, ok := fields[name].(map[string]any); ok {
			inner = append(inner, m)
		}
	}
	for _, name := range names {
		for _, in := range append(inner, fields) {
			if s, ok := in[name].(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}
