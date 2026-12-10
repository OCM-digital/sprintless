package tui

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/OCM-digital/sprintless/internal/agent"
	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/internal/server"
)

// demo is the terminal UI on the made-up projects, as Anna, with nothing on
// the machine yet.
func demo(t *testing.T) *app {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(server.New(model.NewDemoStore(), nil, nil))
	t.Cleanup(srv.Close)
	cfg := agent.Config{Server: srv.URL, User: "Anna", Machine: "laptop", Root: filepath.Join(t.TempDir(), "projects")}
	a := &app{cfg: cfg, client: agent.NewClient(cfg.Server, ""), notes: &Notes{}, agent: "this window"}
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 50})
	a.Update(a.load())
	a.View()
	return a
}

// press clicks in the middle of what has the id, the way the mouse does.
func press(t *testing.T, a *app, id string) tea.Cmd {
	t.Helper()
	for _, z := range a.zones {
		if z.id == id {
			_, cmd := a.Update(tea.MouseClickMsg{X: (z.x0 + z.x1) / 2, Y: z.y1, Button: tea.MouseLeft})
			a.View()
			return cmd
		}
	}
	t.Fatalf("nothing to click for %q on:\n%s", id, a.View().Content)
	return nil
}

func TestZonesAreWhereTheyAreDrawn(t *testing.T) {
	a := &app{}
	screen, zones := findZones("ab"+a.zone("one", "cd")+"\n"+a.zone("two", "x\ny")+"z", a.ids)
	if screen != "abcd\nx\nyz" {
		t.Fatalf("the marks were left in: %q", screen)
	}
	if got := zoneAt(zones, 3, 0); got != "one" {
		t.Errorf("at 3,0: %q", got)
	}
	if got := zoneAt(zones, 0, 2); got != "two" {
		t.Errorf("at 0,2: %q", got)
	}
	if got := zoneAt(zones, 1, 2); got != "" {
		t.Errorf("at 1,2: %q", got)
	}
}

func TestEveryScreenFitsTheTerminal(t *testing.T) {
	a := demo(t)
	for _, size := range [][2]int{{120, 50}, {80, 24}, {50, 20}} {
		a.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, open := range []string{"", "new", "folder"} {
			a.screen = screenMain
			if open != "" {
				a.do(open)
			}
			for n, line := range strings.Split(a.View().Content, "\n") {
				if w := len([]rune(stripped(line))); w > size[0] {
					t.Errorf("%dx%d %s: line %d is %d wide", size[0], size[1], open, n, w)
				}
			}
		}
	}
}

func stripped(s string) string {
	clean, _ := findZones(s, nil)
	var b strings.Builder
	for i := 0; i < len(clean); i++ {
		if clean[i] == '\x1b' {
			for i < len(clean) && clean[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(clean[i])
	}
	return b.String()
}

func TestTheMouseDoesWhatTheKeysDo(t *testing.T) {
	a := demo(t)
	press(t, a, "row:1")
	if a.cursor != 1 {
		t.Fatalf("clicking the second change left the cursor on %d", a.cursor)
	}
	// A button that cannot be used says why.
	press(t, a, "ready")
	if !strings.Contains(a.message, "draft") {
		t.Errorf("message: %q", a.message)
	}
	press(t, a, "new")
	if a.screen != screenNew {
		t.Fatal("the button did not open the new change")
	}
	press(t, a, "task:1")
	if !a.picked[a.tasks[1].ID] {
		t.Error("clicking a task did not put it in the change")
	}
	press(t, a, "field:1")
	for _, r := range "Gift cards" {
		a.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if a.name != "Gift cards" {
		t.Errorf("name: %q", a.name)
	}
	if cmd := press(t, a, "new.start"); cmd == nil || a.screen != screenMain {
		t.Error("the change was not started")
	}
}

func TestPickingAFolder(t *testing.T) {
	a := demo(t)
	p := a.current()
	home := os.Getenv("HOME")
	os.MkdirAll(filepath.Join(home, "code", "client"), 0o755)
	os.MkdirAll(filepath.Join(home, "notes"), 0o755)

	press(t, a, "folder")
	press(t, a, "folder.home")
	if len(a.entries) != 2 {
		t.Fatalf("folders in home: %v", a.entries)
	}
	// Typing narrows the list down, and clicking goes in.
	a.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	a.View()
	if len(a.entries) != 1 {
		t.Fatalf("folders that begin with c: %v", a.entries)
	}
	press(t, a, "entry:0")
	press(t, a, "entry:0")
	if a.path != "~/code/client/" {
		t.Fatalf("path: %q", a.path)
	}
	cmd := press(t, a, "folder.use")
	if cmd == nil {
		t.Fatalf("nothing happened: %s", a.message)
	}
	a.Update(cmd())
	want := filepath.Join(home, "code", "client", p.ID)
	if got := a.cfg.Folder(p.ID); got != want {
		t.Errorf("the project is kept in %s, not %s (%s)", got, want, a.message)
	}
	// It is remembered for the agent, which reads it from the disk.
	if saved, err := agent.LoadConfig(); err != nil || saved.Folder(p.ID) != want {
		t.Errorf("saved: %v %v", saved.Folders, err)
	}
}
