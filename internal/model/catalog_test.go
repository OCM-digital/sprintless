package model

import (
	"errors"
	"slices"
	"testing"
)

func TestTechAndCatalog(t *testing.T) {
	s := NewDemoStore()
	webshop(t, s)

	v, err := s.SetTech("webshop", []string{"go", "nextjs", "go"})
	if err != nil || !slices.Equal(v.Tech, []string{"nextjs", "go"}) {
		t.Fatalf("tech = %v, %v; want nextjs and go, in the order Sprintless lists them", v.Tech, err)
	}
	if _, err := s.SetTech("webshop", []string{"cobol"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown technology: %v, want ErrInvalid", err)
	}

	// A test that comes with Sprintless lands outside the pipeline.
	v, err = s.AddFromCatalog("webshop", "nextjs/types")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(v.Unassigned, func(r Requirement) bool { return r.ID == "types" })
	if i < 0 || v.Unassigned[i].Catalog != "nextjs/types" || v.Unassigned[i].Kind != KindSuite || v.Unassigned[i].Detail != "npx tsc --noEmit" {
		t.Fatalf("not in the pipeline: %+v", v.Unassigned)
	}
	if _, err := s.AddFromCatalog("webshop", "nextjs/types"); !errors.Is(err, ErrInvalid) {
		t.Errorf("adding it twice: %v, want ErrInvalid", err)
	}
	// The project has a lint of its own, in its Makefile.
	if _, err := s.AddFromCatalog("webshop", "nextjs/lint"); !errors.Is(err, ErrInvalid) {
		t.Errorf("a test the project wrote itself: %v, want ErrInvalid", err)
	}
	if _, err := s.AddFromCatalog("webshop", "nextjs/nothing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a test that does not exist: %v, want ErrNotFound", err)
	}

	// In a gate, a check carries which test it is, so the developer's
	// machine knows how to run it.
	v, err = s.Move("webshop", "types", "open-pr", RunnerDeveloper)
	if err != nil {
		t.Fatal(err)
	}
	checks := item(t, v, "wishlist").Checks
	if i := slices.IndexFunc(checks, func(c Check) bool { return c.RequirementID == "types" }); i < 0 || checks[i].Catalog != "nextjs/types" {
		t.Errorf("checks = %+v, want types with its catalog ID", checks)
	}
}

func TestReviewOnTheServer(t *testing.T) {
	s := NewDemoStore()
	webshop(t, s)
	v, err := s.AddFromCatalog("webshop", CatalogRequirements)
	if err != nil {
		t.Fatal(err)
	}
	id := v.Unassigned[len(v.Unassigned)-1].ID
	if len(s.Reviews()) != 0 {
		t.Fatalf("reviews = %+v before it is in a gate", s.Reviews())
	}
	// Only the Sprintless server carries it out.
	if _, err := s.Move("webshop", id, "merge", RunnerGitHub); !errors.Is(err, ErrInvalid) {
		t.Errorf("on GitHub: %v, want ErrInvalid", err)
	}
	if _, err := s.Move("webshop", id, "merge", RunnerSprintless); err != nil {
		t.Fatal(err)
	}
	reviews := s.Reviews()
	if len(reviews) != 2 {
		t.Fatalf("reviews = %+v, want one for each change before merge", reviews)
	}
	gift := reviews[slices.IndexFunc(reviews, func(r Review) bool { return r.Item == "pr-214" })]
	if gift.Requirement != id || gift.Catalog != CatalogRequirements || len(gift.Features) != 1 || gift.Features[0].Ref != "#201" {
		t.Errorf("review = %+v, want it to cover #201", gift)
	}

	// A finished review is kept as a run, to be read afterwards.
	if _, err := s.Report("webshop", "pr-214", id, Result{Status: StatusFailed, Summary: "The balance is not shown", Log: "Not met: the balance"}); err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs("webshop", id)
	if err != nil || len(runs) != 1 || runs[0].Summary != "The balance is not shown" {
		t.Errorf("runs = %+v, %v", runs, err)
	}
}

// What a project is made of is read from the files at the top of its
// repository. Someone can add to it, and takes away only what they added.
func TestTechFound(t *testing.T) {
	if got := TechOf([]string{"Makefile", "package.json", "next.config.ts", "README.md"}); !slices.Equal(got, []string{"nextjs", "node"}) {
		t.Errorf("a Next.js project: %v", got)
	}
	if got := TechOf([]string{"go.mod", "Makefile"}); !slices.Equal(got, []string{"go"}) {
		t.Errorf("a Go module: %v", got)
	}
	if got := TechOf([]string{"index.html", "Makefile"}); len(got) != 0 {
		t.Errorf("plain HTML: %v", got)
	}

	s, err := OpenStore("", &fakeForge{})
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{ID: "site", Name: "site", Repo: "org/site", Members: []string{"anna"}, Commands: []string{"setup", "up"}, Tech: []string{"node"}}
	s.Apply([]string{"anna"}, []Repository{{Name: "site"}}, []Snapshot{snap})
	if v := s.Projects()[0]; !slices.Equal(v.Tech, []string{"node"}) || !slices.Equal(v.TechFound, []string{"node"}) {
		t.Fatalf("found in the repository: %v, %v", v.Tech, v.TechFound)
	}
	v, err := s.SetTech("site", []string{"node", "python"})
	if err != nil || !slices.Equal(v.Tech, []string{"node", "python"}) || !slices.Equal(v.TechFound, []string{"node"}) {
		t.Fatalf("with one added: %v, %v, %v", v.Tech, v.TechFound, err)
	}
	// What the repository shows stays, whatever is said.
	if v, _ = s.SetTech("site", []string{}); !slices.Equal(v.Tech, []string{"node"}) {
		t.Errorf("with everything taken away: %v", v.Tech)
	}
}
