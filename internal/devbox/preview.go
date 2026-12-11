package devbox

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/OCM-digital/sprintless/internal/link"
	"github.com/OCM-digital/sprintless/internal/model"
)

// Previews keeps a running copy of every change that has been submitted and
// is not merged yet, for whoever is to look at it before it goes on: a
// container each, made from the image development environments are made
// from. The sprintless tool in the container fetches the change's branch,
// installs what the project needs with make setup and runs the website with
// make up, from zero, the way any machine runs a project.
//
// A preview follows its change: a new commit starts it again on that commit,
// and it is removed when the change is merged or taken back. One that nobody
// has looked at for a while is put to sleep, and woken by the next who asks
// for it. Only so many run at a time; the ones looked at longest ago sleep.
//
// The projects of one repository share a volume, so the tools and packages
// one preview installed are there for the next.
type Previews struct {
	// Boxes is where Docker, the image and the tool come from.
	Boxes *Manager
	// Wanted returns the changes that are to be shown running.
	Wanted func() []model.Preview
	// Head returns the commit a branch of a project is at.
	Head func(project, branch string) (string, error)
	// Remote returns where git fetches a project from, and what git needs in
	// its environment to be let in.
	Remote func(project string) (address string, env []string, err error)
	// Secrets returns the secrets a project's previews run with, as a .env file.
	Secrets func(project string) (string, error)
	// Idle is how long a preview runs without anyone looking at it, and Max
	// how many run at a time.
	Idle time.Duration
	Max  int
	// MaxSet returns how many an administrator has said run at a time, or 0
	// when nobody has said and Max holds. Nil, Max holds.
	MaxSet func() int
	// What a preview may use of the host, as Docker writes it. Empty is no limit.
	Memory, CPUs string
	// Shots is the folder the latest picture of each project's website is
	// kept in, taken when a preview of it first answers. Empty, none is taken.
	Shots string
	Log   func(format string, args ...any)

	shooting sync.Mutex // one picture is taken at a time
	mu       sync.Mutex
	wanted   map[string]model.Preview
	seen     map[string]time.Time     // when each was last looked at
	asleep   map[string]bool          // put to sleep, until someone asks for it
	gaveUp   map[string]string        // what could not be started, so it is not tried over and over
	again    map[string]bool          // asked to be started again
	up       map[string]string        // the container whose website has answered
	now      map[string]PreviewStatus // how each is, as last seen
	swept    time.Time
	kick     chan struct{}
}

// The states of a preview.
const (
	PreviewStarting = "starting" // the container is there; the website does not answer yet
	PreviewRunning  = "running"
	PreviewFailed   = "failed" // it could not be started, or make up stopped by itself
	PreviewAsleep   = "asleep" // stopped until someone asks for it
)

// Limit returns how many previews run at a time: what an administrator has
// said, or else what the server was started with, or else four.
func (p *Previews) Limit() int {
	if p.MaxSet != nil {
		if n := p.MaxSet(); n > 0 {
			return n
		}
	}
	if p.Max > 0 {
		return p.Max
	}
	return 4
}

// PreviewStatus is how the preview of a change is.
type PreviewStatus struct {
	State  string `json:"state"`
	Commit string `json:"commit,omitempty"` // the commit it runs, or is being started on
	// Why it does not run, or what it is doing while it starts.
	Problem string `json:"problem,omitempty"`
	Doing   string `json:"doing,omitempty"`
	// The end of what it printed, and where the server reaches it.
	Log     string `json:"-"`
	Address string `json:"-"`
}

func previewKey(project, item string) string { return project + "/" + item }

func (p *Previews) logf(format string, args ...any) {
	if p.Log != nil {
		p.Log(format, args...)
	}
}

func (p *Previews) init() {
	if p.wanted == nil {
		p.wanted, p.seen, p.asleep = map[string]model.Preview{}, map[string]time.Time{}, map[string]bool{}
		p.gaveUp, p.again, p.up, p.now = map[string]string{}, map[string]bool{}, map[string]string{}, map[string]PreviewStatus{}
		p.kick = make(chan struct{}, 1)
	}
	if p.Idle <= 0 {
		p.Idle = 3 * time.Hour
	}
	if p.Max <= 0 {
		p.Max = 4
	}
}

