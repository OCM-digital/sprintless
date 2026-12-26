package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
)

// Workspace is one project's folder on the developer's machine: a git
// repository with a Makefile.
type Workspace struct {
	Dir string
	// Machine is what the developer calls the machine the folder is on, for
	// saying what it lacks when something cannot run there.
	Machine string
}

func (w Workspace) git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = w.Dir
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return text, fmt.Errorf("git %s: %s", args[0], text)
	}
	return text, nil
}

// Exists reports whether the folder is there and is a git repository.
func (w Workspace) Exists() bool {
	_, err := os.Stat(filepath.Join(w.Dir, ".git"))
	return err == nil
}

// Clone fetches the project from GitHub into the folder. What comes before
// owner/name.git is the server's to say: git@github.com: unless something
// stands in for GitHub.
func (w Workspace) Clone(from, repo string) error {
	if err := os.MkdirAll(filepath.Dir(w.Dir), 0o755); err != nil {
		return err
	}
	out, err := exec.Command("git", "clone", "--quiet", from+repo+".git", w.Dir).CombinedOutput()
	if err != nil {
		return fmt.Errorf("could not fetch %s from GitHub: %s", repo, strings.TrimSpace(string(out)))
	}
	return nil
}

// Setup gets a freshly fetched project ready to run: its pinned tools are
// allowed, and `make setup` installs them and the dependencies.
func (w Workspace) Setup(ctx context.Context) error {
	// Without make nothing can be asked of the Makefile at all.
	if !hasMake() {
		return errors.New(noMake.Text(w.Machine))
	}
	if _, err := exec.LookPath("mise"); err == nil {
		trust := exec.CommandContext(ctx, "mise", "trust", "--quiet")
		trust.Dir = w.Dir
		trust.Run()
	}
	if exec.CommandContext(ctx, "make", "-C", w.Dir, "--dry-run", "setup").Run() != nil {
		// No setup target, so nothing to set up.
		os.WriteFile(w.setUpMark(), []byte(w.setupPrint()), 0o644)
		return nil
	}
	if out, err := exec.CommandContext(ctx, "make", "-C", w.Dir, "setup").CombinedOutput(); err != nil {
		if trouble, ok := diagnose(string(out)); ok {
			if trouble.Mise {
				return fmt.Errorf("make setup could not run. %s: %w", trouble.Text(w.Machine), ErrNoMise)
			}
			return fmt.Errorf("make setup could not run. %s", trouble.Text(w.Machine))
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return fmt.Errorf("make setup failed: %s", strings.Join(lines[max(0, len(lines)-5):], " / "))
	}
	if err := w.Seed(ctx, nil); err != nil {
		return err
	}
	// Remembered in the folder, so a project is set up once for what it
	// asks for and not at every start.
	os.WriteFile(w.setUpMark(), []byte(w.setupPrint()), 0o644)
	return nil
}

// Seed fills the project's environment in the folder with test data, with
// make seed, when the project has that command: it is the one part of the
// contract a project can do without. What it prints goes to out, when there
// is one. A project is seeded whenever it is set up, so make seed has to be
// safe to run again.
func (w Workspace) Seed(ctx context.Context, out io.Writer) error {
	if exec.CommandContext(ctx, "make", "-C", w.Dir, "--dry-run", "seed").Run() != nil {
		return nil
	}
	if out != nil {
		fmt.Fprintln(out, "→ make seed")
	}
	printed, err := exec.CommandContext(ctx, "make", "-C", w.Dir, "--no-print-directory", "seed").CombinedOutput()
	if out != nil {
		out.Write(printed)
	}
	if err != nil {
		if trouble, ok := diagnose(string(printed)); ok {
			return fmt.Errorf("make seed could not run. %s", trouble.Text(w.Machine))
		}
		lines := strings.Split(strings.TrimSpace(string(printed)), "\n")
		return fmt.Errorf("make seed failed: %s", strings.Join(lines[max(0, len(lines)-5):], " / "))
	}
	return nil
}

// The files in a project's folder that say which tools and packages it
// needs. When one of them changes, make setup has something new to install.
var setupFiles = []string{
	"Makefile", "mise.toml", ".mise.toml", ".tool-versions",
	"package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock",
	"go.mod", "go.sum", "Cargo.toml", "Cargo.lock",
	"pyproject.toml", "uv.lock", "poetry.lock", "requirements.txt",
	"Gemfile", "Gemfile.lock", "composer.json", "composer.lock",
}

// setupPrint is what make setup installs from, as one line that changes
// when any of it does.
func (w Workspace) setupPrint() string {
	sum := sha256.New()
	for _, name := range setupFiles {
		if data, err := os.ReadFile(filepath.Join(w.Dir, name)); err == nil {
			fmt.Fprintf(sum, "%s %d\n", name, len(data))
			sum.Write(data)
		}
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// setUpMark is the file that says make setup has run in the folder. It is
// kept with git's own files, so it is never committed.
func (w Workspace) setUpMark() string { return filepath.Join(w.Dir, ".git", "sprintless-setup") }

// IsSetUp reports whether make setup has run in the folder and gone well,
// for the tools and packages the folder asks for now.
func (w Workspace) IsSetUp() bool {
	was, err := os.ReadFile(w.setUpMark())
	return err == nil && string(was) == w.setupPrint()
}

// InitDemo makes the folder for a made-up project, which has no repository on
// GitHub: an empty git repository with a Makefile whose tests only say so.
func (w Workspace) InitDemo(name string, suites []string) error {
	if err := os.MkdirAll(w.Dir, 0o755); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s is a made-up project from the Sprintless demo. It has no repository on\n# GitHub, so these tests have nothing to test: each one only says so.\n", name)
	for _, s := range suites {
		fmt.Fprintf(&b, "\n.PHONY: test-%[1]s\ntest-%[1]s:\n\t@echo \"test-%[1]s: nothing to test in the demo project\"\n", s)
	}
	if err := os.WriteFile(filepath.Join(w.Dir, "Makefile"), []byte(b.String()), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main"},
		{"add", "Makefile"},
		// The developer may not have told git who they are yet.
		{"-c", "user.name=Sprintless", "-c", "user.email=sprintless@localhost", "commit", "--quiet", "-m", "Start of the demo project"},
	} {
		if _, err := w.git(args...); err != nil {
			return err
		}
	}
	return nil
}

// Branch returns the branch that is checked out.
func (w Workspace) Branch() (string, error) {
	return w.git("branch", "--show-current")
}

// Head returns the commit that is checked out.
func (w Workspace) Head() string {
	sha, _ := w.git("rev-parse", "HEAD")
	return sha
}

// changed returns how many files differ from the last commit.
func (w Workspace) changed() int {
	out, _ := w.git("status", "--porcelain")
	if out == "" {
		return 0
	}
	return len(strings.Split(out, "\n"))
}

func (w Workspace) hasRemote() bool {
	out, _ := w.git("remote")
	return out != ""
}

// Unsynced tells what the folder has that the branch on GitHub does not:
// files that are not committed and commits that are not pushed. It is empty
// when the folder is clean.
func (w Workspace) Unsynced() string {
	var parts []string
	if n := w.changed(); n > 0 {
		parts = append(parts, plural(n, "file")+" changed")
	}
	if n := w.Unpushed(); n > 0 {
		parts = append(parts, plural(n, "commit")+" not pushed")
	}
	return strings.Join(parts, ", ")
}

// Unpushed returns how many commits the folder has that GitHub does not. A
// made-up project has nowhere to push to, so its commits are never behind.
func (w Workspace) Unpushed() int {
	if !w.hasRemote() {
		return 0
	}
	var n int
	out, _ := w.git("rev-list", "--count", "HEAD", "--not", "--remotes")
	fmt.Sscan(out, &n)
	return n
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// ErrNotClean means the folder has files that are not committed, so it
// cannot be moved to another change without taking them along.
var ErrNotClean = errors.New("the folder has changes that are not committed")

// Switch checks out a change's branch. A branch that does not exist yet is
// started from the main branch as GitHub has it.
func (w Workspace) Switch(branch string) error {
	if w.changed() > 0 {
		return ErrNotClean
	}
	if _, err := w.git("rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		if _, err := w.git("switch", "--quiet", branch); err != nil {
			return err
		}
		// Others may work on the same branch: what they pushed is taken
		// along when it can be without a merge.
		if w.hasRemote() {
			w.git("fetch", "--quiet", "origin", branch)
			w.git("merge", "--quiet", "--ff-only", "origin/"+branch)
		}
		return nil
	}
	from := "main"
	if w.hasRemote() {
		w.git("fetch", "--quiet", "origin")
		if _, err := w.git("rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch); err == nil {
			_, err := w.git("switch", "--quiet", branch) // somebody pushed it already
			return err
		}
		from = "origin/main"
	}
	_, err := w.git("switch", "--quiet", "--no-track", "-c", branch, from)
	return err
}

// Push sends the branch to GitHub. A made-up project has no GitHub to send to.
func (w Workspace) Push(branch string) error {
	if !w.hasRemote() {
		return nil
	}
	_, err := w.git("push", "--quiet", "--set-upstream", "origin", branch)
	return err
}

// RunSuite runs `make test-<name>` and tells how it went: a line for people
// and what it printed, the end of it when that is long. A test Sprintless
// comes with has a command of its own, which is run when the Makefile has no
// such target: a project that writes one has the say over how it is tested.
func (w Workspace) RunSuite(ctx context.Context, name, command string) (passed bool, summary, log string) {
	target := "test-" + name
	// A Makefile that cannot be asked is not one that lacks the target.
	if !hasMake() {
		return false, noMake.Text(w.Machine), ""
	}
	run := exec.CommandContext(ctx, "make", "-C", w.Dir, "--no-print-directory", target)
	if err := exec.CommandContext(ctx, "make", "-C", w.Dir, "--dry-run", target).Run(); err != nil {
		if command == "" {
			return false, "The Makefile has no " + target + " target", ""
		}
		run = exec.CommandContext(ctx, "sh", "-c", command)
		run.Dir = w.Dir
		// A test Sprintless comes with may be run by sprintless itself,
		// which is then found wherever this one is.
		if self, err := os.Executable(); err == nil {
			run.Env = append(os.Environ(), "PATH="+filepath.Dir(self)+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
	}
	began := time.Now()
	out, err := run.CombinedOutput()
	took := time.Since(began).Round(10 * time.Millisecond)
	if took > 10*time.Second {
		took = took.Round(time.Second)
	}
	log = strings.TrimSpace(string(out))
	if len(log) > model.LogKept {
		log = "…" + strings.ToValidUTF8(log[len(log)-model.LogKept:], "")
	}
	if err == nil {
		return true, fmt.Sprintf("Passed in %s", took), log
	}
	// Not a test that failed: the machine is what kept it from running.
	if trouble, ok := diagnose(log); ok {
		return false, trouble.Text(w.Machine), log
	}
	return false, fmt.Sprintf("Failed after %s", took), log
}

// HasEnv reports whether the project has a .env file.
func (w Workspace) HasEnv() bool {
	_, err := os.Stat(filepath.Join(w.Dir, ".env"))
	return err == nil
}

// What the first line of a .env file that Sprintless wrote starts with.
const envMark = "# Written by Sprintless"

// WriteEnv writes the project's .env file from the secrets of an
// environment, and reports whether it changed anything. A .env file that
// someone else wrote is left as it is, and Git is told to leave the file out
// when the project does not already do so.
func (w Workspace) WriteEnv(environment, secrets string) (bool, error) {
	path := filepath.Join(w.Dir, ".env")
	text := envMark + " from the secrets of " + environment + ". Change them there: what is written here is replaced.\n" + secrets
	old, err := os.ReadFile(path)
	switch {
	case err == nil && string(old) == text:
		return false, nil
	case err == nil && !strings.HasPrefix(string(old), envMark):
		return false, errors.New("there is a .env file that Sprintless did not write, so the secrets were not written. Remove it to get them")
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return false, err
	}
	if _, err := w.git("check-ignore", "-q", ".env"); err != nil {
		// Left out on this machine only; the project's own .gitignore is its own business.
		exclude := filepath.Join(w.Dir, ".git", "info", "exclude")
		if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
			return false, err
		}
		f, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return false, err
		}
		_, err = f.WriteString("\n.env\n")
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return false, err
		}
	}
	return true, os.WriteFile(path, []byte(text), 0o600)
}
