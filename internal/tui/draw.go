package tui

import (
	"fmt"
	"image/color"
	"math"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/OCM-digital/sprintless/internal/agent"
	"github.com/OCM-digital/sprintless/internal/model"
)

// ---- Colours ----

// The orange of the Sprintless mark, and the ink that is written on it.
var (
	brand      = lipgloss.Color("#FD4701")
	brandDeep  = lipgloss.Color("#D13A00")
	brandLight = lipgloss.Color("#FF6B2E")
	onBrand    = lipgloss.Color("#1A0A02")
)

// palette is the rest: the colours of the website, for a dark terminal or a
// light one.
type palette struct {
	ink, muted, line, sunken, raised color.Color
	passed, failed, running, waiting color.Color
	suite, review, approval          color.Color
}

var pal palette

func init() { setTheme(true) }

func setTheme(dark bool) {
	c := lipgloss.Color
	if dark {
		pal = palette{c("#EBE9E4"), c("#9A9EA5"), c("#4A4E55"), c("#26282C"), c("#3A3D43"),
			c("#6FD3A0"), c("#FF8F86"), c("#8BB8FF"), c("#F0C56A"), c("#5FD0C2"), c("#B9A1FF"), c("#FF8FC0")}
		return
	}
	pal = palette{c("#1A1B1D"), c("#6B6F75"), c("#C2BDB2"), c("#E6E2DA"), c("#D3CEC3"),
		c("#1D7A4F"), c("#B3261E"), c("#1F5FBF"), c("#8A5A00"), c("#0F766E"), c("#6A3FCF"), c("#B4236A")}
}