// Run keeps the previews as they should be until ctx is done, looking every
// so often and at once when someone asks for one that sleeps.
func (p *Previews) Run(ctx context.Context, every time.Duration) {
	p.mu.Lock()
	p.init()
	p.mu.Unlock()
	told := false
	for {
		if p.Boxes.Available() {
			p.reconcile(ctx)
		} else if !told && len(p.Wanted()) > 0 {
			told = true
			p.logf("Changes cannot be shown running on this server: it has no Docker to run them in")
		}
		// One that is being started is looked at often, so whoever waits
		// for it sees how far it has got and gets it when it is there.
		wait := every
		p.mu.Lock()
		for _, status := range p.now {
			if status.State == PreviewStarting {
				wait = min(every, 3*time.Second)
			}
		}
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		case <-p.kick:
		}
	}
}

// Status returns how the preview of a change is: one that is submitted and
// not merged. One the server has not got to yet is looked at now.
func (p *Previews) Status(project, item string) PreviewStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.init()
	k := previewKey(project, item)
	if _, known := p.wanted[k]; !known {
		p.wake()
	}
	status, known := p.now[k]
	if !known {
		status = PreviewStatus{State: PreviewStarting}
	}
	return status
}

// Touch says that someone is looking at a preview now. One that sleeps is
// woken.
func (p *Previews) Touch(project, item string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.init()
	k := previewKey(project, item)
	p.seen[k] = time.Now()
	if p.asleep[k] {
		delete(p.asleep, k)
		p.now[k] = PreviewStatus{State: PreviewStarting, Doing: "Waking up"}
		p.wake()
	}
}

// Restart starts a preview again that failed, on the same commit.
func (p *Previews) Restart(project, item string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.init()
	k := previewKey(project, item)
	p.seen[k] = time.Now()
	delete(p.asleep, k)
	delete(p.gaveUp, k)
	p.again[k] = true
	p.now[k] = PreviewStatus{State: PreviewStarting, Doing: "Starting again"}
	p.wake()
}

// wake has Run look now. The caller holds the lock.
func (p *Previews) wake() {
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

func (p *Previews) set(k string, s PreviewStatus) {
	p.mu.Lock()
	p.now[k] = s
	p.mu.Unlock()
}

// container is a preview's container, as Docker lists it.
type container struct {
	id, name string
	running  bool
	print    string // what it was made from
	commit   string
	address  string // where it is asked, on this machine
}

var publishedPort = regexp.MustCompile(`127\.0\.0\.1:(\d+)->` + link.PreviewPort + `/tcp`)

// containers returns the containers of previews this server has made, by
// project and change.
func (p *Previews) containers(ctx context.Context) (map[string]container, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := docker(ctx, nil, "ps", "--all", "--no-trunc",
		"--filter", "label=sprintless.org="+p.Boxes.Org, "--filter", "label=sprintless.preview",
		"--format", `{{.ID}}|{{.Names}}|{{.State}}|{{.Label "sprintless.preview"}}|{{.Label "sprintless.print"}}|{{.Label "sprintless.commit"}}|{{.Ports}}`)
	if err != nil {
		return nil, err
	}
	have := map[string]container{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "|", 7)
		if len(f) < 7 {
			continue
		}
		c := container{id: f[0], name: f[1], running: f[2] == "running", print: f[4], commit: f[5]}
		if m := publishedPort.FindStringSubmatch(f[6]); m != nil {
			c.address = "127.0.0.1:" + m[1]
		}
		have[f[3]] = c
	}
	return have, nil
}

func (p *Previews) name(w model.Preview) string {
	return p.Boxes.name("preview-" + w.Project + "-" + w.Item)
}

// volume is where the previews of a project keep what they fetch and
// install. It outlives them, so the next one starts with it.
func (p *Previews) volume(project string) string {
	return p.Boxes.name("preview-"+project) + "-home"
}

// folder is what the folder of a change is called in its project's volume.
func folder(item string) string {
	return strings.Trim(notNameSafe.ReplaceAllString(item, "-"), "-.")
}

func (p *Previews) remove(ctx context.Context, c container) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if _, err := docker(ctx, nil, "rm", "--force", c.name); err != nil && !strings.Contains(err.Error(), "No such container") {
		p.logf("The preview's container %s could not be removed: %v", c.name, err)
	}
}

