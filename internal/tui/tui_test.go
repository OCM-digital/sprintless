package tui

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	a := &app{cfg: cfg, client: agent.NewClient(cfg.Server, ""), activity: agent.OpenActivity(), agent: "this window"}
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
	a.activity.Add("webshop: switched to \"Search suggestions\" on the branch search-suggestions, a line long enough to be wrapped in the log at the right of the screen")
	for _, size := range [][2]int{{200, 60}, {120, 50}, {80, 24}, {50, 20}} {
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

// With room to spare, the log is at the right, and what is done in the
// window is in it at once.
func TestTheLogIsAtTheRight(t *testing.T) {
	a := demo(t)
	a.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	a.note("Opened a pull request for \"Wishlist page\".")
	screen := stripped(a.View().Content)
	if !strings.Contains(screen, "Log · laptop") || !strings.Contains(screen, "Webshop: Opened a change request for") {
		t.Fatalf("no log at the right:\n%s", screen)
	}
	// A terminal of an ordinary width has it too, beside a narrower rest.
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 50})
	if screen := stripped(a.View().Content); !strings.Contains(screen, "Log · laptop") {
		t.Fatalf("no log at 120 wide:\n%s", screen)
	}
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 50})
	screen = stripped(a.View().Content)
	if strings.Contains(screen, "Log · laptop") || !strings.Contains(screen, "Webshop: Opened a change request for") {
		t.Errorf("a narrow screen has the log beside it, or not the latest line under it:\n%s", screen)
	}
}

// When the server has a newer sprintless, the window stops its work and says
// so in a notice; OK puts the new one in place and closes the window to be
// started again on it.
func TestTheWindowUpdatesItself(t *testing.T) {
	a := demo(t)
	a.width, a.height = 120, 40
	installed, stopped := false, false
	a.update = &Update{Every: 125 * time.Millisecond, Newer: func() (bool, error) { return true, nil },
		Install: func() error { installed = true; return nil }, Stop: func() { stopped = true }}
	_, cmd := a.Update(tickMsg{})
	var asked tea.Msg
	for _, c := range cmd().(tea.BatchMsg) {
		if msg, ok := c().(newerMsg); ok {
			asked = msg
		}
	}
	if asked == nil {
		t.Fatal("the server was not asked")
	}
	a.Update(asked)
	screen := stripped(a.View().Content)
	if !stopped || !strings.Contains(screen, "Sprintless has been updated") || !strings.Contains(screen, "OK") {
		t.Fatalf("stopped %v, and the window says:\n%s", stopped, screen)
	}
	if installed {
		t.Fatal("it updated before OK was clicked")
	}
	// Other keys do nothing while the notice is up.
	if _, cmd := a.Update(tea.KeyPressMsg{Code: 'n', Text: "n"}); cmd != nil || a.screen != screenMain {
		t.Fatal("a key went past the notice")
	}
	cmd = press(t, a, "notice.ok")
	if !strings.Contains(stripped(a.View().Content), "Updating sprintless") {
		t.Fatalf("it does not say it is updating:\n%s", stripped(a.View().Content))
	}
	_, cmd = a.Update(cmd())
	if !installed || !a.restart {
		t.Fatalf("installed %v, restart %v", installed, a.restart)
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("the window did not close to start the new one")
	}
}

// A sprintless the server finds too old stops and starts again on the newest.
func TestTooOld(t *testing.T) {
	a := demo(t)
	a.update = &Update{Install: func() error { return nil }, Stop: func() {}}
	a.Update(loadedMsg{err: fmt.Errorf("%w: quit it", agent.ErrTooOld)})
	if a.notice == nil || !a.notice.restart || !strings.Contains(stripped(a.View().Content), "This sprintless is too old") {
		t.Fatalf("the window says:\n%s", stripped(a.View().Content))
	}
	// Run with go run, there is nothing to put in its place: OK quits.
	b := demo(t)
	b.update = &Update{Stop: func() {}}
	b.Update(loadedMsg{err: agent.ErrTooOld})
	if b.notice.restart || !strings.Contains(b.notice.text, "start the newest one yourself") {
		t.Fatalf("the notice: %+v", b.notice)
	}
	if _, ok := b.do("notice.ok")().(tea.QuitMsg); !ok {
		t.Error("OK did not quit")
	}
}

// A server that does not answer for a moment, as when it is started again,
// is not said to be away once it answers again.
func TestTheServerAnswersAgain(t *testing.T) {
	a := demo(t)
	a.Update(loadedMsg{err: fmt.Errorf("the Sprintless server at %s does not answer", a.cfg.Server)})
	if !strings.Contains(stripped(a.View().Content), "does not answer") {
		t.Fatal("it does not say the server is away")
	}
	a.Update(a.load())
	if screen := stripped(a.View().Content); strings.Contains(screen, "does not answer") {
		t.Fatalf("it still says the server is away:\n%s", screen)
	}
}

// Nobody may be at the machine: the notice starts sprintless again by itself.
func TestTheNoticeAnswersItself(t *testing.T) {
	a := demo(t)
	installed := false
	a.update = &Update{Install: func() error { installed = true; return nil }, Stop: func() {}}
	a.Update(newerMsg(true))
	if !strings.Contains(stripped(a.View().Content), "Starts again by itself in 10 s") {
		t.Fatalf("no countdown:\n%s", stripped(a.View().Content))
	}
	a.Update(tickMsg{})
	if a.updating {
		t.Fatal("it did not wait")
	}
	a.notice.at = time.Now()
	_, cmd := a.Update(tickMsg{})
	if !a.updating {
		t.Fatal("it did not start updating when the time was up")
	}
	for _, c := range cmd().(tea.BatchMsg) {
		if msg, ok := c().(installedMsg); ok {
			a.Update(msg)
		}
	}
	if !installed || !a.restart {
		t.Errorf("installed %v, restart %v", installed, a.restart)
	}
}
