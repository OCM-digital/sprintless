package model

import (
	"errors"
	"strings"
	"testing"
)

const readyMakefile = "setup:\n\tnpm ci\nup:\n\tnpm start\ntest-unit:\n\tnpm test\npackage:\n\tnpm run build\n"

// unreadyStore has the project legacy-api, whose repository has a README and
// a package.json and no Makefile.
func unreadyStore(t *testing.T) (*Store, *fakeForge) {
	t.Helper()
	forge := &fakeForge{
		heads: map[string]string{"legacy-api": "aaa111"},
		trees: map[string]map[string]File{"legacy-api@aaa111": {
			"README.md":    {SHA: "r1", Mode: "100644"},
			"package.json": {SHA: "p1", Mode: "100644"},
			"bin/run":      {SHA: "b1", Mode: "100755"},
		}},
	}
	s := &Store{Forge: forge}
	s.Apply([]string{"anna"}, []Repository{{Name: "legacy-api"}}, nil)
	if _, err := s.AddProject("legacy-api", ""); err != nil {
		t.Fatal(err)
	}
	return s, forge
}

func TestMakeTargets(t *testing.T) {
	commands, suites := MakeTargets("PORT ?= 4780\n.PHONY: setup\n" + readyMakefile + "\tfoo: bar\n")
	if strings.Join(commands, " ") != "setup up package" || strings.Join(suites, " ") != "unit" {
		t.Fatalf("commands %v, suites %v", commands, suites)
	}
}

func TestSuggestionIsHeldUpAgainstTheRepository(t *testing.T) {
	s, _ := unreadyStore(t)
	src, err := s.CompatibilitySource("legacy-api")
	if err != nil {
		t.Fatal(err)
	}
	if src.Commit != "aaa111" || strings.Join(src.Paths(), " ") != "README.md bin/run package.json" || len(src.Missing) != 4 {
		t.Fatalf("source: %+v", src)
	}

	sug, err := src.Suggestion(Proposal{Summary: " A Node API. ", Notes: []string{"", "No tests yet."}, Files: []ProposedFile{
		{Path: "Makefile", Content: readyMakefile, Why: "The targets."},
		{Path: "package.json", Content: "{}\n", Why: "A build script."},
		{Path: "README.md", Content: "what r1 holds", Why: "Nothing, really."},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if sug.Summary != "A Node API." || len(sug.Notes) != 1 || len(sug.Files) != 2 {
		t.Fatalf("suggestion: %+v", sug)
	}
	if f := sug.Files[0]; !f.New || f.Before != "" {
		t.Errorf("the Makefile is new: %+v", f)
	}
	if f := sug.Files[1]; f.New || f.Before != "what p1 holds" || f.After != "{}\n" {
		t.Errorf("package.json is changed: %+v", f)
	}

	for name, p := range map[string]Proposal{
		"still lacks":    {Files: []ProposedFile{{Path: "Makefile", Content: "setup:\n\ttrue\n"}}},
		"no Makefile":    {Files: []ProposedFile{{Path: "mise.toml", Content: "[tools]\n"}}},
		"outside":        {Files: []ProposedFile{{Path: "../Makefile", Content: readyMakefile}}},
		"not clean":      {Files: []ProposedFile{{Path: "./Makefile", Content: readyMakefile}}},
		"git's own":      {Files: []ProposedFile{{Path: "Makefile", Content: readyMakefile}, {Path: ".git/config", Content: "x"}}},
		"twice":          {Files: []ProposedFile{{Path: "Makefile", Content: readyMakefile}, {Path: "Makefile", Content: readyMakefile}}},
		"file as folder": {Files: []ProposedFile{{Path: "Makefile", Content: readyMakefile}, {Path: "bin", Content: "x"}}},
		"folder as file": {Files: []ProposedFile{{Path: "Makefile", Content: readyMakefile}, {Path: "README.md/x", Content: "x"}}},
	} {
		if _, err := src.Suggestion(p); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestApprovedSuggestionIsCommittedToMain(t *testing.T) {
	s, forge := unreadyStore(t)
	src, err := s.CompatibilitySource("legacy-api")
	if err != nil {
		t.Fatal(err)
	}
	sug, err := src.Suggestion(Proposal{Summary: "A Node API.", Files: []ProposedFile{
		{Path: "Makefile", Content: readyMakefile},
		{Path: "bin/run", Content: "#!/bin/sh\n"},
	}})
	if err != nil {
		t.Fatal(err)
	}

	// The main branch moved on after the suggestion was made.
	forge.heads["legacy-api"] = "bbb222"
	if _, err := s.ApproveCompatibility("legacy-api", sug, "anna"); !errors.Is(err, ErrInvalid) || forge.changes != nil {
		t.Fatalf("a suggestion for an older commit: %v, %v", err, forge.changes)
	}
	forge.heads["legacy-api"] = "aaa111"

	// The fake's repository answers to the make commands once it is "created".
	forge.created = append(forge.created, "legacy-api")
	v, err := s.ApproveCompatibility("legacy-api", sug, "anna")
	if err != nil {
		t.Fatal(err)
	}
	if forge.branch != "legacy-api main from aaa111" || len(forge.changes) != 2 {
		t.Fatalf("committed %q: %+v", forge.branch, forge.changes)
	}
	if c := forge.changes[0]; c.Path != "Makefile" || c.Mode != "100644" || c.Had != "" || string(c.Data) != readyMakefile {
		t.Errorf("the Makefile: %+v", c)
	}
	if c := forge.changes[1]; c.Path != "bin/run" || c.Mode != "100755" || c.Had != "b1" {
		t.Errorf("a file that was there keeps its mode: %+v", c)
	}
	if len(v.Missing) != 0 {
		t.Errorf("the project is ready now, and lacks %v", v.Missing)
	}
	if _, err := s.CompatibilitySource("legacy-api"); !errors.Is(err, ErrInvalid) {
		t.Errorf("a ready project has nothing to suggest: %v", err)
	}
}
