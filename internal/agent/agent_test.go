package agent

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/internal/server"
)

func item(t *testing.T, c *Client, project, id string) model.ItemView {
	t.Helper()
	projects, err := c.Projects()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range projects {
		for _, it := range p.Items {
			if p.ID == project && it.ID == id {
				return it
			}
		}
	}
	t.Fatalf("change %q not found in %q", id, project)
	return model.ItemView{}
}

// The whole of local development against the demo server: the agent makes
// the folder, follows the change the developer picks, runs the tests, says
// whether the folder is clean and notices a branch switched by hand.
func TestAgentFollowsTheServer(t *testing.T) {
	srv := httptest.NewServer(server.New(model.NewDemoStore(), nil, nil))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	cfg := Config{Server: srv.URL, User: "Anna", Machine: "test-machine", Root: t.TempDir()}
	if err := c.AddMachine(cfg.User, cfg.Machine); err != nil {
		t.Fatal(err)
	}
	var said []string
	a := &Agent{Config: cfg, Client: c, Log: func(line string) { said = append(said, line) }}
	ws := a.Workspace("webshop")
	tick := func() {
		t.Helper()
		if err := a.Tick(context.Background()); err != nil {
			t.Fatalf("tick: %v\n%s", err, strings.Join(said, "\n"))
		}
	}

	// Nothing is checked out here, so no folder is made.
	tick()
	if ws.Exists() {
		t.Fatal("a folder was made before any change was worked on")
	}

	// The developer switches to a change on the website.
	if _, err := c.Checkout("webshop", cfg.Machine, "suggestions"); err != nil {
		t.Fatal(err)
	}
	tick()
	if branch, _ := ws.Branch(); branch != "search-suggestions" {
		t.Fatalf("branch = %q, want search-suggestions", branch)
	}
	// Its tests were waiting, so they ran: the demo Makefile lets them pass.
	got := item(t, c, "webshop", "suggestions")
	for _, check := range got.Checks {
		want := model.StatusPassed
		if check.Kind != model.KindSuite {
			want = model.StatusWaiting // the agent runs no AI reviews yet
		}
		if check.Status != want {
			t.Errorf("%s: %s, want %s (%s)", check.Name, check.Status, want, check.Summary)
		}
	}
	if got.Unsynced != "" {
		t.Errorf("unsynced = %q, want a clean folder", got.Unsynced)
	}

	// A test asked for again on the website is run again, and only that one.
	ran := func(name string) int {
		n := 0
		for _, line := range said {
			if strings.Contains(line, "test-"+name+" on") {
				n++
			}
		}
		return n
	}
	if _, err := c.change("webshop", "/items/suggestions/rerun", map[string]string{"requirementId": "unit"}); err != nil {
		t.Fatalf("asking for unit again: %v", err)
	}
	tick()
	if ran("unit") != 2 || ran("lint") != 1 {
		t.Errorf("unit ran %d times and lint %d, want 2 and 1", ran("unit"), ran("lint"))
	}
	if c := item(t, c, "webshop", "suggestions").Checks[0]; c.Status != model.StatusPassed {
		t.Errorf("unit after it ran again: %s, want it passed", c.Status)
	}

	// A file that is not committed makes the folder not clean, and keeps it
	// from being moved to another change.
	if err := os.WriteFile(filepath.Join(ws.Dir, "notes.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Checkout("webshop", cfg.Machine, "wishlist"); err != nil {
		t.Fatal(err)
	}
	tick()
	if branch, _ := ws.Branch(); branch != "search-suggestions" {
		t.Errorf("branch = %q; the folder was moved with uncommitted work in it", branch)
	}
	tick()
	if got := item(t, c, "webshop", "suggestions"); got.Unsynced != "1 file changed" {
		t.Errorf("unsynced = %q, want 1 file changed", got.Unsynced)
	}

	// Committed, it can move. A failing test is reported with what it printed.
	makefile := "test-unit:\n\t@echo boom && false\ntest-lint:\n\t@true\n"
	if err := os.WriteFile(filepath.Join(ws.Dir, "Makefile"), []byte(makefile), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=T", "-c", "user.email=t@localhost", "commit", "-q", "-m", "Break the unit tests"}} {
		if out, err := ws.git(args...); err != nil {
			t.Fatal(out, err)
		}
	}
	tick()
	got = item(t, c, "webshop", "suggestions")
	if unit := got.Checks[0]; unit.Status != model.StatusFailed || !strings.Contains(unit.Log, "boom") || got.Unsynced != "" {
		t.Errorf("after a commit that breaks unit: %+v, unsynced %q", unit, got.Unsynced)
	}

	// The developer switches branch by hand; the server is told.
	if err := ws.Switch("wishlist-page"); err != nil {
		t.Fatal(err)
	}
	tick()
	projects, _ := c.Projects()
	if on := projects[0].Checkouts[cfg.Machine]; on != "wishlist" {
		t.Errorf("the server has the machine on %q, want wishlist", on)
	}

	// Put down on the website, the folder goes back to main and stays there.
	if _, err := c.Checkout("webshop", cfg.Machine, ""); err != nil {
		t.Fatal(err)
	}
	tick()
	tick()
	if branch, _ := ws.Branch(); branch != "main" {
		t.Errorf("branch = %q after the change was put down, want main", branch)
	}
	projects, _ = c.Projects()
	if on, ok := projects[0].Checkouts[cfg.Machine]; ok {
		t.Errorf("the machine is on %q again after it was put down", on)
	}
}

// The local server is started when the developer asks for it, stopped when
// they ask again, and said to have stopped when it stops by itself.
func TestDevServer(t *testing.T) {
	srv := httptest.NewServer(server.New(model.NewDemoStore(), nil, nil))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	cfg := Config{Server: srv.URL, User: "Anna", Machine: "test-machine", Root: t.TempDir()}
	if err := c.AddMachine(cfg.User, cfg.Machine); err != nil {
		t.Fatal(err)
	}
	a := &Agent{Config: cfg, Client: c}
	defer a.stopDevServers()
	ws := a.Workspace("webshop")
	if err := ws.InitDemo("Webshop", nil); err != nil {
		t.Fatal(err)
	}
	makefile := "up:\n\t@echo serving on localhost:3000\n\t@sleep 60\n"
	if err := os.WriteFile(filepath.Join(ws.Dir, "Makefile"), []byte(makefile), 0o644); err != nil {
		t.Fatal(err)
	}
	ask := func(run bool) {
		t.Helper()
		if err := c.do("PUT", "/api/projects/webshop/dev-servers/test-machine", map[string]any{"run": run, "person": "Anna"}, &model.ProjectView{}); err != nil {
			t.Fatal(err)
		}
	}
	state := func() model.DevServer {
		t.Helper()
		projects, err := c.Projects()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range projects {
			if p.ID == "webshop" {
				return p.DevServers[cfg.Machine]
			}
		}
		return model.DevServer{}
	}
	tick := func() {
		t.Helper()
		a.Tick(context.Background())
	}

	ask(true)
	tick()
	got := a.servers["webshop"]
	if got == nil || got.exited() || !state().Running {
		t.Fatalf("make up does not run: %+v", state())
	}
	ask(false)
	tick()
	if !got.exited() || state().Running {
		t.Fatalf("make up was not stopped: %+v", state())
	}

	// One that stops by itself is said to have, with what it printed last.
	os.WriteFile(filepath.Join(ws.Dir, "Makefile"), []byte("up:\n\t@echo port 3000 is in use\n\t@exit 1\n"), 0o644)
	ask(true)
	tick()
	<-a.servers["webshop"].done
	tick()
	if s := state(); s.Running || s.Wanted || !strings.Contains(s.Problem, "The dev environment test-machine has another program on port 3000") || !strings.Contains(s.Log, "port 3000 is in use") {
		t.Errorf("after it stopped by itself: %+v", s)
	}
	// It is not started again until it is asked for again.
	tick()
	if !a.servers["webshop"].exited() {
		t.Error("it was started again without being asked")
	}
}

// The .env file is written from the secrets of local development, and
// written again when someone deletes it.
func TestEnvIsWrittenAgainWhenDeleted(t *testing.T) {
	store := model.NewDemoStore()
	p := store.Projects()[0]
	local := ""
	for _, s := range p.Steps {
		if s.Kind == model.StepEnvironment {
			local = s.ID
			break
		}
	}
	if _, err := store.SetSecrets(p.ID, local, "", map[string]string{"API_KEY": "abc123"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(store, nil, nil))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	cfg := Config{Server: srv.URL, User: "Anna", Machine: "test-machine", Root: t.TempDir()}
	if err := c.AddMachine(cfg.User, cfg.Machine); err != nil {
		t.Fatal(err)
	}
	var said []string
	a := &Agent{Config: cfg, Client: c, Log: func(line string) { said = append(said, line) }}
	if _, err := c.Checkout(p.ID, cfg.Machine, "suggestions"); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(a.Workspace(p.ID).Dir, ".env")
	tick := func() {
		t.Helper()
		if err := a.Tick(context.Background()); err != nil {
			t.Fatalf("tick: %v\n%s", err, strings.Join(said, "\n"))
		}
	}
	tick() // makes the folder
	tick() // writes .env
	if data, err := os.ReadFile(env); err != nil || !strings.Contains(string(data), "API_KEY=") {
		t.Fatalf(".env = %q, %v", data, err)
	}
	os.Remove(env)
	tick()
	if data, err := os.ReadFile(env); err != nil || !strings.Contains(string(data), "API_KEY=") {
		t.Fatalf("after deleting it, .env = %q, %v\n%s", data, err, strings.Join(said, "\n"))
	}
	if !strings.Contains(strings.Join(said, "\n"), "wrote .env again") {
		t.Errorf("it did not say it wrote .env again:\n%s", strings.Join(said, "\n"))
	}
}

// TestListens is not a test: it is the other program in TestStopOtherProgram,
// which listens on a port until it is stopped.
func TestListens(t *testing.T) {
	if os.Getenv("SPRINTLESS_TEST_LISTENS") == "" {
		t.Skip("run by TestStopOtherProgram")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(l.Addr().(*net.TCPAddr).Port)
	time.Sleep(time.Minute)
}

// When another program is on the port, the tool says which, and stops it
// when the developer asks for that.
func TestStopOtherProgram(t *testing.T) {
	other := exec.Command(os.Args[0], "-test.run=^TestListens$", "-test.v")
	other.Env = append(os.Environ(), "SPRINTLESS_TEST_LISTENS=1")
	out, err := other.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	defer func() {
		other.Process.Kill()
		<-gone
	}()
	port := 0
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		if port, _ = strconv.Atoi(strings.TrimSpace(lines.Text())); port != 0 {
			break
		}
	}
	go func() {
		io.Copy(io.Discard, out)
		other.Wait()
		close(gone)
	}()
	if port == 0 {
		t.Fatal("the other program did not say which port it is on")
	}
	if len(holders(port)) == 0 {
		t.Skip("neither lsof nor ss tells which program is on a port here")
	}

	srv := httptest.NewServer(server.New(model.NewDemoStore(), nil, nil))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	cfg := Config{Server: srv.URL, User: "Anna", Machine: "test-machine", Root: t.TempDir()}
	if err := c.AddMachine(cfg.User, cfg.Machine); err != nil {
		t.Fatal(err)
	}
	a := &Agent{Config: cfg, Client: c}
	defer a.stopDevServers()
	ws := a.Workspace("webshop")
	if err := ws.InitDemo("Webshop", nil); err != nil {
		t.Fatal(err)
	}
	// It is run on the port the project's local environment has.
	makefile := fmt.Sprintf("up:\n\t@echo asked for port $$PORT\n\t@echo port %d is in use\n\t@exit 1\n", port)
	if err := os.WriteFile(filepath.Join(ws.Dir, "Makefile"), []byte(makefile), 0o644); err != nil {
		t.Fatal(err)
	}
	state := func() model.DevServer {
		t.Helper()
		projects, err := c.Projects()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range projects {
			if p.ID == "webshop" {
				return p.DevServers[cfg.Machine]
			}
		}
		return model.DevServer{}
	}
	run := func() {
		t.Helper()
		a.Tick(context.Background())
		<-a.servers["webshop"].done
		a.Tick(context.Background())
	}
	if err := c.do("PUT", "/api/projects/webshop/dev-servers/test-machine", map[string]any{"run": true, "person": "Anna"}, &model.ProjectView{}); err != nil {
		t.Fatal(err)
	}
	run()
	s := state()
	if s.Port != port || s.Holder == "" || !strings.Contains(s.Log, "asked for port 4780") {
		t.Fatalf("the program in the way was not told of: %+v", s)
	}
	if err := c.do("POST", "/api/projects/webshop/dev-servers/test-machine/free", map[string]any{"person": "Anna"}, &model.ProjectView{}); err != nil {
		t.Fatal(err)
	}
	if s := state(); !s.Wanted || s.Free != port || s.Problem != "" {
		t.Fatalf("stopping it was not asked for: %+v", s)
	}
	run()
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Fatal("the other program was not stopped")
	}
	if s := state(); s.Free != 0 || len(holders(port)) != 0 {
		t.Errorf("after it was stopped: %+v", s)
	}
	// With nothing in the way there is nothing to stop.
	if err := c.do("POST", "/api/projects/webshop/dev-servers/test-machine/free", map[string]any{"person": "Anna"}, &model.ProjectView{}); err == nil && state().Port == 0 {
		t.Error("stopping was taken with nothing in the way")
	}
}