// print is what a preview is made from, as one line that changes when any
// of it does: the commit, the secrets, the tool and how containers are made.
func (p *Previews) print(w model.Preview, head string) string {
	m := p.Boxes
	sum := ""
	if m.Tool != nil {
		_, sum, _ = m.Tool()
	}
	image := sha256.Sum256(dockerfile)
	made := sha256.Sum256([]byte(strings.Join([]string{
		head, fmt.Sprint(w.Secrets), w.Branch, sum, m.Image, hex.EncodeToString(image[:6]), m.Network, m.Git, p.Memory, p.CPUs,
	}, "\n")))
	return hex.EncodeToString(made[:8])
}

// reconcile makes what runs match what should: it removes the previews of
// changes that are gone, starts the ones that are missing or behind their
// branch, and puts the ones nobody looks at to sleep.
func (p *Previews) reconcile(ctx context.Context) {
	wants := p.Wanted()
	have, err := p.containers(ctx)
	if err != nil {
		p.logf("The previews could not be looked at: %v", err)
		return
	}
	byKey := map[string]model.Preview{}
	for _, w := range wants {
		byKey[previewKey(w.Project, w.Item)] = w
	}
	gone := false
	for k, c := range have {
		if _, ok := byKey[k]; !ok {
			p.remove(ctx, c)
			p.logf("Removed the preview of %s: the change is merged or taken back", k)
			delete(have, k)
			gone = true
		}
	}
	p.mu.Lock()
	for k := range p.wanted {
		if _, ok := byKey[k]; !ok {
			gone = true
			for _, m := range []map[string]bool{p.asleep, p.again} {
				delete(m, k)
			}
			delete(p.seen, k)
			delete(p.gaveUp, k)
			delete(p.up, k)
			delete(p.now, k)
		}
	}
	for k, w := range byKey {
		// A change that is submitted gets its preview at once.
		if _, ok := p.seen[k]; !ok {
			p.seen[k] = time.Now()
		}
		// Once it is approved nobody needs to look at it: it sleeps, and
		// wakes when someone opens it all the same.
		if was, known := p.wanted[k]; w.Approved && (!known || !was.Approved) && !p.asleep[k] {
			p.asleep[k] = true
			p.logf("Put the preview of %q in %s to sleep: the change is approved", w.Title, w.Project)
		}
	}
	p.wanted = byKey
	seen := make(map[string]time.Time, len(p.seen))
	for k, at := range p.seen {
		seen[k] = at
	}
	sweep := gone || time.Since(p.swept) > time.Hour
	if sweep {
		p.swept = time.Now()
	}
	p.mu.Unlock()
	if sweep {
		p.sweep(ctx, wants)
	}

	// The ones looked at last come first, so they are the ones that run when
	// there is not room for all.
	slices.SortStableFunc(wants, func(a, b model.Preview) int {
		return seen[previewKey(b.Project, b.Item)].Compare(seen[previewKey(a.Project, a.Item)])
	})
	running := 0
	for _, w := range wants {
		if ctx.Err() != nil {
			return
		}
		k := previewKey(w.Project, w.Item)
		c, exists := have[k]
		p.mu.Lock()
		asleep, again := p.asleep[k], p.again[k]
		delete(p.again, k)
		// Someone may have asked for it since the list was made.
		last := p.seen[k]
		p.mu.Unlock()
		if again && exists {
			p.remove(ctx, c)
			exists = false
		}
		why := ""
		switch {
		case asleep:
		case time.Since(last) > p.Idle:
			why = fmt.Sprintf("nobody has looked at it for %s", p.Idle)
		case running >= p.Limit():
			why = fmt.Sprintf("%d others were looked at later, and no more run at a time", p.Limit())
		}
		if asleep || why != "" {
			if exists {
				p.remove(ctx, c)
			}
			if why != "" {
				p.logf("Put the preview of %q in %s to sleep: %s", w.Title, w.Project, why)
			}
			p.mu.Lock()
			p.asleep[k] = true
			delete(p.up, k)
			p.now[k] = PreviewStatus{State: PreviewAsleep, Commit: c.commit}
			p.mu.Unlock()
			continue
		}
		head, err := p.Head(w.Project, w.Branch)
		if err != nil || head == "" {
			// GitHub does not say right now: what runs stays as it is.
			if exists && c.running {
				running++
				p.set(k, p.statusOf(ctx, k, c))
			} else if !exists {
				p.set(k, PreviewStatus{State: PreviewFailed, Problem: fmt.Sprintf("The branch %s could not be found on GitHub.", w.Branch)})
			}
			continue
		}
		print := p.print(w, head)
		switch {
		case !exists || c.print != print:
			p.mu.Lock()
			tried := p.gaveUp[k] == print
			p.mu.Unlock()
			if tried {
				continue
			}
			if exists {
				p.remove(ctx, c)
			}
			running++
			p.mu.Lock()
			delete(p.up, k)
			p.now[k] = PreviewStatus{State: PreviewStarting, Commit: head, Doing: "Making its container"}
			p.mu.Unlock()
			if err := p.start(ctx, w, head, print); err != nil {
				running--
				p.logf("The preview of %q in %s could not be started: %v", w.Title, w.Project, err)
				p.mu.Lock()
				p.gaveUp[k] = print
				p.now[k] = PreviewStatus{State: PreviewFailed, Commit: head, Problem: err.Error()}
				p.mu.Unlock()
				continue
			}
			p.logf("Started the preview of %q in %s on the commit %.7s, in the container %s", w.Title, w.Project, head, p.name(w))
		case c.running:
			running++
			p.set(k, p.statusOf(ctx, k, c))
		default:
			p.set(k, p.statusOf(ctx, k, c))
		}
	}
}

