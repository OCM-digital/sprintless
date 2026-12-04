// Package tui is what `sprintless` shows in the terminal: local development
// on the machine you are sitting at. It is the same as the Local development
// box on the website, and does the same things: start a change from your
// tasks, switch between changes and open a pull request.
package tui

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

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
}

type task struct {
	model.Feature
	epic string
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
)

// Run shows the terminal UI until the developer quits.
func Run(cfg agent.Config, notes *Notes, agentIs string) error {
	_, err := tea.NewProgram(&app{cfg: cfg, client: agent.NewClient(cfg.Server), notes: notes, agent: agentIs}).Run()
	return err
}

func (a *app) Init() tea.Cmd { return tea.Batch(a.load, tick()) }

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} })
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

// do runs one request to the server and shows what came of it.
func (a *app) do(say string, fn func() (model.ProjectView, error)) tea.Cmd {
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
		a.width = msg.Width
	case tickMsg:
		return a, tea.Batch(a.load, tick())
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
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return a, tea.Quit
		}
		switch a.screen {
		case screenNew:
			return a, a.keyNew(msg)
		case screenOpen:
			return a, a.keyOpen(msg)
		}
		return a, a.keyMain(msg)
	}
	return a, nil
}

func (a *app) clamp() {
	changes, pulls := a.rows()
	a.cursor = max(0, min(a.cursor, len(changes)+len(pulls)-1))
}

func (a *app) keyMain(msg tea.KeyPressMsg) tea.Cmd {
	p := a.current()
	changes, pulls := a.rows()
	sel := a.selected()
	a.message = ""
	switch msg.String() {
	case "q", "esc":
		return tea.Quit
	case "up", "k":
		a.cursor = max(0, a.cursor-1)
	case "down", "j":
		a.cursor = min(len(changes)+len(pulls)-1, a.cursor+1)
		a.cursor = max(0, a.cursor)
	case "tab":
		if len(a.projects) > 0 {
			a.project, a.cursor = (a.project+1)%len(a.projects), 0
		}
	case "n":
		if p == nil {
			break
		}
		a.screen, a.field, a.task, a.name, a.about, a.picked, a.tasks = screenNew, fieldTasks, 0, "", "", map[string]bool{}, nil
		for _, e := range p.Epics {
			for _, f := range e.Features {
				if f.Assignee == a.cfg.User && f.ItemID == "" && f.Status != "done" {
					a.tasks = append(a.tasks, task{f, e.Title})
				}
			}
		}
		if len(a.tasks) == 0 {
			a.field = fieldName
		}
	case "enter":
		if sel == nil || sel.Kind != "branch" {
			break
		}
		if p.Checkouts[a.cfg.Machine] == sel.ID {
			a.message = fmt.Sprintf("%s is already working on %q.", a.cfg.Machine, sel.Title)
			break
		}
		id, title := sel.ID, sel.Title
		return a.do(fmt.Sprintf("Switching to %q.", title), func() (model.ProjectView, error) {
			return a.client.Checkout(p.ID, a.cfg.Machine, id)
		})
	case "p":
		switch {
		case sel == nil || sel.Kind != "branch":
			a.message = "Pick one of your changes to open a pull request for."
		case sel.State != model.StateReady:
			a.message = "Not passed yet: " + strings.Join(notPassed(*sel), ", ")
		default:
			a.screen, a.opening, a.draft = screenOpen, *sel, false
		}
	case "r":
		if sel == nil || !sel.Draft {
			a.message = "Pick a draft pull request to mark ready."
			break
		}
		id, ref := sel.ID, sel.Ref
		return a.do(fmt.Sprintf("%s is ready to merge.", ref), func() (model.ProjectView, error) { return a.client.Ready(p.ID, id) })
	case "t":
		if sel == nil || sel.Kind != "branch" {
			a.message = "Pick one of your changes to run the checks for."
			break
		}
		if p.Checkouts[a.cfg.Machine] != sel.ID {
			a.message = fmt.Sprintf("The checks run on the change %s is working on. Switch to %q first.", a.cfg.Machine, sel.Title)
			break
		}
		it := *sel
		// A check that waits is one the agent runs; so ask by making them wait.
		return a.do("Running the checks again.", func() (v model.ProjectView, err error) {
			for _, c := range it.Checks {
				if c.Kind == model.KindSuite {
					if v, err = a.client.Report(p.ID, it.ID, c.RequirementID, model.StatusWaiting, "", ""); err != nil {
						return v, err
					}
				}
			}
			return v, nil
		})
	}
	return nil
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

func (a *app) keyNew(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	text := msg.Key().Text
	edit := func(s *string) {
		switch {
		case key == "backspace":
			if r := []rune(*s); len(r) > 0 {
				*s = string(r[:len(r)-1])
			}
		case text != "":
			*s += text
		}
	}
	switch {
	case key == "esc":
		a.screen = screenMain
	case key == "shift+tab":
		a.field = max(a.field-1, 0)
	case key == "tab" || (key == "enter" && a.field != fieldAbout):
		a.field++
		if a.field > fieldAbout {
			a.field = fieldTasks
		}
	case key == "enter":
		if strings.TrimSpace(a.name) == "" {
			a.message, a.field = "A change needs a name.", fieldName
			break
		}
		p := a.current()
		change := model.Change{Name: a.name, About: a.about, Owner: a.cfg.User, Machine: a.cfg.Machine}
		for _, t := range a.tasks {
			if a.picked[t.ID] {
				change.Features = append(change.Features, t.ID)
			}
		}
		a.screen = screenMain
		return a.do(fmt.Sprintf("Started %q.", strings.TrimSpace(a.name)), func() (model.ProjectView, error) { return a.client.Start(p.ID, change) })
	case a.field == fieldTasks:
		switch key {
		case "up", "k":
			a.task = max(0, a.task-1)
		case "down", "j":
			a.task = max(0, min(len(a.tasks)-1, a.task+1))
		case "space", "x":
			if a.task < len(a.tasks) {
				id := a.tasks[a.task].ID
				a.picked[id] = !a.picked[id]
			}
		}
	case a.field == fieldName:
		edit(&a.name)
	case a.field == fieldAbout:
		edit(&a.about)
	}
	return nil
}

func (a *app) keyOpen(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "q":
		a.screen = screenMain
	case "up", "down", "left", "right", "tab", "j", "k", "space":
		a.draft = !a.draft
	case "d":
		a.draft = true
	case "r":
		a.draft = false
	case "enter":
		p, it, draft := a.current(), a.opening, a.draft
		a.screen = screenMain
		ws := (&agent.Agent{Config: a.cfg}).Workspace(p.ID)
		say := fmt.Sprintf("Opened a pull request for %q.", it.Title)
		if draft {
			say = fmt.Sprintf("Opened a draft pull request for %q.", it.Title)
		}
		return a.do(say, func() (model.ProjectView, error) {
			// The pull request is made of what GitHub has, so the branch goes there first.
			if ws.Exists() {
				if err := ws.Push(it.Ref); err != nil {
					return model.ProjectView{}, err
				}
			}
			return a.client.OpenPullRequest(p.ID, it.ID, draft)
		})
	}
	return nil
}

