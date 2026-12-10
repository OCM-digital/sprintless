package model

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestChangeTerm(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.json")
	s, err := OpenStore(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.ChangeTerm(); got != "change request" {
		t.Fatalf("the name before anyone picks one: %q", got)
	}
	if err := s.SetChangeTerm("  merge   request "); err != nil {
		t.Fatal(err)
	}
	if err := s.SetChangeTerm(strings.Repeat("a", 41)); !errors.Is(err, ErrInvalid) {
		t.Errorf("a name that is too long was taken: %v", err)
	}
	// It is kept between runs.
	if s, _ = OpenStore(path, nil); s.ChangeTerm() != "merge request" {
		t.Fatalf("the name after a restart: %q", s.ChangeTerm())
	}
	if got := Words("Open pull request. Your pull requests.", s.ChangeTerm()); got != "Open merge request. Your merge requests." {
		t.Errorf("words: %q", got)
	}
	if got := Words("Pull request preview", ""); got != "Change request preview" {
		t.Errorf("words with no name picked: %q", got)
	}
	if err := s.SetChangeTerm(""); err != nil || s.ChangeTerm() != "change request" {
		t.Errorf("back to the first name: %q %v", s.ChangeTerm(), err)
	}
}
