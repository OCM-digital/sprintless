// Package tui is what `sprintless` shows in the terminal: local development
// on the machine you are sitting at. It is the same as the Local development
// box on the website, and does the same things: start a change from your
// tasks, switch between changes and open a pull request. It also is where
// the developer says which folder a project is kept in. Everything on it can
// be clicked, and has a key as well.
package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/OCM-digital/sprintless/internal/agent"
	"github.com/OCM-digital/sprintless/internal/model"
)

// Notes holds the last thing the agent said, for the bottom of the screen.
type Notes struct {
	mu   sync.Mutex
	last string
}

// Add records a line from the agent.
func (n *Notes) Add(line string) {
	n.mu.Lock()
	n.last = line
	n.mu.Unlock()
}

func (n *Notes) get() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.last
}

const (
	screenMain = iota
	screenNew
	screenOpen
	screenFolder
)

// The parts of the new-change screen, top to bottom.
const (
	fieldTasks = iota
	fieldName
	fieldAbout
)

type app struct {
	cfg    agent.Config
	client *agent.Client
	notes  *Notes
	agent  string // who runs the agent: this window, or the background service

	projects []model.ProjectView // the ones the developer has access to
	project  int
	cursor   int
	screen   int
	message  string // the answer to the last thing the developer did
	loaded   bool
	width    int
	height   int
	frame    int // counts up a few times a second, for what moves

	// Pointing: what can be clicked on the screen as it was last drawn.
	ids     []string
	zones   []zone
	hover   string
	clicked string
	clickAt time.Time

	// Starting a change.
	tasks  []task
	picked map[string]bool
	field  int
	task   int
	name   string
	about  string

	// Opening a pull request.
	opening model.ItemView
	draft   bool

	// Picking the folder a project is kept in.
	path     string   // as it is typed
	base     string   // the folder whose folders are listed
	entries  []folder // the folders in base that match what is typed
	pick     int
	alsoNew  bool
	place    agent.Placement
	placeErr error
}

type task struct {
	model.Feature
	epic string
}

// folder is one to click into when picking where a project is kept.
type folder struct {
	name string
	repo bool
}

type (
	tickMsg   struct{}
	loadedMsg struct {
		projects []model.ProjectView
		err      error
	}
	doneMsg struct {
		project model.ProjectView
		say     string
		err     error
	}
	placedMsg struct {
		cfg agent.Config
		say string
		err error
	}
)

// Run shows the terminal UI until the developer quits.
func Run(cfg agent.Config, notes *Notes, agentIs string) error {
	_, err := tea.NewProgram(&app{cfg: cfg, client: agent.NewClient(cfg.Server, cfg.Token), notes: notes, agent: agentIs}).Run()
	return err
}

func (a *app) Init() tea.Cmd { return tea.Batch(a.load, tick(), tea.RequestBackgroundColor) }

func tick() tea.Cmd {
	return tea.Tick(125*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (a *app) load() tea.Msg {
	all, err := a.client.Projects()
	var mine []model.ProjectView
	for _, p := range all {
		if slices.Contains(p.Members, a.cfg.User) {
			mine = append(mine, p)
		}
	}
	return loadedMsg{mine, err}
}

// run makes one request to the server and shows what came of it.
func (a *app) run(say string, fn func() (model.ProjectView, error)) tea.Cmd {
	return func() tea.Msg {
		p, err := fn()
		return doneMsg{p, say, err}
	}
}

func (a *app) current() *model.ProjectView {
	if a.project >= len(a.projects) {
		return nil
	}
	return &a.projects[a.project]
}

// rows are what the cursor moves over: the developer's local changes, then
// their open pull requests.
func (a *app) rows() (changes, pulls []model.ItemView) {
	p := a.current()
	if p == nil {
		return nil, nil
	}
	for _, it := range p.Items {
		switch {
		case it.Owner != a.cfg.User:
		case it.Kind == "branch":
			changes = append(changes, it)
		case it.Kind == "pr":
			pulls = append(pulls, it)
		}
	}
	return changes, pulls
}

func (a *app) selected() *model.ItemView {
	changes, pulls := a.rows()
	all := append(changes, pulls...)
	if a.cursor >= len(all) {
		return nil
	}
	return &all[a.cursor]
}

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		setTheme(msg.IsDark())
	case tickMsg:
		a.frame++
		if a.frame%8 == 0 {
			return a, tea.Batch(a.load, tick())
		}
		return a, tick()
	case loadedMsg:
		if msg.err != nil {
			a.message = msg.err.Error()
			break
		}
		a.projects, a.loaded = msg.projects, true
		a.clamp()
	case doneMsg:
		if msg.err != nil {
			a.message = msg.err.Error()
			break
		}
		a.message = msg.say
		before, _ := a.rows()
		for i := range a.projects {
			if a.projects[i].ID == msg.project.ID {
				a.projects[i] = msg.project
			}
		}
		// A change that was just started is the one to look at.
		if after, _ := a.rows(); len(after) > len(before) {
			a.cursor = len(after) - 1
		}
		a.clamp()
	case placedMsg:
		if msg.err != nil {
			a.message = msg.err.Error()
			break
		}
		a.cfg, a.message = msg.cfg, msg.say
	case tea.MouseMotionMsg:
		a.hover = zoneAt(a.zones, msg.X, msg.Y)
	case tea.MouseClickMsg:
		id := zoneAt(a.zones, msg.X, msg.Y)
		if msg.Button != tea.MouseLeft || id == "" {
			break
		}
		twice := id == a.clicked && time.Since(a.clickAt) < 400*time.Millisecond
		a.clicked, a.clickAt = id, time.Now()
		return a, a.click(id, twice)
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			return a, a.key("up", "")
		case tea.MouseWheelDown:
			return a, a.key("down", "")
		}
	case tea.PasteMsg:
		if s := a.input(); s != nil {
			*s += strings.Join(strings.Fields(msg.Content), " ")
			a.typed()
		}
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return a, tea.Quit
		}
		return a, a.key(msg.String(), msg.Key().Text)
	}
	return a, nil
}

