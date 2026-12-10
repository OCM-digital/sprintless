// Package devbox keeps development environments on the Sprintless server: a
// Docker container per developer, for someone who would rather not develop on
// a machine of their own, or has none at hand.
//
// A container is a machine like any other to the rest of Sprintless. The
// sprintless tool runs inside it, the same one developers install, and does
// there what it does on a laptop: fetches the projects, switches to the
// change being worked on, runs make up and the checks, and answers
// Sprintless Coder. It reaches the server through a socket the server shares
// with it, so nothing in the container listens on the server's network.
//
// What the developer makes there is kept in a volume, which stays when the
// container is stopped or made again.
package devbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed Dockerfile
var dockerfile []byte

//go:embed start.sh
var startScript string

// Socket is the name of the socket the server listens on in RunDir.
const Socket = "server.sock"

// Manager starts and stops the containers.
type Manager struct {
	// Org is the organization the server serves. It is part of what the
	// containers are called, so two servers on one host keep theirs apart.
	Org string
	// RunDir is the folder with the socket the server listens on. It is
	// shared with every container.
	RunDir string
	// Image, when set, is used in place of the image that comes with
	// Sprintless, which is built the first time it is needed.
	Image string
	// Network, when set, is the Docker network the containers are put on.
	Network string
	// Git is what the tool in a container puts before owner/name.git to
	// fetch a repository. Empty is GitHub over HTTPS, let in by the server.
	Git string
	// What a container may use of the host: memory, as Docker writes it
	// ("4g"), and processors ("2"). Empty is no limit.
	Memory, CPUs string
	// Tool returns the sprintless tool to put in the containers, and which
	// build it is. The server sets it.
	Tool func() (path, sum string, err error)
	Log  func(format string, args ...any)

	mu     sync.Mutex
	states map[string]Status // per machine, while something is being done to it
	build  sync.Mutex        // one image is built at a time
}

// Status is how a developer's environment on the server is.
type Status struct {
	// none: there is no container. starting: it is being made, which takes
	// minutes the first time. running, stopped, or failed with the Problem.
	State   string `json:"state"`
	Problem string `json:"problem,omitempty"`
}

func (m *Manager) logf(format string, args ...any) {
	if m.Log != nil {
		m.Log(format, args...)
	}
}

func docker(ctx context.Context, stdin []byte, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		lines := strings.Split(text, "\n")
		return text, fmt.Errorf("docker %s: %s", args[0], strings.Join(lines[max(0, len(lines)-4):], " / "))
	}
	return text, nil
}

// Available reports whether this server can keep containers: Docker is
// installed and answers.
func (m *Manager) Available() bool {
	if m == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := docker(ctx, nil, "version", "--format", "{{.Server.Version}}")
	return err == nil
}

var notNameSafe = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

// name is what the container of a machine is called in Docker.
func (m *Manager) name(machine string) string {
	return "sprintless-" + strings.Trim(notNameSafe.ReplaceAllString(m.Org+"-"+machine, "-"), "-.")
}

// Status returns how the environment called machine is.
func (m *Manager) Status(machine string) Status {
	m.mu.Lock()
	doing, busy := m.states[machine]
	m.mu.Unlock()
	if busy && doing.State == "starting" {
		return doing
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := docker(ctx, nil, "inspect", "--format", "{{.State.Running}}", m.name(machine))
	switch {
	case err != nil && busy:
		return doing // failed, with why
	case err != nil:
		return Status{State: "none"}
	case out == "true":
		return Status{State: "running"}
	}
	return Status{State: "stopped"}
}

func (m *Manager) set(machine string, s Status) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.states == nil {
		m.states = map[string]Status{}
	}
	if s.State == "" {
		delete(m.states, machine)
		return
	}
	m.states[machine] = s
}

// Box is what a container is made for.
type Box struct {
	Machine string // what the environment is called among the developer's machines
	Person  string
	// Token says to the server that the tool in the container acts as the
	// person. Empty on a server nobody signs in to.
	Token string
}

// Start makes the environment and starts it, or starts the one that is
// there. It returns at once: making it takes a while, and Status tells how
// it goes.
func (m *Manager) Start(b Box) {
	m.mu.Lock()
	if m.states[b.Machine].State == "starting" {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	m.set(b.Machine, Status{State: "starting"})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if err := m.start(ctx, b); err != nil {
			m.logf("The development environment %s of %s could not be started: %v", b.Machine, b.Person, err)
			m.set(b.Machine, Status{State: "failed", Problem: err.Error()})
			return
		}
		m.logf("The development environment %s of %s runs in the container %s", b.Machine, b.Person, m.name(b.Machine))
		m.set(b.Machine, Status{})
	}()
}

