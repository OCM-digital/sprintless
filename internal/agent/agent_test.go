package agent

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
}
