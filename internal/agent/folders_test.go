package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func repo(t *testing.T, dir, origin string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--quiet"}, {"remote", "add", "origin", origin}} {
		if origin == "" && args[0] == "remote" {
			continue
		}
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
}

func TestPlace(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root, other := t.TempDir(), t.TempDir()
	cfg := Config{Root: root}

	// Nothing is fetched yet: the project gets a folder of its own in the one picked.
	pl, err := cfg.Place("webshop", "acme/webshop", other)
	if err != nil || pl.How != PlaceNew || pl.Dir != filepath.Join(other, "webshop") {
		t.Fatalf("not fetched: %+v %v", pl, err)
	}
	if pl, _ := cfg.Place("webshop", "acme/webshop", root); pl.How != PlaceSame {
		t.Errorf("the folder it has: %+v", pl)
	}

	// Once fetched, it is moved, and stays put when new projects go elsewhere.
	repo(t, filepath.Join(root, "webshop"), "git@github.com:acme/webshop.git")
	repo(t, filepath.Join(root, "billing"), "git@github.com:acme/billing.git")
	pl, err = cfg.Place("webshop", "acme/webshop", other)
	if err != nil || pl.How != PlaceMove {
		t.Fatalf("fetched: %+v %v", pl, err)
	}
	cfg, err = cfg.Put("webshop", pl, true)
	if err != nil {
		t.Fatal(err)
	}
	if !(Workspace{Dir: filepath.Join(other, "webshop")}).Exists() || (Workspace{Dir: filepath.Join(root, "webshop")}).Exists() {
		t.Error("the folder was not moved")
	}
	if cfg.Folder("billing") != filepath.Join(root, "billing") || cfg.Folder("docs") != filepath.Join(other, "docs") {
		t.Errorf("billing in %s, docs in %s", cfg.Folder("billing"), cfg.Folder("docs"))
	}
	if saved, err := LoadConfig(); err != nil || saved.Folder("webshop") != pl.Dir {
		t.Errorf("saved: %+v %v", saved, err)
	}

	// A folder that holds the project already is used as it is; another repository is not.
	mine := filepath.Join(t.TempDir(), "my-shop")
	repo(t, mine, "https://github.com/acme/webshop")
	if pl, err := cfg.Place("webshop", "acme/webshop", mine); err != nil || pl.How != PlaceAdopt || pl.Dir != mine {
		t.Errorf("fetched by hand: %+v %v", pl, err)
	}
	if _, err := cfg.Place("billing", "acme/billing", mine); err == nil {
		t.Error("another project's repository was taken")
	}
	// Something else in the way stops it.
	os.MkdirAll(filepath.Join(mine, "sub", "billing", "stuff"), 0o755)
	if _, err := cfg.Place("billing", "acme/billing", filepath.Join(mine, "sub")); err == nil {
		t.Error("a folder with something else in it was taken")
	}
}