// image returns the image containers are made from, building the one that
// comes with Sprintless when it is not there.
func (m *Manager) image(ctx context.Context) (string, error) {
	if m.Image != "" {
		return m.Image, nil
	}
	sum := sha256.Sum256(dockerfile)
	tag := "sprintless-dev:" + hex.EncodeToString(sum[:6])
	m.build.Lock()
	defer m.build.Unlock()
	if _, err := docker(ctx, nil, "image", "inspect", "--format", "{{.Id}}", tag); err == nil {
		return tag, nil
	}
	m.logf("Building the image development environments are made from, %s. This takes a few minutes the first time", tag)
	if _, err := docker(ctx, dockerfile, "build", "--quiet", "--tag", tag, "-"); err != nil {
		return "", fmt.Errorf("the image could not be built: %w", err)
	}
	return tag, nil
}

func (m *Manager) start(ctx context.Context, b Box) error {
	if m.Tool == nil {
		return errors.New("this server has no sprintless tool to put in the container")
	}
	tool, sum, err := m.Tool()
	if err != nil {
		return fmt.Errorf("the sprintless tool for the container: %w", err)
	}
	run, err := filepath.Abs(m.RunDir)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(run, Socket)); err != nil {
		return fmt.Errorf("the server's socket is not there: %w", err)
	}
	image, err := m.image(ctx)
	if err != nil {
		return err
	}
	name := m.name(b.Machine)
	// What the container was made from. When any of it has changed, such as
	// the tool after the server was updated, it is made again.
	made := sha256.Sum256([]byte(strings.Join([]string{sum, tool, image, run, m.Network, m.Git, m.Memory, m.CPUs, b.Person, startScript}, "\n")))
	from := hex.EncodeToString(made[:8])
	if out, err := docker(ctx, nil, "inspect", "--format", `{{.State.Running}} {{index .Config.Labels "sprintless.from"}}`, name); err == nil {
		running, was, _ := strings.Cut(out, " ")
		if was == from {
			if running == "true" {
				return nil
			}
			_, err := docker(ctx, nil, "start", name)
			return err
		}
		if _, err := docker(ctx, nil, "rm", "--force", name); err != nil {
			return err
		}
	}
	args := []string{
		"run", "--detach", "--init", "--name", name, "--hostname", "sprintless",
		"--restart", "unless-stopped", "--pids-limit", "4096",
		"--label", "sprintless.from=" + from, "--label", "sprintless.org=" + m.Org,
		// The developer's work, kept when the container is not.
		"--volume", name + "-home:/home/dev",
		"--volume", run + ":/run/sprintless",
		"--volume", tool + ":/usr/local/bin/sprintless:ro",
		"--env", "SPRINTLESS_SOCKET=/run/sprintless/" + Socket,
		"--env", "SPRINTLESS_MANAGED=1",
		"--env", "SPRINTLESS_MACHINE=" + b.Machine,
		"--env", "SPRINTLESS_USER=" + b.Person,
		"--env", "SPRINTLESS_GIT_FROM=" + m.git(),
	}
	if b.Token != "" {
		args = append(args, "--env", "SPRINTLESS_TOKEN="+b.Token)
	} else {
		args = append(args, "--env", "SPRINTLESS_AS="+b.Person)
	}
	if m.Network != "" {
		args = append(args, "--network", m.Network)
	}
	if m.Memory != "" {
		args = append(args, "--memory", m.Memory)
	}
	if m.CPUs != "" {
		args = append(args, "--cpus", m.CPUs)
	}
	args = append(args, image, "sh", "-c", startScript)
	_, err = docker(ctx, nil, args...)
	return err
}

func (m *Manager) git() string {
	if m.Git != "" {
		return m.Git
	}
	return "https://github.com/"
}

// Stop stops the environment and removes its container. What the developer
// made there stays in its volume, for the next time it is started.
func (m *Manager) Stop(machine string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	m.set(machine, Status{})
	if _, err := docker(ctx, nil, "rm", "--force", m.name(machine)); err != nil && !strings.Contains(err.Error(), "No such container") {
		return err
	}
	return nil
}

// Logs returns the end of what the container has printed, for telling why an
// environment that was started does not answer.
func (m *Manager) Logs(machine string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, _ := docker(ctx, nil, "logs", "--tail", "40", m.name(machine))
	return out
}
