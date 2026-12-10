package agent

import (
	"strings"
	"testing"
)

func TestMissingTool(t *testing.T) {
	for printed, want := range map[string]string{
		"mise exec -- npm run test:unit\nmake: mise: No such file or directory\nmake: *** [test-unit] Error 1": "mise is not installed",
		"sh: 1: playwright: not found":                     "playwright is not installed",
		"bash: line 1: pnpm: command not found":            "pnpm is not installed",
		"FAIL lib/greeting.test.ts\nexpected 1 to equal 2": "",
		"make: *** No rule to make target 'test-unit'":     "",
	} {
		if got := missingTool(printed); !strings.HasPrefix(got, want) || (want == "") != (got == "") {
			t.Errorf("missingTool(%q) = %q, want it to start with %q", printed, got, want)
		}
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
