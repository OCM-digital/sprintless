package agent

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OCM-digital/sprintless/internal/link"
)

// The code of a change is fetched into a preview's folder with its secrets,
// and again when the branch has moved, keeping what git does not.
func TestPreviewFetch(t *testing.T) {
	origin := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", origin, "-c", "user.name=t", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write := func(says string) {
		os.WriteFile(filepath.Join(origin, "page.html"), []byte(says), 0o644)
		run("add", "page.html")
		run("commit", "--quiet", "-m", says)
	}
	run("init", "--quiet", "--initial-branch", "main")
	write("main")
	run("switch", "--quiet", "-c", "wishlist")
	write("first")

	dir := filepath.Join(t.TempDir(), "previews", "change-1")
	t.Setenv(link.PreviewDirEnv, dir)
	t.Setenv(link.PreviewStartEnv, "one")
	t.Setenv(link.PreviewRemoteEnv, origin)
	t.Setenv(link.PreviewBranchEnv, "wishlist")
	t.Setenv(link.PreviewSecretsEnv, "KEY=value\n")
	t.Setenv(link.PreviewSecretsNameEnv, "Preview")
	var out bytes.Buffer
	if err := PreviewFetch(&out); err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(out.String())
	page, _ := os.ReadFile(filepath.Join(dir, "page.html"))
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if string(page) != "first" || !strings.HasSuffix(string(env), "KEY=value\n") || len(head) != 40 {
		t.Fatalf("fetched: page %q, .env %q, commit %q", page, env, head)
	}
	// The website waits for the code of its own start, and gets this one.
	if got, err := awaitPreviewCode(context.Background(), dir, "one"); err != nil || got != head {
		t.Errorf("the code of the start: %q, %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := awaitPreviewCode(ctx, dir, "two"); err == nil {
		t.Error("the code of another start was taken for this one's")
	}

	// A new commit, and the secrets taken away: what was installed stays.
	os.MkdirAll(filepath.Join(dir, "node_modules"), 0o755)
	write("second")
	t.Setenv(link.PreviewStartEnv, "two")
	t.Setenv(link.PreviewSecretsEnv, "")
	if err := PreviewFetch(io.Discard); err != nil {
		t.Fatal(err)
	}
	page, _ = os.ReadFile(filepath.Join(dir, "page.html"))
	if string(page) != "second" {
		t.Errorf("after the new commit: %q", page)
	}
	if _, err := os.Stat(filepath.Join(dir, ".env")); err == nil {
		t.Error("the .env file stayed though there are no secrets any more")
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules")); err != nil {
		t.Error("what was installed is gone")
	}
}

// What comes in on a preview's port is passed on to the website, also one
// that only listens to its own machine.
func TestForward(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "the website") }))
	defer site.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go forward(listener, strings.TrimPrefix(site.URL, "http://"))
	res, err := http.Get("http://" + listener.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, _ := io.ReadAll(res.Body); string(body) != "the website" {
		t.Errorf("passed on: %q", body)
	}
}