// What a preview is asked with to see whether its website answers.
var probe = &http.Client{
	Timeout:       3 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// statusOf tells how a preview whose container is there is.
func (p *Previews) statusOf(ctx context.Context, k string, c container) PreviewStatus {
	s := PreviewStatus{State: PreviewStarting, Commit: c.commit, Address: c.address}
	if !c.running {
		s.State, s.Address = PreviewFailed, ""
		s.Log = p.logs(ctx, c.name, 60)
		s.Problem = "It stopped by itself."
		if last := lastLine(s.Log); last != "" {
			s.Problem = last
		}
		return s
	}
	p.mu.Lock()
	answered := p.up[k] == c.id
	p.mu.Unlock()
	if !answered && c.address != "" {
		if res, err := probe.Get("http://" + c.address + "/"); err == nil {
			res.Body.Close()
			answered = true
			p.mu.Lock()
			p.up[k] = c.id
			p.mu.Unlock()
			// The project's picture is the website as it runs here now.
			if project, _, ok := strings.Cut(k, "/"); ok && p.Shots != "" {
				go p.shoot(context.WithoutCancel(ctx), project, c)
			}
		}
	}
	if answered {
		s.State = PreviewRunning
		return s
	}
	s.Log = p.logs(ctx, c.name, 20)
	s.Doing = lastLine(s.Log)
	return s
}

func (p *Previews) logs(ctx context.Context, name string, lines int) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, _ := docker(ctx, nil, "logs", "--tail", fmt.Sprint(lines), name)
	return strings.ToValidUTF8(out, "")
}

// lastLine is the last thing that was printed, without what make itself
// adds, which says less than the line before it.
func lastLine(log string) string {
	lines := strings.Split(log, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" && !strings.HasPrefix(line, "make: ") && !strings.HasPrefix(line, "make[") {
			if len(line) > 300 {
				line = line[:300] + "…"
			}
			return line
		}
	}
	return ""
}