// ---- Drawing ----

var (
	bold   = lipgloss.NewStyle().Bold(true)
	faint  = lipgloss.NewStyle().Faint(true)
	label  = lipgloss.NewStyle().Faint(true).Bold(true)
	accent = lipgloss.NewStyle().Foreground(lipgloss.Color("6")).Bold(true)
	colors = map[string]lipgloss.Style{
		model.StatusPassed:  lipgloss.NewStyle().Foreground(lipgloss.Color("2")),
		model.StatusFailed:  lipgloss.NewStyle().Foreground(lipgloss.Color("1")),
		model.StatusRunning: lipgloss.NewStyle().Foreground(lipgloss.Color("3")),
		model.StatusWaiting: lipgloss.NewStyle().Faint(true),
		model.StateBlocked:  lipgloss.NewStyle().Foreground(lipgloss.Color("1")),
		model.StateReady:    lipgloss.NewStyle().Foreground(lipgloss.Color("2")),
	}
	kindMark   = map[string]string{model.KindSuite: "T ", model.KindReview: "AI", model.KindApproval: "A "}
	statusWord = map[string]string{model.StatusPassed: "Passed", model.StatusFailed: "Failed", model.StatusRunning: "Running", model.StatusWaiting: "Waiting"}
)

func (a *app) View() tea.View {
	var b strings.Builder
	switch {
	case !a.loaded:
		b.WriteString(a.header() + "\n\n" + faint.Render("Asking "+a.cfg.Server+" …") + "\n")
	case a.current() == nil:
		b.WriteString(a.header() + "\n\n" + fmt.Sprintf("%s has no access to any project on this server.", a.cfg.User) + "\n")
	case a.screen == screenNew:
		a.viewNew(&b)
	case a.screen == screenOpen:
		a.viewOpen(&b)
	default:
		a.viewMain(&b)
	}
	if a.message != "" {
		b.WriteString("\n" + bold.Render(a.message) + "\n")
	}
	content := b.String()
	if a.width > 0 {
		content = lipgloss.NewStyle().MaxWidth(a.width).Render(content)
	}
	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = "Sprintless"
	return v
}

