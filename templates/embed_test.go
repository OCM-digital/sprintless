package templates

import (
	"io/fs"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// What is built into the binary is what git keeps of the template: nothing
// forgotten, and nothing that running the template left behind.
func TestTheBinaryCarriesTheWholeTemplate(t *testing.T) {
	out, err := exec.Command("git", "ls-files", "nextjs").Output()
	if err != nil || len(out) == 0 {
		t.Skip("not in a git checkout")
	}
	var want []string
	for _, path := range strings.Fields(string(out)) {
		want = append(want, strings.TrimPrefix(path, "nextjs/"))
	}
	var got []string
	fs.WalkDir(Files(), ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			got = append(got, path)
		}
		return err
	})
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("the binary carries\n  %v\ngit keeps\n  %v\nName what is missing in embed.go", got, want)
	}
}

// A project started from the template can be worked on right away.
func TestTheTemplateAnswersToTheCommands(t *testing.T) {
	makefile, err := fs.ReadFile(Files(), "Makefile")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"setup:", "up:", "test-unit:", "package:"} {
		if !strings.Contains(string(makefile), "\n"+target) {
			t.Errorf("the template's Makefile has no %s", target)
		}
	}
}
