package model

import (
	"errors"
	"testing"
)

// A project's purpose is written in words, and its open requirements are
// held against it: again when either has changed, and not at all without one.
func TestPurposeAndFits(t *testing.T) {
	s := NewDemoStore()
	if _, err := s.SetPurposes("webshop", []Purpose{{Text: " "}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a purpose without words: %v", err)
	}
	if _, err := s.SetPurposes("webshop", []Purpose{{Text: "x", Icon: "skull"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an icon there is not: %v", err)
	}
	v, err := s.SetPurposes("webshop", []Purpose{{ID: "u-1", Text: "Customers find things.", Icon: "compass"}, {Text: " Buying is easy. "}})
	if err != nil || len(v.Purposes) != 2 || v.Purposes[1].ID == "" || v.Purposes[1].ID == "u-1" || v.Purposes[1].Text != "Buying is easy." {
		t.Fatalf("purposes = %+v, %v", v.Purposes, err)
	}
	// What was said about another purpose is not shown.
	if len(v.Fits) != 0 {
		t.Errorf("fits of the purpose before: %v", v.Fits)
	}

	asks := s.FitsWanted(3)
	if len(asks) != 1 || asks[0].Project != "webshop" || len(asks[0].Features) != 3 {
		t.Fatalf("wanted = %+v", asks)
	}
	for _, f := range asks[0].Features {
		if f.Status == "done" {
			t.Errorf("%s is done, and was asked about", f.Ref)
		}
	}
	first := asks[0].Features[0]
	if err := s.SetFits(asks[0], map[string]Fit{first.Ref: {Score: 14, Why: "It is what the shop is for."}}); err != nil {
		t.Fatal(err)
	}
	v = view(t, s, "webshop")
	if fit := v.Fits[first.Ref]; fit.Score != 10 || fit.Why == "" || len(v.Fits) != 1 {
		t.Errorf("fits = %+v", v.Fits)
	}
	for _, f := range s.FitsWanted(100)[0].Features {
		if f.Ref == first.Ref {
			t.Errorf("%s was asked about again", f.Ref)
		}
	}

	// Changed, it is asked about again, and what was said is no longer shown.
	if _, err := s.UpdateIssue("webshop", first.ID, IssueEdit{NewIssue: NewIssue{Title: "Something else entirely"}}); err != nil {
		t.Fatal(err)
	}
	if v = view(t, s, "webshop"); len(v.Fits) != 0 || s.FitsWanted(100)[0].Features[0].ID != first.ID && len(s.FitsWanted(100)[0].Features) == 0 {
		t.Errorf("after a change: fits = %+v", v.Fits)
	}
	// An answer for the requirement as it was is not kept.
	if err := s.SetFits(asks[0], map[string]Fit{first.Ref: {Score: 9}}); err != nil {
		t.Fatal(err)
	}
	if v = view(t, s, "webshop"); len(v.Fits) != 0 {
		t.Errorf("an answer for what it was before was kept: %+v", v.Fits)
	}

	// Without a purpose there is nothing to hold a requirement against.
	if v, err = s.SetPurposes("webshop", nil); err != nil || len(v.Purposes) != 0 || len(v.Fits) != 0 {
		t.Errorf("no purpose: %+v, %v", v, err)
	}
	for _, ask := range s.FitsWanted(100) {
		if ask.Project == "webshop" {
			t.Error("a project without a purpose was asked about")
		}
	}
}

func view(t *testing.T, s *Store, id string) ProjectView {
	t.Helper()
	for _, p := range s.Projects() {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("no project %q", id)
	return ProjectView{}
}
