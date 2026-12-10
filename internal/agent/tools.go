package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// FindTools makes sure make finds mise, which every project's Makefile runs
// its tools through. A shell that has mise "activated" knows it as a
// function, with the folder mise itself is in left out of PATH, so what
// sprintless starts from that shell does not find it. The places mise is
// usually installed in are added to PATH when it is in one of them.
func FindTools() {
	if _, err := exec.LookPath("mise"); err == nil {
		return
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{
		filepath.Join(home, ".local", "bin"), // where mise's own installer puts it
		"/opt/homebrew/bin",                  // Homebrew on a Mac with Apple's processors
		"/usr/local/bin",                     // Homebrew on other Macs, and by hand
		"/home/linuxbrew/.linuxbrew/bin",
		"/opt/local/bin", // MacPorts
		filepath.Join(home, ".cargo", "bin"),
	} {
		if info, err := os.Stat(filepath.Join(dir, "mise")); err == nil && !info.IsDir() {
			os.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+dir)
			return
		}
	}
}

// ErrNoMise means a command could not run because mise is not on this machine.
var ErrNoMise = errors.New("mise is not installed")

// InstallMise puts mise on this machine with mise's own installer, which
// keeps it in the developer's own folder and needs no password. Every
// project runs its tools through mise, so without it none can be set up.
func InstallMise(ctx context.Context) error {
	fetch := "curl -fsSL https://mise.run"
	if _, err := exec.LookPath("curl"); err != nil {
		fetch = "wget -qO- https://mise.run"
	}
	out, err := exec.CommandContext(ctx, "sh", "-c", fetch+" | sh").CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return fmt.Errorf("%w: %s", err, lines[len(lines)-1])
	}
	FindTools()
	if _, err := exec.LookPath("mise"); err != nil {
		return errors.New("its installer ran, but mise is still not to be found")
	}
	return nil
}

// The programs Sprintless itself needs on a developer's machine, besides
// mise: a project is fetched with git and run with make, and mise is
// fetched with curl.
var needed = []string{"git", "make", "curl"}

// The ways a Linux has of installing programs, and what each is told.
var installers = [][]string{
	{"apt-get", "install", "-y"},
	{"dnf", "install", "-y"},
	{"pacman", "-S", "--noconfirm", "--needed"},
	{"zypper", "--non-interactive", "install"},
	{"apk", "add"},
}

// installCommand returns the command that installs programs on a Linux
// that has one of the usual ways of doing so, or nothing when it has none.
func installCommand(has func(string) bool, programs []string) []string {
	for _, way := range installers {
		if has(way[0]) {
			return append(slices.Clone(way), programs...)
		}
	}
	return nil
}

// onPath reports whether a program can be started on this machine.
func onPath(program string) bool {
	path, err := exec.LookPath(program)
	if err != nil {
		return false
	}
	// A Mac always has /usr/bin/git and /usr/bin/make. Until its command
	// line developer tools are installed they only ask for them.
	if runtime.GOOS == "darwin" && strings.HasPrefix(path, "/usr/bin/") && program != "curl" {
		return exec.Command("xcode-select", "-p").Run() == nil
	}
	return true
}

// EnsureTools installs what Sprintless needs on a developer's machine and
// is not there: git, make, curl and mise. Where it takes the developer, as
// for a password or a click, it says what they are to do. What a project
// needs beyond these is the project's own, installed by its make setup.
func EnsureTools(ctx context.Context, say func(format string, args ...any)) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	FindTools()
	var missing []string
	for _, program := range needed {
		if !onPath(program) {
			missing = append(missing, program)
		}
	}
	if len(missing) > 0 {
		installPrograms(ctx, missing, say)
	}
	if _, err := exec.LookPath("mise"); err == nil {
		return
	}
	say("mise is not installed on this machine, and every project runs its tools through it. Installing it from https://mise.run")
	if err := InstallMise(ctx); err != nil {
		say("mise could not be installed: %v. Install it yourself (curl https://mise.run | sh, or brew install mise) and start sprintless again", err)
		return
	}
	say("mise is installed")
}

// installPrograms installs programs the way the machine has of it.
func installPrograms(ctx context.Context, programs []string, say func(format string, args ...any)) {
	list := strings.Join(programs, ", ")
	if runtime.GOOS == "darwin" {
		// They come with the Mac's command line developer tools, which
		// macOS installs itself once the developer has said yes.
		exec.CommandContext(ctx, "xcode-select", "--install").Run()
		say("%s is not installed on this Mac. macOS is asking to install its command line developer tools, which bring it: say yes, and start sprintless again when it is done", list)
		return
	}
	command := installCommand(func(p string) bool { _, err := exec.LookPath(p); return err == nil }, programs)
	if command == nil {
		say("%s is not installed on this machine, and Sprintless does not know how programs are installed here. Install it and start sprintless again", list)
		return
	}
	with := command[0]
	if os.Geteuid() != 0 {
		// Only when it can be done without asking for a password.
		if exec.CommandContext(ctx, "sudo", "-n", "true").Run() != nil {
			say("%s is not installed on this machine, and installing it takes your password. Run this and start sprintless again: sudo %s", list, strings.Join(command, " "))
			return
		}
		command = append([]string{"sudo", "-n"}, command...)
	}
	say("%s is not installed on this machine. Installing it with %s", list, with)
	out, err := exec.CommandContext(ctx, command[0], command[1:]...).CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		say("%s could not be installed: %s. Install it and start sprintless again", list, lines[len(lines)-1])
		return
	}
	say("%s is installed", list)
}

