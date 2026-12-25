package servera_test

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestImage runs the image as Servera would, on Linux: IMAGE=… go test ./internal/servera -run TestImage
func TestImage(t *testing.T) {
	image := os.Getenv("IMAGE")
	if image == "" {
		t.Skip("set IMAGE")
	}
	f := newFake(t)
	f.Skip(time.Since(start)) // the program has the clock of the wall
	f.Patience = time.Minute
	f.AddService(1, "api")
	f.Deploy(1, 101, "First", "Grace")
	f.Log(1, 101, "error", trace)

	volume := fmt.Sprint("errors-test-", os.Getpid())
	t.Cleanup(func() { _ = exec.Command("docker", "volume", "rm", "-f", volume).Run() })
	begin := func() (stop func()) {
		id := docker(t, "run", "--detach", "--network=host", "--read-only", "--cap-drop=ALL", "--memory=128m", "--volume="+volume+":/data",
			"--env=SERVERA_EXTENSION_URL="+f.server.URL, "--env=SERVERA_EXTENSION_TOKEN="+token, image)
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", id).Run() })
		return func() {
			docker(t, "stop", id)
			if said := docker(t, "inspect", "--format={{.State.ExitCode}} {{.Config.User}}", id); !strings.HasPrefix(said, "0 65532") {
				t.Errorf("it ended with %s:\n%s", said, docker(t, "logs", id))
			}
		}
	}
	stop := begin()
	f.Shows("home", "Learning your errors", "## rows | So Far", title)
	page := f.errorPage(title)
	f.Press(page, "resolve", "", "", nil)
	stop()
	stop = begin()
	f.Tell("services", func() { delete(f.Pages, page) })
	f.Shows(page, "Resolved") // it was kept
	stop()
}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}