func (a *app) header() string {
	return bold.Render("Sprintless") + faint.Render("  "+a.cfg.User+" on "+a.cfg.Machine+"  ·  "+a.cfg.Server)
}

func (a *app) viewMain(b *strings.Builder) {
	p := a.current()
	b.WriteString(a.header() + "\n")
	var names []string
	for i, x := range a.projects {
		if i == a.project {
			names = append(names, accent.Render(x.Name))
		} else {
			names = append(names, faint.Render(x.Name))
		}
	}
	b.WriteString(label.Render("PROJECT  ") + strings.Join(names, faint.Render("  ·  ")) + faint.Render("   "+p.Repo) + "\n\n")
	b.WriteString(label.Render("LOCAL DEVELOPMENT  ") + (&agent.Agent{Config: a.cfg}).Workspace(p.ID).Dir + "\n\n")

	changes, pulls := a.rows()
	here := p.Checkouts[a.cfg.Machine]
	row := func(n int, it model.ItemView, extra string) {
		cursor := "  "
		title := fmt.Sprintf("%-28s", it.Title)
		if n == a.cursor {
			cursor, title = accent.Render("▸ "), bold.Render(title)
		}
		var refs []string
		for _, f := range it.Features {
			refs = append(refs, f.Ref)
		}
		meta := it.Ref
		if len(refs) > 0 {
			meta += " · " + strings.Join(refs, " ")
		}
		fmt.Fprintf(b, "%s%s %s  %s  %s\n", cursor, dot(it.State), title, faint.Render(fmt.Sprintf("%-30s", meta)), extra)
	}

	b.WriteString(label.Render("YOUR CHANGES") + "\n")
	if len(changes) == 0 {
		b.WriteString(faint.Render("  Nothing yet. Press n to start a change.") + "\n")
	}
	for n, it := range changes {
		var extra []string
		if it.ID == here {
			extra = append(extra, colors[model.StatusPassed].Render("Working on"))
			if it.Unsynced != "" {
				extra = append(extra, colors[model.StatusRunning].Render("Not clean · "+it.Unsynced))
			} else {
				extra = append(extra, faint.Render("Clean"))
			}
		}
		row(n, it, strings.Join(extra, "  "))
	}

	// The checks of the change the cursor is on; on a pull request, of the one being worked on.
	shown := a.selected()
	if shown == nil || shown.Kind != "branch" {
		shown = nil
		for i := range changes {
			if changes[i].ID == here {
				shown = &changes[i]
			}
		}
	}
	b.WriteString("\n" + label.Render("CHECKS BEFORE A PULL REQUEST"))
	if shown != nil {
		b.WriteString(faint.Render("  " + shown.Title))
	}
	b.WriteString("\n")
	if shown == nil {
		b.WriteString(faint.Render("  No change is checked out on "+a.cfg.Machine+".") + "\n")
	} else {
		for _, c := range shown.Checks {
			name := c.Name
			if c.Kind == model.KindSuite {
				name = "make test-" + c.Name
			}
			fmt.Fprintf(b, "  %s %-24s %s  %s\n", faint.Render(kindMark[c.Kind]), name, colors[c.Status].Render(fmt.Sprintf("%-8s", statusWord[c.Status])), faint.Render(c.Summary))
			if c.Status == model.StatusFailed && c.Log != "" {
				lines := strings.Split(c.Log, "\n")
				for _, line := range lines[max(0, len(lines)-6):] {
					b.WriteString(faint.Render("       "+line) + "\n")
				}
			}
		}
		if len(shown.Checks) == 0 {
			b.WriteString(faint.Render("  None.") + "\n")
		}
	}

	b.WriteString("\n" + label.Render("YOUR PULL REQUESTS") + "\n")
	if len(pulls) == 0 {
		b.WriteString(faint.Render("  None open.") + "\n")
	}
	for n, it := range pulls {
		where := ""
		for _, s := range p.Steps {
			if s.Kind == model.StepGate && s.ID == it.Gate {
				where = s.Name
			}
		}
		extra := faint.Render(where)
		if it.Draft {
			extra += "  " + bold.Render("Draft")
		}
		row(len(changes)+n, it, extra)
	}

	if note := a.notes.get(); note != "" {
		b.WriteString("\n" + faint.Render("Agent: "+note) + "\n")
	}
	b.WriteString("\n" + faint.Render("n new change · enter switch to · t run checks · p open pull request · r mark ready · tab project · q quit") + "\n")
	b.WriteString(faint.Render("The agent runs in "+a.agent+".") + "\n")
}