func col(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
func faint(s string) string            { return col(pal.muted).Render(s) }
func bold(s string) string             { return lipgloss.NewStyle().Bold(true).Render(s) }
func accent(s string) string           { return col(brand).Bold(true).Render(s) }

// statusColor is the colour of a check's status or a change's state.
func statusColor(s string) color.Color {
	switch s {
	case model.StatusPassed, model.StateReady:
		return pal.passed
	case model.StatusFailed, model.StateBlocked:
		return pal.failed
	case model.StatusRunning:
		return pal.running
	case model.StatusWaiting:
		return pal.waiting
	}
	return pal.muted
}

var (
	spinner    = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	statusWord = map[string]string{model.StatusPassed: "Passed", model.StatusFailed: "Failed", model.StatusRunning: "Running", model.StatusWaiting: "Waiting"}
	statusMark = map[string]string{model.StatusPassed: "✓", model.StatusFailed: "✗", model.StatusWaiting: "○"}
)

// ---- Pieces ----

// fit makes a line exactly w cells wide.
func fit(s string, w int) string {
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

// spread puts one thing at the left of a line and another at the right.
func spread(left, right string, w int) string {
	return left + strings.Repeat(" ", max(1, w-lipgloss.Width(left)-lipgloss.Width(right))) + right
}

// flow puts things next to each other, on as many lines as it takes.
func flow(items []string, w int) string {
	var lines []string
	line := ""
	for _, it := range items {
		switch {
		case line == "":
			line = it
		case lipgloss.Width(line)+1+lipgloss.Width(it) > w:
			lines, line = append(lines, line, ""), it
		default:
			line += " " + it
		}
	}
	return strings.Join(append(lines, line), "\n")
}

// panel draws a box w cells wide, with its title in the top edge.
func panel(title, body string, w int) string {
	edge := col(pal.line)
	inner := w - 4
	lines := []string{edge.Render("╭─ ") + title + " " + edge.Render(strings.Repeat("─", max(0, w-5-lipgloss.Width(title)))+"╮")}
	for _, l := range strings.Split(body, "\n") {
		lines = append(lines, edge.Render("│ ")+fit(l, inner)+edge.Render(" │"))
	}
	return strings.Join(append(lines, edge.Render("╰"+strings.Repeat("─", w-2)+"╯")), "\n")
}

func heading(s string) string { return lipgloss.NewStyle().Bold(true).Render(s) }

const (
	plain = iota
	primary
	off
)

// button is something to click, with the key that does the same.
func (a *app) button(id, key, text string, kind int) string {
	bg, fg, hint := pal.sunken, pal.ink, pal.muted
	if a.hover == id {
		bg = pal.raised
	}
	switch kind {
	case primary:
		bg, fg, hint = brand, onBrand, lipgloss.Color("#7A2200")
		if a.hover == id {
			bg = brandLight
		}
	case off:
		fg, hint = pal.muted, pal.line
	}
	on := lipgloss.NewStyle().Background(bg)
	s := on.Foreground(fg).Bold(kind != off).Render(" " + text + " ")
	if key != "" {
		s += on.Foreground(hint).Render(key + " ")
	}
	return a.zone(id, s)
}

// act is a button for something done to the change the cursor is on, greyed
// out when it cannot be done.
func (a *app) act(id, key, text string) string {
	if a.can(id) != "" {
		return a.button(id, key, text, off)
	}
	return a.button(id, key, text, plain)
}

// box is a line of text being typed, in a frame that lights up when it is
// the one the keys go to.
func (a *app) box(id string, focused bool, value, placeholder string, w int) string {
	edge, inner := col(pal.line), w-4
	text := faint(placeholder)
	if focused {
		edge = col(brand)
		// The end is what is being typed, so that is what stays in view.
		if over := lipgloss.Width(value) - (inner - 1); over > 0 {
			value = ansi.TruncateLeft(value, over+1, "…")
		}
		text = value + accent("▏")
	} else if value != "" {
		text = value
	}
	return a.zone(id, strings.Join([]string{
		edge.Render("╭" + strings.Repeat("─", w-2) + "╮"),
		edge.Render("│ ") + fit(text, inner) + edge.Render(" │"),
		edge.Render("╰" + strings.Repeat("─", w-2) + "╯"),
	}, "\n"))
}

func tick3(on bool) string {
	if on {
		return col(pal.passed).Render("[✓]")
	}
	return faint("[ ]")
}

// ---- The screen ----

func (a *app) View() tea.View {
	a.ids = a.ids[:0]
	w := 96
	if a.width > 0 {
		w = max(44, min(a.width-4, mainMost))
		if lw := a.logWidth(); lw > 0 {
			w = min(w, a.width-4-logGap-lw)
		}
	}
	parts := []string{a.header(w + a.logWidth() + logGap*min(1, a.logWidth()))}
	var body string
	switch {
	case a.notice != nil:
		body = a.viewNotice(w)
	case !a.loaded:
		parts = append(parts, faint(spinner[a.frame%len(spinner)]+" Asking "+a.cfg.Server+" …"))
	case a.current() == nil:
		parts = append(parts, fmt.Sprintf("%s has no access to any project on this server.", a.cfg.User), a.button("quit", "q", "Quit", plain))
	case a.screen == screenNew:
		body = a.viewNew(w)
	case a.screen == screenOpen:
		body = a.viewOpen(w)
	case a.screen == screenFolder:
		body = a.viewFolder(w)
	default:
		body = a.viewMain(w)
	}
	if body != "" {
		// With room to spare, what happens on the machine is at the right.
		if lw := a.logWidth(); lw > 0 {
			body = lipgloss.JoinHorizontal(lipgloss.Top, body, strings.Repeat(" ", logGap), a.logPanel(lw, max(lipgloss.Height(body), 8)))
		}
		parts = append(parts, body)
	}
	if a.message != "" && a.notice == nil {
		parts = append(parts, accent("› ")+bold(ansi.Wrap(a.message, w-2, "")))
	}
	screen, zones := findZones("\n  "+strings.ReplaceAll(strings.Join(parts, "\n\n"), "\n", "\n  "), a.ids)
	a.zones = zones
	if a.width > 0 {
		lines := strings.Split(screen, "\n")
		for i := range lines {
			lines[i] = ansi.Truncate(lines[i], a.width, "")
		}
		screen = strings.Join(lines, "\n")
	}
	v := tea.NewView(screen)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	v.WindowTitle = "Sprintless"
	return v
}

// The widest the screen is drawn, without the log, and the room between it
// and the log.
const (
	mainMost  = 112
	mainLeast = 72 // the narrowest the rest gets to make room for the log
	logGap    = 2
	logLeast  = 34
	logMost   = 100
)

// logWidth is how wide the log at the right is, or 0 when there is no room.
// The rest is made narrower, down to mainLeast, before the log is left out.
func (a *app) logWidth() int {
	room := a.width - 4 - logGap
	if a.width == 0 || room < mainLeast+logLeast {
		return 0
	}
	return min(max(room-mainMost, logLeast), logMost)
}

// viewNotice is a message that has to be answered before anything else.
func (a *app) viewNotice(w int) string {
	n := a.notice
	bw := min(w, 64)
	text := ansi.Wrap(n.text, bw-4, "")
	answer := a.button("notice.ok", "⏎", "OK", primary)
	if !n.restart {
		answer = a.button("notice.ok", "⏎", "OK, quit", primary)
	}
	if a.updating {
		answer = accent(spinner[a.frame%len(spinner)] + " Updating sprintless …")
	} else if n.restart {
		left := max(0, int(math.Ceil(time.Until(n.at).Seconds())))
		answer += faint(fmt.Sprintf("  Starts again by itself in %d s", left))
	}
	box := panel(accent(n.title), text+"\n\n"+answer, bw)
	pad := strings.Repeat(" ", max(0, (w-bw)/2))
	return "\n\n" + pad + strings.ReplaceAll(box, "\n", "\n"+pad) + "\n\n"
}

// logPanel is what has happened on this machine, the newest at the bottom,
// in a box w cells wide and h lines high.
func (a *app) logPanel(w, h int) string {
	inner := w - 4
	today := time.Now().Format("2006-01-02")
	var lines []string
	for _, e := range a.log {
		when := e.At.Local().Format("15:04")
		if e.At.Local().Format("2006-01-02") != today {
			when = e.At.Local().Format("Jan 2")
		}
		text := a.words(e.Text)
		paint := func(s ...string) string { return strings.Join(s, " ") }
		switch low := strings.ToLower(text); {
		case strings.Contains(low, " failed"), strings.Contains(low, "could not"):
			paint = col(pal.failed).Render
		case strings.Contains(low, " passed"):
			paint = col(pal.passed).Render
		}
		for i, l := range strings.Split(ansi.Wrap(text, inner-7, ""), "\n") {
			lead := strings.Repeat(" ", 7)
			if i == 0 {
				lead = faint(fit(when, 6)) + " "
			}
			lines = append(lines, lead+paint(l))
		}
	}
	if len(lines) == 0 {
		lines = []string{faint("Nothing has happened here yet.")}
	}
	// The newest at the bottom, with the box as high as what is beside it.
	room := h - 2
	if len(lines) > room {
		lines = lines[len(lines)-room:]
	}
	for len(lines) < room {
		lines = append([]string{""}, lines...)
	}
	return panel(heading("Log")+faint(" · "+a.cfg.Machine), strings.Join(lines, "\n"), w)
}

// header is the logo, and who sits at which machine. A small terminal gets
// a small one.
func (a *app) header(w int) string {
	who := bold(a.cfg.User) + faint(" on "+a.cfg.Machine)
	server := faint(a.cfg.Server)
	if w < logoWidth || a.height < 38 {
		badge := lipgloss.NewStyle().Background(brand).Foreground(onBrand).Bold(true).Italic(true).Render(" S ")
		return spread(badge+" "+bold("Sprintless"), who+faint("  ·  ")+server, w)
	}
	if side := max(lipgloss.Width(who), lipgloss.Width(server)); w >= logoWidth+4+side {
		right := lipgloss.NewStyle().Width(w-logoWidth).Height(len(mark)).Align(lipgloss.Right, lipgloss.Bottom).Render(who + "\n" + server)
		return lipgloss.JoinHorizontal(lipgloss.Top, logo(), right)
	}
	return logo() + "\n\n" + who + faint("  ·  ") + server
}

func (a *app) viewMain(w int) string {
	p := a.current()
	inner := w - 4

	var tabs []string
	for i, x := range a.projects {
		id := fmt.Sprintf("tab:%d", i)
		tab := lipgloss.NewStyle().Padding(0, 1)
		switch {
		case i == a.project:
			tab = tab.Background(brand).Foreground(onBrand).Bold(true)
		case a.hover == id:
			tab = tab.Background(pal.raised).Foreground(pal.ink)
		default:
			tab = tab.Background(pal.sunken).Foreground(pal.muted)
		}
		tabs = append(tabs, a.zone(id, tab.Render(x.Name)))
	}
	projects := spread(strings.Join(tabs, " "), faint(p.Repo), w)

	// Where the project is kept on this machine.
	ws := agent.Workspace{Dir: a.cfg.Folder(p.ID)}
	where := bold(agent.ShortPath(ws.Dir)) + "  "
	if ws.Exists() {
		where += col(pal.passed).Render("●") + faint(" On this machine")
	} else {
		where += faint("○ Fetched when you work on its first change")
	}
	change := a.button("folder", "f", "Change folder", plain)
	local := panel(heading("Local development"), spread(ansi.Truncate(where, inner-lipgloss.Width(change)-1, "…"), change, inner), w)

	changes, pulls := a.rows()
	here := p.Checkouts[a.cfg.Machine]
	titleW, metaW := max(18, inner*30/100), max(14, inner*26/100)
	row := func(n int, it model.ItemView, extra string) string {
		id := fmt.Sprintf("row:%d", n)
		bar, title := "  ", fit(it.Title, titleW)
		switch {
		case n == a.cursor:
			bar, title = col(brand).Render("▌ "), bold(title)
		case a.hover == id:
			bar = col(pal.line).Render("▌ ")
		}
		meta := it.Ref
		for i, f := range it.Features {
			meta += map[bool]string{true: " · ", false: " "}[i == 0] + f.Ref
		}
		dot := col(statusColor(it.State)).Render("●")
		return a.zone(id, fit(bar+dot+" "+title+"  "+faint(fit(meta, metaW))+"  "+extra, inner))
	}

	var lines []string
	for n, it := range changes {
		var extra []string
		if it.ID == here {
			extra = append(extra, col(pal.passed).Render("Working on"))
			if it.Unsynced != "" {
				extra = append(extra, col(pal.waiting).Render("Not clean · "+it.Unsynced))
			} else {
				extra = append(extra, faint("Clean"))
			}
		}
		lines = append(lines, row(n, it, strings.Join(extra, "  ")))
	}
	if len(changes) == 0 {
		lines = append(lines, faint("  Nothing yet. Start a change to get going."))
	}
	yours := panel(heading("Your changes"), strings.Join(lines, "\n"), w)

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
	title := heading(a.words("Checks before a pull request"))
	lines = nil
	if shown == nil {
		lines = append(lines, faint("  No change is checked out on "+a.cfg.Machine+"."))
	} else {
		title += faint(" · " + shown.Title)
		for _, c := range shown.Checks {
			lines = append(lines, a.check(c))
			if c.Status == model.StatusFailed && c.Log != "" {
				log := strings.Split(strings.TrimRight(c.Log, "\n"), "\n")
				for _, l := range log[max(0, len(log)-5):] {
					lines = append(lines, col(pal.line).Render("     │ ")+faint(l))
				}
			}
		}
		if len(shown.Checks) == 0 {
			lines = append(lines, faint("  None."))
		}
	}
	checks := panel(title, strings.Join(lines, "\n"), w)

	lines = nil
	for n, it := range pulls {
		gate := ""
		for _, s := range p.Steps {
			if s.Kind == model.StepGate && s.ID == it.Gate {
				gate = s.Name
			}
		}
		extra := faint(gate)
		if it.Draft {
			extra += "  " + col(pal.waiting).Bold(true).Render("Draft")
		}
		lines = append(lines, row(len(changes)+n, it, extra))
	}
	if len(pulls) == 0 {
		lines = append(lines, faint("  None open."))
	}
	requests := panel(heading(a.words("Your pull requests")), strings.Join(lines, "\n"), w)

	buttons := flow([]string{
		a.button("new", "n", "New change", primary),
		a.act("switch", "⏎", "Switch to"),
		a.act("checks", "t", "Run checks"),
		a.act("open", "p", a.words("Submit pull request")),
		a.act("ready", "r", "Mark ready"),
		a.button("quit", "q", "Quit", plain),
	}, w)

	foot := col(pal.passed).Render("●") + faint(" The agent runs in "+a.agent+".")
	// Without room for the log beside, the latest thing in it is shown here.
	if a.logWidth() == 0 && len(a.log) > 0 {
		foot += "\n" + faint(ansi.Truncate("  "+a.words(a.log[len(a.log)-1].Text), w, "…"))
	}
	return strings.Join([]string{projects, "", local, yours, checks, requests, "", buttons, "", foot}, "\n")
}

// check is one line of the checks: what kind it is, its name and how it went.
func (a *app) check(c model.Check) string {
	kind, name := col(pal.approval).Render("A "), c.Name
	switch c.Kind {
	case model.KindSuite:
		kind, name = col(pal.suite).Render("T "), "make test-"+c.Name
	case model.KindReview:
		kind = col(pal.review).Render("AI")
	}
	mark := statusMark[c.Status]
	if c.Status == model.StatusRunning {
		mark = spinner[a.frame%len(spinner)]
	}
	status := col(statusColor(c.Status)).Render(fit(mark+" "+statusWord[c.Status], 9))
	return "  " + kind + " " + fit(name, 24) + " " + status + "  " + faint(c.Summary)
}

func (a *app) viewNew(w int) string {
	p := a.current()
	inner := w - 4
	head := func(field int, text, more string) string {
		if a.field == field {
			return accent(text) + faint(more)
		}
		return bold(text) + faint(more)
	}
	lines := []string{head(fieldTasks, "Tasks assigned to you", "  from GitHub · click one to put it in the change")}
	for i, t := range a.tasks {
		id := fmt.Sprintf("task:%d", i)
		bar := "  "
		switch {
		case a.field == fieldTasks && i == a.task:
			bar = col(brand).Render("▌ ")
		case a.hover == id:
			bar = col(pal.line).Render("▌ ")
		}
		lines = append(lines, a.zone(id, fit(bar+tick3(a.picked[t.ID])+" "+faint(fit(t.Ref, 6))+" "+fit(t.Title, max(20, inner*45/100))+"  "+faint(t.epic), inner)))
	}
	if len(a.tasks) == 0 {
		lines = append(lines, faint("  No tasks are assigned to you."))
	}
	lines = append(lines, "",
		head(fieldName, "Name", ""),
		a.box(fmt.Sprintf("field:%d", fieldName), a.field == fieldName, a.name, "Gift card balance", inner),
		faint("It keeps this name all the way to production, and becomes a branch on "+a.cfg.Machine+"."),
		"",
		head(fieldAbout, "Description", ""),
		a.box(fmt.Sprintf("field:%d", fieldAbout), a.field == fieldAbout, a.about, "What this change does, in a sentence or two.", inner),
	)
	return panel(heading("New change")+faint(" in "+p.Name), strings.Join(lines, "\n"), w) + "\n\n" +
		a.button("new.start", "", "Start the change", primary) + " " + a.button("cancel", "esc", "Cancel", plain) +
		faint("   tab next · space picks a task · ⏎ on the description starts it")
}

func (a *app) viewOpen(w int) string {
	it := a.opening
	inner := w - 4
	what := bold(it.Title) + faint("  "+it.Ref)
	for i, f := range it.Features {
		what += faint(map[bool]string{true: "  closes ", false: " "}[i == 0] + f.Ref)
	}
	lines := []string{what, ""}
	choice := func(id string, on bool, title, text string) {
		dot := faint("○ ")
		switch {
		case on:
			dot, title = accent("● "), bold(title)
		case a.hover == id:
			dot = col(pal.ink).Render("○ ")
		}
		lines = append(lines, a.zone(id, fit(dot+title, inner)+"\n"+fit("  "+faint(text), inner)), "")
	}
	choice("open.ready", !a.draft, "Ready to merge", "It is merged by itself as soon as everything in the next gate is met.")
	choice("open.draft", a.draft, "Draft", a.words("It stays in Sprintless: tested and previewed, and a pull request on GitHub once you mark it ready."))
	if it.Unsynced != "" {
		lines = append(lines, col(pal.waiting).Render(a.cfg.Machine+" is not clean: "+it.Unsynced+"."), a.words("Only what is committed goes into the pull request."), "")
	}
	return panel(heading(a.words("Submit pull request")), strings.Join(lines[:len(lines)-1], "\n"), w) + "\n\n" +
		a.button("open.confirm", "⏎", a.words("Submit the pull request"), primary) + " " + a.button("cancel", "esc", "Cancel", plain)
}

func (a *app) viewFolder(w int) string {
	p := a.current()
	inner := w - 4
	lines := []string{
		faint("Type a path, or click your way through the folders."),
		a.box("field:0", true, a.path, "", inner),
		a.button("folder.up", "←", "Up", plain) + " " + a.button("folder.home", "", "Home", plain) + faint("   Folders in ") + agent.ShortPath(a.base),
	}
	// As many folders as there is room for, around the one the keys are on.
	const room = 8
	first := max(0, min(a.pick-room/2, len(a.entries)-room))
	if first > 0 {
		lines = append(lines, faint(fmt.Sprintf("    ↑ %d more", first)))
	}
	for i := first; i < min(len(a.entries), first+room); i++ {
		id := fmt.Sprintf("entry:%d", i)
		e := a.entries[i]
		bar, name := "  ", e.name+"/"
		switch {
		case i == a.pick:
			bar, name = col(brand).Render("▌ "), bold(name)
		case a.hover == id:
			bar = col(pal.line).Render("▌ ")
		}
		if e.repo {
			name += faint("  git repository")
		}
		lines = append(lines, a.zone(id, fit(bar+col(pal.waiting).Render("▸ ")+name, inner)))
	}
	if left := len(a.entries) - first - room; left > 0 {
		lines = append(lines, faint(fmt.Sprintf("    ↓ %d more", left)))
	}
	if len(a.entries) == 0 {
		lines = append(lines, faint("  No folders here. What you typed is made when it is needed."))
	}

	// What picking this folder comes to.
	to := bold(agent.ShortPath(a.place.Dir))
	var verdict string
	switch {
	case a.placeErr != nil:
		verdict = col(pal.failed).Render("✗ " + a.placeErr.Error())
	case a.place.How == agent.PlaceSame:
		verdict = faint("● "+p.Name+" is kept in ") + to + faint(" now.")
	case a.place.How == agent.PlaceMove:
		verdict = col(pal.running).Render("→ ") + p.Name + " is moved from " + agent.ShortPath(a.place.From) + " to " + to + "."
	case a.place.How == agent.PlaceAdopt:
		verdict = col(pal.passed).Render("✓ ") + p.Name + " is there already, in " + to + ". That folder is used."
	default:
		verdict = col(pal.passed).Render("✓ ") + p.Name + " is fetched into " + to + " when you work on its first change."
	}
	also := "Keep projects that have no folder yet here too"
	if a.placeErr == nil {
		also += faint(", in " + agent.ShortPath(filepath.Dir(a.place.Dir)))
	}
	lines = append(lines, "", ansi.Wrap(verdict, inner, ""), a.zone("folder.also", fit(tick3(a.alsoNew)+" "+also, inner)))
	return panel(heading("Folder for "+p.Name), strings.Join(lines, "\n"), w) + "\n\n" +
		a.button("folder.use", "⏎", "Use this folder", primary) + " " + a.button("cancel", "esc", "Cancel", plain) +
		faint("   ↑↓ and tab open a folder in the list")
}
