package templates

import (
	"io/fs"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// What is built into the binary is what git keeps of each template: nothing
// forgotten, and nothing that running the template left behind.
func TestTheBinaryCarriesTheWholeTemplate(t *testing.T) {
	for _, tmpl := range All {
		out, err := exec.Command("git", "ls-files", tmpl.Dir).Output()
		if err != nil || len(out) == 0 {
			t.Skip("not in a git checkout")
		}
		var want []string
		for _, path := range strings.Fields(string(out)) {
			want = append(want, strings.TrimPrefix(path, tmpl.Dir+"/"))
		}
		var got []string
		fs.WalkDir(tmpl.Files(), ".", func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				got = append(got, path)
			}
			return err
		})
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: the binary carries\n  %v\ngit keeps\n  %v\nName what is missing in embed.go", tmpl.Dir, got, want)
		}
	}
}

// A project started from a template can be worked on right away.
func TestTheTemplatesAnswerToTheCommands(t *testing.T) {
	for _, tmpl := range All {
		makefile, err := fs.ReadFile(tmpl.Files(), "Makefile")
		if err != nil {
			t.Fatal(err)
		}
		for _, target := range []string{"setup:", "up:", "test-", "package:"} {
			if !strings.Contains(string(makefile), "\n"+target) {
				t.Errorf("the Makefile of %s has no %s", tmpl.Dir, target)
			}
		}
	}
}