// start makes the container of a preview and puts the change's code in it.
func (p *Previews) start(ctx context.Context, w model.Preview, head, print string) error {
	m := p.Boxes
	if m.Tool == nil {
		return errors.New("this server has no sprintless tool to put in the container")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	tool, _, err := m.Tool()
	if err != nil {
		return fmt.Errorf("the sprintless tool for the container: %w", err)
	}
	image, err := m.image(ctx)
	if err != nil {
		return err
	}
	// Where the tool in the container fetches the code from. Where
	// something stands in for GitHub, the containers are told where it is.
	remote, gitEnv := m.Git+w.Repo+".git", []string(nil)
	if m.Git == "" {
		if p.Remote == nil {
			return errors.New("this server has nowhere to fetch the code from")
		}
		if remote, gitEnv, err = p.Remote(w.Project); err != nil {
			return fmt.Errorf("GitHub did not let the server in to %s: %w", w.Repo, err)
		}
	}
	secrets := ""
	if p.Secrets != nil {
		if secrets, err = p.Secrets(w.Project); err != nil {
			return err
		}
	}
	nonce := make([]byte, 8)
	rand.Read(nonce)
	name := p.name(w)
	args := []string{
		"run", "--detach", "--init", "--name", name, "--hostname", "preview", "--pids-limit", "4096",
		"--label", "sprintless.org=" + m.Org, "--label", "sprintless.preview=" + previewKey(w.Project, w.Item),
		"--label", "sprintless.print=" + print, "--label", "sprintless.commit=" + head,
		// What the project's previews fetch and install, kept between them.
		"--volume", p.volume(w.Project) + ":/home/dev",
		"--volume", tool + ":/usr/local/bin/sprintless:ro",
		// Asked on this machine only: the server passes on what comes in
		// under the preview's name.
		"--publish", "127.0.0.1::" + link.PreviewPort,
		"--env", "PORT=3000",
		"--env", link.PreviewDirEnv + "=/home/dev/previews/" + folder(w.Item),
		"--env", link.PreviewStartEnv + "=" + hex.EncodeToString(nonce),
	}
	if m.Network != "" {
		args = append(args, "--network", m.Network)
	}
	if p.Memory != "" {
		args = append(args, "--memory", p.Memory)
	}
	if p.CPUs != "" {
		args = append(args, "--cpus", p.CPUs)
	}
	args = append(args, image, "sprintless", "preview")
	// One left behind by a start that was cut short.
	docker(ctx, nil, "rm", "--force", name)
	if _, err := docker(ctx, nil, args...); err != nil {
		return err
	}
	// The code is fetched by a command of its own, which alone is handed
	// what lets git in and the secrets. They are named here and given in
	// this command's environment, so they are in no list of what runs.
	env := append([]string{
		link.PreviewRemoteEnv + "=" + remote, link.PreviewBranchEnv + "=" + w.Branch,
		link.PreviewSecretsEnv + "=" + secrets, link.PreviewSecretsNameEnv + "=" + w.Environment,
	}, gitEnv...)
	fetch := []string{"exec"}
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		fetch = append(fetch, "--env", name)
	}
	cmd := exec.CommandContext(ctx, "docker", append(fetch, name, "sprintless", "preview", "fetch")...)
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		docker(ctx, nil, "rm", "--force", name)
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return fmt.Errorf("the branch %s could not be fetched: %s", w.Branch, strings.Join(lines[max(0, len(lines)-3):], " / "))
	}
	return nil
}

// sweep removes the folders of changes that are gone from the volumes of
// their projects. What the projects installed stays, for the next preview.
func (p *Previews) sweep(ctx context.Context, wants []model.Preview) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	prefix := p.Boxes.name("preview-")
	out, err := docker(ctx, nil, "volume", "ls", "--quiet", "--filter", "name="+prefix)
	if err != nil || out == "" {
		return
	}
	keep := map[string][]string{}
	for _, w := range wants {
		keep[p.volume(w.Project)] = append(keep[p.volume(w.Project)], folder(w.Item))
	}
	image, err := p.Boxes.image(ctx)
	if err != nil {
		return
	}
	for _, volume := range strings.Fields(out) {
		if !strings.HasPrefix(volume, prefix) || !strings.HasSuffix(volume, "-home") {
			continue
		}
		at := []string{"run", "--rm", "--volume", volume + ":/home/dev", "--workdir", "/home/dev", image}
		listed, err := docker(ctx, nil, append(at, "sh", "-c", "ls -1 previews 2>/dev/null || true")...)
		if err != nil {
			continue
		}
		var gone []string
		for _, dir := range strings.Fields(listed) {
			if dir == folder(dir) && !slices.Contains(keep[volume], dir) {
				gone = append(gone, "previews/"+dir)
			}
		}
		if len(gone) == 0 {
			continue
		}
		if _, err := docker(ctx, nil, append(append(at, "rm", "-rf", "--"), gone...)...); err != nil {
			p.logf("What gone previews left in %s could not be removed: %v", volume, err)
		}
	}
}
