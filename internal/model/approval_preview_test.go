package model

import (
	"errors"
	"testing"
)

// An approval can name an address of its own to look at the change at, and
// a preview on the server is no longer needed once every approval is given.
func TestApprovalPreview(t *testing.T) {
	for address, want := range map[string]string{
		"":                                    "",
		" staging.example.com ":               "https://staging.example.com",
		"https://{branch}--shop.netlify.app/": "https://{branch}--shop.netlify.app/",
		"http://localhost:4780/pr/{number}":   "http://localhost:4780/pr/{number}",
	} {
		if got, err := previewURL(address); err != nil || got != want {
			t.Errorf("%q is kept as %q: %v", address, got, err)
		}
	}
	for _, address := range []string{"ftp://example.com", "not an address", "https://"} {
		if _, err := previewURL(address); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q was taken: %v", address, err)
		}
	}
	r := Requirement{PreviewURL: "https://{branch}--shop.example.com/pr/{number}"}
	if got := r.previewAt(Item{Branch: "Feature/New_Checkout", Ref: "#12"}); got != "https://feature-new-checkout--shop.example.com/pr/12" {
		t.Errorf("the address for a change: %s", got)
	}
	if got := (Requirement{}).previewAt(Item{Branch: "x"}); got != "" {
		t.Errorf("an approval without an address of its own: %s", got)
	}

	s := NewDemoStore()
	p := s.projects[0]
	var approval *Requirement
	for si := range p.Steps {
		for ri := range p.Steps[si].Requirements {
			if r := &p.Steps[si].Requirements[ri]; r.Kind == KindApproval && approval == nil {
				approval = r
			}
		}
	}
	if approval == nil {
		t.Fatal("the made-up project has no approval")
	}
	role, user := approval.Role, approval.User
	if _, err := s.SetApprover(p.ID, approval.ID, role, user, "nowhere at all"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an address that is none was taken: %v", err)
	}
	v, err := s.SetApprover(p.ID, approval.ID, role, user, "staging.example.com/{branch}")
	if err != nil || approval.PreviewURL != "https://staging.example.com/{branch}" {
		t.Fatalf("an address of one's own: %q %v", approval.PreviewURL, err)
	}
	// A change that waits for it is told where to look.
	told := false
	for _, it := range v.Items {
		for _, c := range it.Checks {
			if c.RequirementID == approval.ID {
				told = true
				if c.PreviewURL == "" {
					t.Errorf("%s is not told where to look: %+v", it.Title, c)
				}
			}
		}
	}
	if !told {
		t.Log("no made-up change waits for the approval")
	}
	v, err = s.SetApprover(p.ID, approval.ID, role, user, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range v.Steps {
		for _, r := range st.Requirements {
			if r.ID == approval.ID && r.PreviewURL != "" {
				t.Errorf("back to where Sprintless runs it: %q", r.PreviewURL)
			}
		}
	}
}
