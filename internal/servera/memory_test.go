package servera_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMemory measures the program itself while it reads 100,000 lines, an hour of a busy installation, as
// fast as it asks for them: SERVERA_MEASURE=1 go test ./internal/servera -run TestMemory -v
func TestMemory(t *testing.T) {
	if os.Getenv("SERVERA_MEASURE") == "" {
		t.Skip("takes two minutes: set SERVERA_MEASURE=1")
	}
	program := filepath.Join(t.TempDir(), "errors")
	if out, err := exec.Command("go", "build", "-o", program, "../..").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	f := newFake(t)
	for s := range 20 {
		f.AddService(s, fmt.Sprint("service-", s))
		f.Deploy(s, 100+s, "First", "Ada")
	}
	// Four replicas of 20 services; one line in ten is an error with a trace, of 5,000 different ones.
	now := time.Now().Add(-time.Hour)
	word := func(n int) string { return strings.Map(func(r rune) rune { return r - '0' + 'a' }, strconv.Itoa(n)) }
	for i := range 100_000 {
		l := obj{"at": now.Add(time.Duration(i) * 36 * time.Millisecond), "service": id(i % 20), "environment": id(800), "deployment": id(100 + i%20),
			"replica": "r" + strconv.Itoa(i%80), "stream": "stdout", "level": "info", "text": "GET /items/" + strconv.Itoa(i) + " 200 " + strings.Repeat("x", 120)}
		if i%10 == 0 {
			l["level"], l["text"] = "error", "Error: no item for "+word(i/10%5000)+"\n"+strings.Repeat("    at handler (/app/node_modules/express/lib/router/layer.js:95:5)\n", 12)+"    at pay (/app/a.js:1:1)"
		}
		f.Lines = append(f.Lines, l)
	}
	c := exec.Command(program)
	c.Env = []string{"SERVERA_EXTENSION_URL=" + f.server.URL, "SERVERA_EXTENSION_TOKEN=" + token, "DATA_DIR=" + t.TempDir()}
	c.Stderr = os.Stderr
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Process.Kill(); _ = c.Wait() }()
	most, read := 0, 0
	for end := time.Now().Add(4 * time.Minute); time.Now().Before(end) && read < len(f.Lines); time.Sleep(200 * time.Millisecond) {
		out, _ := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(c.Process.Pid)).Output()
		kb, _ := strconv.Atoi(strings.TrimSpace(string(out)))
		most = max(most, kb)
		f.mu.Lock()
		read = f.asked
		f.mu.Unlock()
	}
	cpu, _ := exec.Command("ps", "-o", "time=", "-p", strconv.Itoa(c.Process.Pid)).Output()
	t.Logf("at most %d MB after %d lines, %s of processor time", most>>10, read, strings.TrimSpace(string(cpu)))
	if most > 60<<10 {
		t.Error("over 60 MB")
	}
	if read < len(f.Lines) {
		t.Error("it did not read them all")
	}
}
