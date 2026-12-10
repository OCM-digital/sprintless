package model

import "testing"

// A change is shown running from when it is submitted until it is merged.
func TestPreviews(t *testing.T) {
	forge := &fakeForge{}
	s, err := OpenStore("", forge)
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{ID: "webshop", Name: "Webshop", Repo: "org/webshop", Members: []string{"anna"}, Suites: []string{"unit"}, Commands: []string{"setup", "up", "package"}}
	s.Apply([]string{"anna"}, []Repository{{Name: "webshop"}}, []Snapshot{snap})
	s.AddMachine("anna", "laptop")
	v, err := s.Start("webshop", Change{Name: "Wishlist", Owner: "anna", Machine: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	id := v.Items[0].ID
	if got := s.Previews(); len(got) != 0 {
		t.Fatalf("still in development, yet shown: %+v", got)
	}
	// A draft is there to be looked at.
	if _, err = s.OpenPullRequest("webshop", id, true); err != nil {
		t.Fatal(err)
	}
	got := s.Previews()
	if len(got) != 1 || got[0].Project != "webshop" || got[0].Repo != "org/webshop" || got[0].Item != id || got[0].Branch != v.Items[0].Branch || got[0].Title != "Wishlist" || got[0].Environment == "" {
		t.Fatalf("submitted as a draft: %+v", got)
	}
	// Merged, there is nothing left to look at before the merge.
	if _, err = s.Ready("webshop", id); err != nil {
		t.Fatal(err)
	}
	if got := s.Previews(); len(got) != 0 {
		t.Errorf("merged, yet shown: %+v", got)
	}
	// Made-up projects have no code to run.
	if got := NewDemoStore().Previews(); len(got) != 0 {
		t.Errorf("made-up projects shown: %+v", got)
	}
}

// An administrator says how many changes are shown running at a time, and
// it is still said after the server has been started again.
func TestPreviewMax(t *testing.T) {
	path := t.TempDir() + "/state.json"
	s, err := OpenStore(path, &fakeForge{})
	if err != nil {
		t.Fatal(err)
	}
	if s.PreviewMax() != 0 {
		t.Errorf("nobody has said, and it is %d", s.PreviewMax())
	}
	if err := s.SetPreviewMax(0); err == nil {
		t.Error("none at a time was taken")
	}
	if err := s.SetPreviewMax(10); err != nil {
		t.Fatal(err)
	}
	if s, err = OpenStore(path, &fakeForge{}); err != nil || s.PreviewMax() != 10 {
		t.Errorf("after a restart: %d, %v", s.PreviewMax(), err)
	}
}