func (a *app) clamp() {
	changes, pulls := a.rows()
	a.project = max(0, min(a.project, len(a.projects)-1))
	a.cursor = max(0, min(a.cursor, len(changes)+len(pulls)-1))
}

// input is the text being typed into, when there is one.
func (a *app) input() *string {
	switch {
	case a.screen == screenNew && a.field == fieldName:
		return &a.name
	case a.screen == screenNew && a.field == fieldAbout:
		return &a.about
	case a.screen == screenFolder:
		return &a.path
	}
	return nil
}

// typed is called when the text being typed into has changed.
func (a *app) typed() {
	if a.screen == screenFolder {
		a.pick = 0
		a.browse()
	}
}

// click is the mouse pressed on something: a tab, a row, or a button.
func (a *app) click(id string, twice bool) tea.Cmd {
	kind, number, numbered := strings.Cut(id, ":")
	n, _ := strconv.Atoi(number)
	if !numbered {
		return a.do(id)
	}
	a.message = ""
	switch kind {
	case "tab":
		a.project, a.cursor = n, 0
	case "row":
		a.cursor = n
		if twice {
			return a.do("switch")
		}
	case "task":
		a.field, a.task = fieldTasks, n
		return a.do("new.toggle")
	case "field":
		a.field = n
	case "entry":
		a.pick = n
		return a.do("folder.into")
	}
	return nil
}

// key is a key pressed; text is what it types, when it types something.
func (a *app) key(key, text string) tea.Cmd {
	// Whatever is being typed into takes the letters.
	if s := a.input(); s != nil {
		switch {
		case key == "backspace":
			if r := []rune(*s); len(r) > 0 {
				*s = string(r[:len(r)-1])
			}
			a.typed()
			return nil
		case text != "":
			*s += text
			a.typed()
			return nil
		}
	}
	var keys map[string]string
	switch a.screen {
	case screenNew:
		keys = map[string]string{"esc": "cancel", "shift+tab": "new.back", "tab": "new.next", "enter": "new.next"}
		if a.field == fieldAbout {
			keys["enter"] = "new.start"
		}
		if a.field == fieldTasks {
			keys["up"], keys["k"], keys["down"], keys["j"] = "new.up", "new.up", "new.down", "new.down"
			keys["space"], keys["x"] = "new.toggle", "new.toggle"
		}
	case screenOpen:
		keys = map[string]string{"esc": "cancel", "q": "cancel", "enter": "open.confirm", "d": "open.draft", "r": "open.ready"}
		for _, k := range []string{"up", "down", "left", "right", "tab", "j", "k", "space"} {
			keys[k] = "open.other"
		}
	case screenFolder:
		keys = map[string]string{"esc": "cancel", "enter": "folder.use", "tab": "folder.into", "right": "folder.into",
			"up": "folder.prev", "down": "folder.next", "ctrl+w": "folder.up", "alt+backspace": "folder.up", "left": "folder.up"}
	default:
		keys = map[string]string{"q": "quit", "esc": "quit", "up": "up", "k": "up", "down": "down", "j": "down", "tab": "project",
			"n": "new", "enter": "switch", "p": "open", "r": "ready", "t": "checks", "f": "folder"}
	}
	if id, ok := keys[key]; ok {
		return a.do(id)
	}
	return nil
}