// What a command prints when the machine it ran on, not the project's code,
// is what kept it from running.
var (
	notFound    = regexp.MustCompile(`(?m)^(?:make|sh|/bin/sh|bash|zsh|env)(?:\[\d+\])?: (?:line \d+: |\d+: )?[‘'"]?([\w.+@/-]+?)[’'"]?: (?:No such file or directory|command not found|not found)`)
	notPinned   = regexp.MustCompile(`(?m)^mise (?:ERROR|WARN)\s.*?(?:missing: (.+)$|(\S+) is not installed|not installed)`)
	notTrusted  = regexp.MustCompile(`(?m)^mise (?:ERROR|WARN)\s.*not trusted`)
	noPackage   = regexp.MustCompile(`Cannot find (?:module|package) '([^']+)'|ModuleNotFoundError: No module named '([^']+)'|cannot find package "([^"]+)"`)
	noPackages  = regexp.MustCompile(`(?m)^npm (?:ERR!|error) (?:code )?(?:ENOENT|MODULE_NOT_FOUND)|node_modules.* (?:missing|does not exist)`)
	portTaken   = regexp.MustCompile(`EADDRINUSE[^\n]*?:(\d+)|[Pp]ort (\d+) is (?:already )?in use|address already in use[^\n]*?:(\d+)|address already in use`)
	noTarget    = regexp.MustCompile(`No rule to make target [‘'` + "`" + `]([\w.-]+)'`)
	deniedToRun = regexp.MustCompile(`(?m)^(?:make|sh|/bin/sh|bash|zsh)(?:\[\d+\])?: (?:line \d+: |\d+: )?([\w./+-]+): Permission denied`)
)

// Trouble is why a command could not run on a machine, in words for whoever
// started it: what the dev environment lacks and what makes it work.
type Trouble struct {
	// Lacks is what is missing or in the way, such as "mise".
	Lacks string
	// Fix is what to do about it.
	Fix string
	// Mise is true when it is mise itself that is missing.
	Mise bool
	// Port is the port another program is on, when that is the trouble.
	Port int
	// about is how the sentence about the environment goes on, when it is
	// not that something is missing.
	about string
}

// Text says it for a dev environment, which is called what the developer
// called the machine.
func (t Trouble) Text(environment string) string {
	where := "This dev environment"
	if environment != "" {
		where = "The dev environment " + environment
	}
	if t.about != "" {
		return where + " " + t.about + ". " + t.Fix
	}
	return where + " is missing " + t.Lacks + ". " + t.Fix
}

// noMake is what keeps anything from running on a machine without make.
var noMake = Trouble{Lacks: "make, which every project is run with", Fix: "Start sprintless again on that machine and it installs it, or says how. On the Sprintless server, whoever runs it installs make there."}

// hasMake reports whether make is on the machine.
func hasMake() bool {
	_, err := exec.LookPath("make")
	return err == nil
}

const setupFix = "Sprintless runs make setup there when it starts; to do it now, run make setup in the project's folder on that machine and try again."

// diagnose reads what a command printed and says, when it shows that the
// machine was what kept it from running, what is wrong and what to do. It
// reports false for anything else, such as a test that simply failed.
func diagnose(printed string) (Trouble, bool) {
	first := func(m []string) string {
		for _, s := range m[1:] {
			if s != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	if m := notFound.FindStringSubmatch(printed); m != nil {
		if m[1] == "mise" {
			return Trouble{Lacks: "mise, which every project runs its tools through", Mise: true,
				Fix: "Start sprintless again on that machine and it installs it, or install it yourself with: curl https://mise.run | sh"}, true
		}
		return Trouble{Lacks: "the program " + m[1], Fix: "It comes with the project's tools and packages. " + setupFix}, true
	}
	if notTrusted.MatchString(printed) {
		return Trouble{about: "has not been told that the project's mise.toml can be trusted", Fix: "Run mise trust in the project's folder on that machine and try again."}, true
	}
	if m := notPinned.FindStringSubmatch(printed); m != nil {
		lacks := "the tools the project pins in mise.toml"
		if which := first(m); which != "" {
			lacks += " (" + which + ")"
		}
		return Trouble{Lacks: lacks, Fix: setupFix}, true
	}
	if m := noPackage.FindStringSubmatch(printed); m != nil {
		// A file of the project's own that is not there is the code's to fix.
		if which := first(m); !strings.HasPrefix(which, ".") && !strings.HasPrefix(which, "/") {
			return Trouble{Lacks: "the package " + which, Fix: setupFix}, true
		}
	}
	if noPackages.MatchString(printed) {
		return Trouble{Lacks: "the project's packages", Fix: setupFix}, true
	}
	if m := portTaken.FindStringSubmatch(printed); m != nil {
		port, number := "the port the website wants", 0
		if which := first(m); which != "" {
			port = "port " + which
			number, _ = strconv.Atoi(which)
		}
		return Trouble{Port: number, about: "has another program on " + port, Fix: "Stop that program, or the local server that is still running there, and try again."}, true
	}
	if m := deniedToRun.FindStringSubmatch(printed); m != nil {
		return Trouble{about: "may not run " + m[1], Fix: "Make it a program that can be run, with chmod +x, and try again."}, true
	}
	if m := noTarget.FindStringSubmatch(printed); m != nil {
		return Trouble{about: "has a project whose Makefile has no " + m[1] + " target", Fix: "Add the target to the Makefile: every Sprintless project answers to setup, up, test-<name> and package."}, true
	}
	return Trouble{}, false
}
