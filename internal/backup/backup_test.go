package backup

import (
	"archive/zip"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Repositories that are folders on this machine stand in for GitHub.
type folders struct {
	dir   string
	names []string
}

func (f *folders) Repositories() ([]string, error) { return f.names, nil }
func (f *folders) GitRemote(name string) (string, []string, error) {
	return filepath.Join(f.dir, name), nil, nil
}

func commit(t *testing.T, dir, file string) {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, file), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--quiet", "-b", "main"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--quiet", "-m", file}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// Every day gets every repository. One that has not changed is carried over,
// one that has is cloned again, and one that is gone keeps its last copy.
// Backups older than they are kept for are removed.
func TestBackups(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	src := &folders{dir: t.TempDir(), names: []string{"shop", "site"}}
	commit(t, filepath.Join(src.dir, "shop"), "a.txt")
	commit(t, filepath.Join(src.dir, "site"), "a.txt")
	keep := 30
	k := &Keeper{Dir: filepath.Join(t.TempDir(), "backups"), Source: src, Days: func() int { return keep }}
	day := func(n int) time.Time { return time.Date(2026, 12, n, 3, 0, 0, 0, time.UTC) }
	repo := func(date, name string) Repo {
		d, _ := k.Day(date)
		i := slices.IndexFunc(d.Repos, func(r Repo) bool { return r.Name == name })
		if i < 0 {
			t.Fatalf("%s is not in the backup of %s: %+v", name, date, d)
		}
		return d.Repos[i]
	}

	if err := k.Run(day(1)); err != nil {
		t.Fatal(err)
	}
	if r := repo("2026-12-01", "shop"); r.From != "2026-12-01" || r.Size == 0 || r.Error != "" {
		t.Fatalf("first day: %+v", r)
	}
	// The zip file holds a clone git can read.
	file, ok := k.File("2026-12-01", "shop")
	if !ok {
		t.Fatal("no file for shop")
	}
	zr, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	for _, f := range zr.File {
		path := filepath.Join(out, f.Name)
		if f.FileInfo().IsDir() {
			os.MkdirAll(path, 0o755)
			continue
		}
		os.MkdirAll(filepath.Dir(path), 0o755)
		in, _ := f.Open()
		var data bytes.Buffer
		data.ReadFrom(in)
		in.Close()
		os.WriteFile(path, data.Bytes(), 0o644)
	}
	zr.Close()
	if log, err := exec.Command("git", "--git-dir", filepath.Join(out, "shop.git"), "log", "--format=%s", "main").CombinedOutput(); err != nil || string(log) != "a.txt\n" {
		t.Fatalf("the clone in the zip file says %q, %v", log, err)
	}

	// The next day shop has changed and site has not.
	commit(t, filepath.Join(src.dir, "shop"), "b.txt")
	if err := k.Run(day(2)); err != nil {
		t.Fatal(err)
	}
	if r := repo("2026-12-02", "shop"); r.From != "2026-12-02" {
		t.Errorf("shop changed, but %+v", r)
	}
	if r := repo("2026-12-02", "site"); r.From != "2026-12-01" {
		t.Errorf("site did not change, but %+v", r)
	}
	if _, ok := k.File("2026-12-02", "site"); !ok {
		t.Error("site has no file on the second day")
	}
	if _, ok := k.File("2026-12-02", "../2026-12-01/site"); ok {
		t.Error("a file outside the day was handed out")
	}

	// Then shop is deleted. Its last copy stays in every backup after.
	os.RemoveAll(filepath.Join(src.dir, "shop"))
	src.names = []string{"site"}
	if err := k.Run(day(3)); err != nil {
		t.Fatal(err)
	}
	if r := repo("2026-12-03", "shop"); !r.Gone || r.From != "2026-12-02" {
		t.Errorf("shop is gone, but %+v", r)
	}
	// One that cannot be fetched keeps the copy from before, with the reason.
	os.Rename(filepath.Join(src.dir, "site"), filepath.Join(src.dir, "away"))
	if err := k.Run(day(4)); err != nil {
		t.Fatal(err)
	}
	if r := repo("2026-12-04", "site"); r.Error == "" || r.From != "2026-12-01" {
		t.Errorf("site could not be fetched, but %+v", r)
	}
	if r := repo("2026-12-04", "shop"); !r.Gone {
		t.Errorf("shop is still gone, but %+v", r)
	}
	var whole bytes.Buffer
	if err := k.WriteDay(&whole, "2026-12-04"); err != nil {
		t.Fatal(err)
	}
	if zr, err := zip.NewReader(bytes.NewReader(whole.Bytes()), int64(whole.Len())); err != nil || len(zr.File) != 2 {
		t.Errorf("the whole day holds %v, %v", zr, err)
	}

	// Kept for two days: the fourth and the third.
	keep = 2
	k.Prune(day(4))
	st := k.Status()
	if len(st.Days) != 2 || st.Days[0].Date != "2026-12-04" || st.Days[1].Date != "2026-12-03" {
		t.Errorf("kept %+v", st.Days)
	}
	if _, ok := k.File("2026-12-04", "shop"); !ok {
		t.Error("the carried copy went with the day it was made")
	}
	if file, _ := k.File("2026-12-04", "shop"); file != "" {
		if _, err := os.Stat(file); err != nil {
			t.Errorf("the carried copy is not on the disk: %v", err)
		}
	}
}