func dot(state string) string {
	style, ok := colors[state]
	if !ok {
		style = faint
	}
	return style.Render("●")
}

func (a *app) viewNew(b *strings.Builder) {
	p := a.current()
	b.WriteString(a.header() + "\n\n" + bold.Render("New change") + faint.Render("  in "+p.Name) + "\n\n")
	head := func(field int, text string) string {
		if a.field == field {
			return accent.Render(text)
		}
		return label.Render(text)
	}
	b.WriteString(head(fieldTasks, "TASKS ASSIGNED TO YOU") + faint.Render("  from GitHub · space puts one in the change") + "\n")
	if len(a.tasks) == 0 {
		b.WriteString(faint.Render("  No tasks are assigned to you.") + "\n")
	}
	for i, t := range a.tasks {
		cursor, box := "  ", "[ ]"
		if a.field == fieldTasks && i == a.task {
			cursor = accent.Render("▸ ")
		}
		if a.picked[t.ID] {
			box = colors[model.StatusPassed].Render("[x]")
		}
		fmt.Fprintf(b, "%s%s %-6s %-36s %s\n", cursor, box, t.Ref, t.Title, faint.Render(t.epic))
	}
	input := func(field int, value, placeholder string) string {
		switch {
		case a.field == field:
			return value + accent.Render("▏")
		case value == "":
			return faint.Render(placeholder)
		}
		return value
	}
	b.WriteString("\n" + head(fieldName, "NAME") + "\n  " + input(fieldName, a.name, "Gift card balance") + "\n")
	b.WriteString(faint.Render("  It keeps this name all the way to production, and becomes a branch on "+a.cfg.Machine+".") + "\n")
	b.WriteString("\n" + head(fieldAbout, "DESCRIPTION") + "\n  " + input(fieldAbout, a.about, "What this change does, in a sentence or two.") + "\n")
	b.WriteString("\n" + faint.Render("tab next · shift+tab back · enter on the description starts the change · esc cancel") + "\n")
}

func (a *app) viewOpen(b *strings.Builder) {
	it := a.opening
	b.WriteString(a.header() + "\n\n" + bold.Render("Open pull request") + "\n\n")
	b.WriteString("  " + bold.Render(it.Title) + faint.Render("  "+it.Ref))
	if len(it.Features) > 0 {
		var refs []string
		for _, f := range it.Features {
			refs = append(refs, f.Ref)
		}
		b.WriteString(faint.Render("  closes " + strings.Join(refs, " ")))
	}
	b.WriteString("\n\n")
	choice := func(on bool, title, text string) {
		mark := "( ) "
		if on {
			mark, title = accent.Render("(•) "), bold.Render(title)
		}
		b.WriteString("  " + mark + title + "\n      " + faint.Render(text) + "\n")
	}
	choice(!a.draft, "Ready to merge", "It is merged by itself as soon as everything in the next gate is met.")
	choice(a.draft, "Draft", "It stays in Sprintless: tested and previewed, and a pull request on GitHub once you mark it ready.")
	if it.Unsynced != "" {
		b.WriteString("\n  " + colors[model.StatusRunning].Render(a.cfg.Machine+" is not clean: "+it.Unsynced+".") + "\n  Only what is committed goes into the pull request.\n")
	}
	b.WriteString("\n" + faint.Render("↑↓ choose · enter open the pull request · esc cancel") + "\n")
}
