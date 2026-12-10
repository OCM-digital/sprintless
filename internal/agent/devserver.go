package agent

import (
	"errors"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
)

// devServer is a project's local server running on this machine: make up in
// the project's folder, started because the developer asked for it on the
// website.
type devServer struct {
	cmd     *exec.Cmd
	turn    int // the time it was asked for that started it
	done    chan struct{}
	out     *tail
	stopped bool // stopped because the developer asked, not by itself
}

func (d *devServer) exited() bool {
	select {
	case <-d.done:
		return true
	default:
		return false
	}
}

// stop ends make up and everything it started, gently first.
func (d *devServer) stop() {
	if d.exited() {
		return
	}
	d.stopped = true
	syscall.Kill(-d.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-d.done:
	case <-time.After(10 * time.Second):
		syscall.Kill(-d.cmd.Process.Pid, syscall.SIGKILL)
		<-d.done
	}
}

// tail keeps the end of what a command prints.
type tail struct {
	mu   sync.Mutex
	data []byte
}

const tailKept = 16_000

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if len(t.data) > tailKept {
		t.data = t.data[len(t.data)-tailKept:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.ToValidUTF8(strings.TrimSpace(string(t.data)), "")
}

// lastLine is the last thing a command printed, for saying why it stopped.
// What make itself adds, such as "make: *** [up] Error 1", says less than
// the line before it.
func (t *tail) lastLine() string {
	lines := strings.Split(t.String(), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" && !strings.HasPrefix(line, "make: ") && !strings.HasPrefix(line, "make[") {
			return line
		}
	}
	return ""
}

// devServer starts or stops the project's local server as the website asks,
// and tells the server how it is.
func (a *Agent) devServer(p model.ProjectView, ws Workspace) {
	if a.servers == nil {
		a.servers = map[string]*devServer{}
	}
	want := p.DevServers[a.Config.Machine]
	srv := a.servers[p.ID]
	running := srv != nil && !srv.exited()
	switch {
	case want.Wanted && !running && (srv == nil || srv.turn != want.Turn):
		if !ws.Exists() {
			a.reportDevServer(p, false, "There is no folder for "+p.Name+" on "+a.Config.Machine+" yet. Start a change in it first.", "")
			return
		}
		srv = &devServer{turn: want.Turn, done: make(chan struct{}), out: &tail{}}
		srv.cmd = exec.Command("make", "-C", ws.Dir, "--no-print-directory", "up")
		srv.cmd.Stdout, srv.cmd.Stderr = srv.out, srv.out
		// Its own process group, so stopping it stops what it started too.
		srv.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := srv.cmd.Start(); err != nil {
			problem := "make up could not be started: " + err.Error()
			if errors.Is(err, exec.ErrNotFound) {
				problem = Trouble{Lacks: "make, which every project is run with", Fix: "Start sprintless again on that machine and it installs it, or says how."}.Text(a.Config.Machine)
			}
			a.reportDevServer(p, false, problem, "")
			return
		}
		go func() {
			srv.cmd.Wait()
			close(srv.done)
		}()
		a.servers[p.ID] = srv
		a.say("%s: started make up in %s", p.Name, ws.Dir)
	case !want.Wanted && running:
		srv.stop()
		a.say("%s: stopped make up", p.Name)
	}

	// What it is now, said again whenever the server has it otherwise.
	now, problem, log := false, "", ""
	if srv != nil {
		now, log = !srv.exited(), srv.out.String()
		if !now && !srv.stopped {
			problem = "make up stopped by itself"
			if trouble, ok := diagnose(log); ok {
				// Not the website that failed: the machine is what kept it from running.
				problem = trouble.Text(a.Config.Machine)
			} else if last := srv.out.lastLine(); last != "" {
				problem += ": " + last
			}
		}
	}
	if now != want.Running || problem != want.Problem {
		a.reportDevServer(p, now, problem, log)
	}
}

func (a *Agent) reportDevServer(p model.ProjectView, running bool, problem, log string) {
	if _, err := a.Client.DevServer(p.ID, a.Config.Machine, a.Config.User, running, problem, log); err != nil {
		a.say("%s: could not tell the server about the local server: %v", p.Name, err)
	}
}

// stopDevServers stops every local server this tool started.
func (a *Agent) stopDevServers() {
	for id, srv := range a.servers {
		if !srv.exited() {
			srv.stop()
			a.say("%s: stopped make up", id)
		}
	}
}