// can says why something cannot be done to the change the cursor is on, or
// nothing when it can. The buttons that cannot be used are greyed out by it.
func (a *app) can(id string) string {
	p, sel := a.current(), a.selected()
	if p == nil {
		return "There is no project to do that in."
	}
	here := sel != nil && p.Checkouts[a.cfg.Machine] == sel.ID
	switch id {
	case "switch":
		switch {
		case sel == nil || sel.Kind != "branch":
			return "Pick one of your changes to switch to."
		case here:
			return fmt.Sprintf("%s is already working on %q.", a.cfg.Machine, sel.Title)
		}
	case "open":
		switch {
		case sel == nil || sel.Kind != "branch":
			return "Pick one of your changes to open a pull request for."
		case sel.State != model.StateReady:
			return "Not passed yet: " + strings.Join(notPassed(*sel), ", ")
		}
	case "ready":
		if sel == nil || !sel.Draft {
			return "Pick a draft pull request to mark ready."
		}
	case "checks":
		switch {
		case sel == nil || sel.Kind != "branch":
			return "Pick one of your changes to run the checks for."
		case !here:
			return fmt.Sprintf("The checks run on the change %s is working on. Switch to %q first.", a.cfg.Machine, sel.Title)
		}
	}
	return ""
}

// do is one thing the developer asked for, with a key or with the mouse.
func (a *app) do(id string) tea.Cmd {
	p := a.current()
	a.message = ""
	if id == "quit" {
		return tea.Quit
	}
	if p == nil {
		return nil
	}
	if a.message = a.can(id); a.message != "" {
		return nil
	}
	sel := a.selected()
	changes, pulls := a.rows()
	switch id {
	case "cancel":
		a.screen = screenMain

	// ---- Local development ----
	case "up":
		a.cursor = max(0, a.cursor-1)
	case "down":
		a.cursor = max(0, min(len(changes)+len(pulls)-1, a.cursor+1))
	case "project":
		a.project, a.cursor = (a.project+1)%len(a.projects), 0
	case "new":
		a.screen, a.field, a.task, a.name, a.about, a.picked, a.tasks = screenNew, fieldTasks, 0, "", "", map[string]bool{}, nil
		for _, e := range p.Epics {
			for _, f := range e.Features {
				if f.AssignedTo(a.cfg.User) && f.ItemID == "" && f.Status != "done" {
					a.tasks = append(a.tasks, task{f, e.Title})
				}
			}
		}
		if len(a.tasks) == 0 {
			a.field = fieldName
		}
	case "switch":
		itemID, title := sel.ID, sel.Title
		return a.run(fmt.Sprintf("Switching to %q.", title), func() (model.ProjectView, error) {
			return a.client.Checkout(p.ID, a.cfg.Machine, itemID)
		})
	case "open":
		a.screen, a.opening, a.draft = screenOpen, *sel, false
	case "ready":
		itemID, ref := sel.ID, sel.Ref
		return a.run(fmt.Sprintf("%s is ready to merge.", ref), func() (model.ProjectView, error) { return a.client.Ready(p.ID, itemID) })
	case "checks":
		it := *sel
		// A check that waits is one the agent runs; so ask by making them wait.
		return a.run("Running the checks again.", func() (v model.ProjectView, err error) {
			for _, c := range it.Checks {
				if c.Kind == model.KindSuite {
					if v, err = a.client.Report(p.ID, it.ID, c.RequirementID, model.StatusWaiting, "", ""); err != nil {
						return v, err
					}
				}
			}
			return v, nil
		})
	case "folder":
		a.screen, a.pick, a.alsoNew = screenFolder, 0, false
		a.path = agent.ShortPath(filepath.Dir(a.cfg.Folder(p.ID))) + "/"
		a.browse()

	// ---- A new change ----
	case "new.back":
		a.field = max(a.field-1, 0)
	case "new.next":
		a.field = (a.field + 1) % (fieldAbout + 1)
	case "new.up":
		a.task = max(0, a.task-1)
	case "new.down":
		a.task = max(0, min(len(a.tasks)-1, a.task+1))
	case "new.toggle":
		if a.task < len(a.tasks) {
			taskID := a.tasks[a.task].ID
			a.picked[taskID] = !a.picked[taskID]
		}
	case "new.start":
		if strings.TrimSpace(a.name) == "" {
			a.message, a.field = "A change needs a name.", fieldName
			break
		}
		change := model.Change{Name: a.name, About: a.about, Owner: a.cfg.User, Machine: a.cfg.Machine}
		for _, t := range a.tasks {
			if a.picked[t.ID] {
				change.Features = append(change.Features, t.ID)
			}
		}
		a.screen = screenMain
		return a.run(fmt.Sprintf("Started %q.", strings.TrimSpace(a.name)), func() (model.ProjectView, error) { return a.client.Start(p.ID, change) })

	// ---- Opening a pull request ----
	case "open.other":
		a.draft = !a.draft
	case "open.draft":
		a.draft = true
	case "open.ready":
		a.draft = false
	case "open.confirm":
		it, draft := a.opening, a.draft
		a.screen = screenMain
		ws := agent.Workspace{Dir: a.cfg.Folder(p.ID)}
		say := fmt.Sprintf("Opened a pull request for %q.", it.Title)
		if draft {
			say = fmt.Sprintf("Opened a draft pull request for %q.", it.Title)
		}
		return a.run(say, func() (model.ProjectView, error) {
			// The pull request is made of what GitHub has, so the branch goes there first.
			if ws.Exists() {
				if err := ws.Push(it.Ref); err != nil {
					return model.ProjectView{}, err
				}
			}
			return a.client.OpenPullRequest(p.ID, it.ID, draft)
		})

	// ---- The folder a project is kept in ----
	case "folder.prev":
		a.pick = max(0, a.pick-1)
	case "folder.next":
		a.pick = max(0, min(len(a.entries)-1, a.pick+1))
	case "folder.into":
		if a.pick < len(a.entries) {
			a.path = agent.ShortPath(filepath.Join(a.base, a.entries[a.pick].name)) + "/"
			a.pick = 0
			a.browse()
		}
	case "folder.up":
		a.path, a.pick = strings.TrimSuffix(agent.ShortPath(filepath.Dir(agent.ExpandPath(a.path))), "/")+"/", 0
		a.browse()
	case "folder.home":
		a.path, a.pick = "~/", 0
		a.browse()
	case "folder.also":
		a.alsoNew = !a.alsoNew
	case "folder.use":
		return a.useFolder(*p)
	}
	return nil
}

