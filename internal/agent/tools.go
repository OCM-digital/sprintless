package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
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
		filepath.Join(home, ".cargo", "bin"),
	} {
		if info, err := os.Stat(filepath.Join(dir, "mise")); err == nil && !info.IsDir() {
			os.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+dir)
			return
		}
	}
}

var notFound = regexp.MustCompile(`(?m)^(?:make|sh|/bin/sh|bash|zsh)(?:\[\d+\])?: (?:line \d+: |\d+: )?([\w.+-]+): (?:No such file or directory|command not found|not found)`)

// missingTool says, when what a command printed shows that it could not
// start a program it needs, which program that was and how to get it.
func missingTool(printed string) string {
	m := notFound.FindStringSubmatch(printed)
	if m == nil {
		return ""
	}
	host, _ := os.Hostname()
	on := ""
	if host != "" {
		on = " on " + host
	}
	if m[1] == "mise" {
		return "mise is not installed" + on + ". Install it from https://mise.jdx.dev (curl https://mise.run | sh, or brew install mise), start sprintless again and run the check again"
	}
	return strings.TrimSpace(m[1] + " is not installed" + on + ". Run make setup in the project's folder, or install it")
}
