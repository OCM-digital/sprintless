package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// How long a website gets to answer after make up, started from zero.
const answersIn = 3 * time.Minute

// FromZero finds out whether a project works on a machine that has never
// seen it: what is committed is put in an empty folder, with nothing a
// developer's machine happened to have installed, and there it is set up
// with make setup, packaged with make package, filled with test data with
// make seed when it has that, and started with make up, which has to answer. It writes what it does, and what the commands print,
// to out. Only the .env Sprintless wrote comes along, since that is not in
// the repository on purpose.
func FromZero(ctx context.Context, dir string, out io.Writer) error {
	if !hasMake() {
		return errors.New(noMake.Text(""))
	}
	tmp, err := os.MkdirTemp("", "sprintless-from-zero-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	copy := filepath.Join(tmp, "copy")
	git := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		cmd.Stdout, cmd.Stderr = out, out
		return cmd.Run()
	}
	git("worktree", "prune")
	fmt.Fprintln(out, "→ A fresh copy of what is committed, in an empty folder")
	if err := git("worktree", "add", "--quiet", "--detach", copy, "HEAD"); err != nil {
		return fmt.Errorf("a fresh copy could not be made: %w", err)
	}
	defer func() {
		// The folder goes whatever happened, and git forgets it.
		exec.Command("git", "-C", dir, "worktree", "remove", "--force", copy).Run()
		exec.Command("git", "-C", dir, "worktree", "prune").Run()
	}()
	if env, err := os.ReadFile(filepath.Join(dir, ".env")); err == nil {
		os.WriteFile(filepath.Join(copy, ".env"), env, 0o600)
	}
	if _, err := exec.LookPath("mise"); err == nil {
		trust := exec.CommandContext(ctx, "mise", "trust", "--quiet")
		trust.Dir = copy
		trust.Run()
	}
	for _, target := range []string{"setup", "package"} {
		if exec.CommandContext(ctx, "make", "-C", copy, "--dry-run", target).Run() != nil {
			return fmt.Errorf("the Makefile has no %s target, which every Sprintless project answers to", target)
		}
		fmt.Fprintf(out, "→ make %s\n", target)
		cmd := exec.CommandContext(ctx, "make", "-C", copy, "--no-print-directory", target)
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("make %s does not work on a fresh copy: %w", target, err)
		}
	}
	// The test data too, where the project has some: it has to go in on a
	// machine that has never seen the project, like the rest.
	if err := (Workspace{Dir: copy}).Seed(ctx, out); err != nil {
		return fmt.Errorf("%w, on a fresh copy", err)
	}
	return answers(ctx, copy, out)
}

// answers starts make up in a folder, on a port nothing else has, and waits
// for it to answer.
func answers(ctx context.Context, dir string, out io.Writer) error {
	if exec.CommandContext(ctx, "make", "-C", dir, "--dry-run", "up").Run() != nil {
		return errors.New("the Makefile has no up target, which every Sprintless project answers to")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	fmt.Fprintf(out, "→ make up, on port %d\n", port)
	up := exec.Command("make", "-C", dir, "--no-print-directory", "up")
	up.Env = append(os.Environ(), fmt.Sprintf("PORT=%d", port))
	up.Stdout, up.Stderr = out, out
	// Its own process group, so stopping it stops what it started too.
	up.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := up.Start(); err != nil {
		return fmt.Errorf("make up could not be started: %w", err)
	}
	gone := make(chan error, 1)
	go func() { gone <- up.Wait() }()
	defer func() {
		syscall.Kill(-up.Process.Pid, syscall.SIGTERM)
		select {
		case <-gone:
		case <-time.After(5 * time.Second):
			syscall.Kill(-up.Process.Pid, syscall.SIGKILL)
		}
	}()
	address := fmt.Sprintf("http://127.0.0.1:%d/", port)
	client := &http.Client{Timeout: 10 * time.Second}
	for until := time.Now().Add(answersIn); time.Now().Before(until); {
		select {
		case err := <-gone:
			gone <- err
			return fmt.Errorf("make up stopped by itself on a fresh copy, before it answered on port %d (PORT): %v", port, err)
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
		res, err := client.Get(address)
		if err != nil {
			continue
		}
		res.Body.Close()
		if res.StatusCode >= 500 {
			return fmt.Errorf("the website started on a fresh copy, but answered %s", res.Status)
		}
		fmt.Fprintf(out, "→ It answers: %s\n", res.Status)
		return nil
	}
	return fmt.Errorf("make up did not answer on port %d (PORT) within %s on a fresh copy", port, answersIn)
}