// browse lists the folders to click into for what is typed so far, and works
// out where the project would end up. A path that is not there yet is taken
// as the start of a name: the folders next to it that begin the same way are
// the ones listed.
func (a *app) browse() {
	abs := agent.ExpandPath(a.path)
	a.base, a.entries = abs, nil
	start := ""
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		a.base, start = filepath.Dir(abs), strings.ToLower(filepath.Base(abs))
	}
	found, _ := os.ReadDir(a.base)
	for _, e := range found {
		name := e.Name()
		if strings.HasPrefix(name, ".") != strings.HasPrefix(start, ".") || !strings.HasPrefix(strings.ToLower(name), start) {
			continue
		}
		// A link to a folder is a folder too.
		if info, err := os.Stat(filepath.Join(a.base, name)); err != nil || !info.IsDir() {
			continue
		}
		a.entries = append(a.entries, folder{name, agent.Workspace{Dir: filepath.Join(a.base, name)}.Exists()})
	}
	a.pick = max(0, min(a.pick, len(a.entries)-1))
	if p := a.current(); p != nil {
		a.place, a.placeErr = a.cfg.Place(p.ID, p.Repo, abs)
	}
}

// useFolder keeps the project in the folder that was picked.
func (a *app) useFolder(p model.ProjectView) tea.Cmd {
	a.browse() // the folders may have changed since the last key
	pl, also, cfg := a.place, a.alsoNew, a.cfg
	if a.placeErr != nil {
		a.message = a.placeErr.Error()
		return nil
	}
	to := agent.ShortPath(pl.Dir)
	var say string
	switch pl.How {
	case agent.PlaceSame:
		a.screen = screenMain
		if !also {
			a.message = fmt.Sprintf("%s is kept in %s already.", p.Name, to)
			return nil
		}
	case agent.PlaceMove:
		for _, it := range agent.Local(p, cfg.User) {
			for _, c := range it.Checks {
				if c.Status == model.StatusRunning {
					a.message = "Checks are running in the folder. Move it when they are done."
					return nil
				}
			}
		}
		say = fmt.Sprintf("Moved %s to %s.", p.Name, to)
	case agent.PlaceAdopt:
		say = fmt.Sprintf("%s is now worked on in %s.", p.Name, to)
		if (agent.Workspace{Dir: pl.From}).Exists() {
			say += fmt.Sprintf(" The folder in %s is left as it is.", agent.ShortPath(pl.From))
		}
	default:
		say = fmt.Sprintf("%s is fetched into %s when you work on its first change.", p.Name, to)
	}
	if also {
		say = strings.TrimSpace(say + fmt.Sprintf(" Projects with no folder yet are kept in %s too.", agent.ShortPath(filepath.Dir(pl.Dir))))
	}
	a.screen = screenMain
	return func() tea.Msg {
		cfg, err := cfg.Put(p.ID, pl, also)
		return placedMsg{cfg, say, err}
	}
}

func notPassed(it model.ItemView) []string {
	var names []string
	for _, c := range it.Checks {
		if c.Status != model.StatusPassed {
			names = append(names, c.Name)
		}
	}
	return names
}
