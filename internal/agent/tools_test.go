package agent

import (
	"strings"
	"testing"
)

func TestDiagnose(t *testing.T) {
	for printed, want := range map[string]string{
		"mise exec -- npm run dev\nmake: mise: No such file or directory\nmake: *** [up] Error 1": "The dev environment Mac is missing mise, which every project runs its tools through. Start sprintless again",
		"sh: 1: playwright: not found":                              "The dev environment Mac is missing the program playwright. ",
		"bash: line 1: pnpm: command not found":                     "The dev environment Mac is missing the program pnpm. ",
		"mise WARN  missing: node@26.13.1":                          "The dev environment Mac is missing the tools the project pins in mise.toml (node@26.13.1). ",
		"mise ERROR Config files in ~/p/mise.toml are not trusted.": "The dev environment Mac has not been told that the project's mise.toml can be trusted. Run mise trust",
		"Error: Cannot find module 'next/dist/bin/next'":            "The dev environment Mac is missing the package next/dist/bin/next. ",
		"Error: listen EADDRINUSE: address already in use :::3000":  "The dev environment Mac has another program on port 3000. Stop",
		"make: *** No rule to make target 'up'.  Stop.":             "The dev environment Mac has a project whose Makefile has no up target. ",
		"Error: Cannot find module './greeting.ts'":                 "",
		"FAIL lib/greeting.test.ts\nexpected 1 to equal 2":          "",
	} {
		trouble, ok := diagnose(printed)
		got := ""
		if ok {
			got = trouble.Text("Mac")
		}
		if !strings.HasPrefix(got, want) || (want == "") != (got == "") {
			t.Errorf("diagnose(%q) = %q, want it to start with %q", printed, got, want)
		}
	}
	if trouble, _ := diagnose("make: mise: No such file or directory"); !trouble.Mise || !strings.HasPrefix(trouble.Text(""), "This dev environment is missing mise") {
		t.Errorf("without mise, on a machine with no name: %+v", trouble)
	}
}

// Programs are installed the way the machine has of it, the first one found.
func TestInstallCommand(t *testing.T) {
	has := func(names ...string) func(string) bool {
		return func(p string) bool {
			for _, n := range names {
				if n == p {
					return true
				}
			}
			return false
		}
	}
	if got := strings.Join(installCommand(has("apt-get"), []string{"git", "make"}), " "); got != "apt-get install -y git make" {
		t.Errorf("on Debian: %q", got)
	}
	if got := strings.Join(installCommand(has("pacman", "apk"), []string{"make"}), " "); got != "pacman -S --noconfirm --needed make" {
		t.Errorf("on Arch: %q", got)
	}
	if got := installCommand(has(), []string{"git"}); got != nil {
		t.Errorf("with no way of installing: %q", got)
	}
	// The list of ways is not changed by using one.
	if len(installers[0]) != 3 {
		t.Errorf("the way of apt-get became %q", installers[0])
	}
}
