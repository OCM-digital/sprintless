package model

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Every project has a port of its own for its local server, never 3000, and
// one that started on 3000 is moved off it when the state is read.
func TestLocalPorts(t *testing.T) {
	local := func(p *Project) string {
		for _, st := range p.Steps {
			if st.ID == "local" {
				return st.URL
			}
		}
		return ""
	}
	if a, b := local(newProject("webshop")), local(newProject("webshop")); a != b || a == "localhost:3000" {
		t.Fatalf("a project's port: %s and %s", a, b)
	}
	// Two projects that would be given the same port are not.
	first := localPort("webshop", nil)
	if second := localPort("webshop", func(port int) bool { return port == first }); second == first || second == 3000 {
		t.Errorf("a port that is taken was given again: %d", second)
	}

	old, other := newProject("old"), newProject("other")
	old.Steps[0].URL, other.Steps[0].URL = "localhost:3000", "localhost:3000"
	kept := newProject("kept")
	kept.Steps[0].URL = "localhost:8080"
	data, err := json.Marshal(stored{Projects: []*Project{old, other, kept}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := OpenStore(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := local(s.projects[0]), local(s.projects[1]), local(s.projects[2])
	if a == "localhost:3000" || b == "localhost:3000" || a == b || c != "localhost:8080" {
		t.Errorf("after reading: %s %s %s", a, b, c)
	}
}
