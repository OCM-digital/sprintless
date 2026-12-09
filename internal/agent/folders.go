package agent

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Folder returns where a project is kept on this machine: the folder the
// developer picked for it, or one named after the project in Root.
func (c Config) Folder(projectID string) string {
	if dir := c.Folders[projectID]; dir != "" {
		return dir
	}
	return filepath.Join(c.Root, projectID)
}

// WithRoot returns the configuration with new projects kept in root. The
// projects already fetched into the old one stay where they are.
func (c Config) WithRoot(root string) Config {
	if root == c.Root {
		return c
	}
	folders := maps.Clone(c.Folders)
	if folders == nil {
		folders = map[string]string{}
	}
	entries, _ := os.ReadDir(c.Root)
	for _, e := range entries {
		dir := filepath.Join(c.Root, e.Name())
		if _, pinned := folders[e.Name()]; !pinned && (Workspace{Dir: dir}).Exists() {
			folders[e.Name()] = dir
		}
	}
	c.Root, c.Folders = root, folders
	return c
}

// ExpandPath makes what a person types into a whole path: ~ is their home
// folder, and anything else is taken from where they stand.
func ExpandPath(path string) string {
	path = strings.TrimSpace(path)
	home, _ := os.UserHomeDir()
	if path == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return filepath.Join(home, rest)
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// ShortPath is a path the way people write it, with ~ for the home folder.
func ShortPath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~/" + rest
	}
	return path
}

// What happens to a project when the developer picks a folder for it.
const (
	PlaceSame  = "same"  // it is there already
	PlaceNew   = "new"   // it is fetched there when the first change is worked on
	PlaceMove  = "move"  // the folder it has now is moved there
	PlaceAdopt = "adopt" // the project is there already, fetched by hand
)

// Placement is where a project ends up, and how.
type Placement struct {
	Dir  string // the project's folder from now on
	From string // the folder it has now
	How  string
}

// isRepoOf reports whether dir is a git repository fetched from repo, which
// is owner/name.
func isRepoOf(dir, repo string) bool {
	if repo == "" || !(Workspace{Dir: dir}).Exists() {
		return false
	}
	out, err := exec.Command("git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil {
		return false
	}
	url := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(string(out)), "/"), ".git")
	return strings.HasSuffix(url, "/"+repo) || strings.HasSuffix(url, ":"+repo)
}

// Place works out where a project lands when the developer points at a
// folder. A folder that already holds the project is used as it is; in any
// other, the project gets a folder of its own, named after it. Nothing is
// touched.
func (c Config) Place(projectID, repo, picked string) (Placement, error) {
	if !filepath.IsAbs(picked) {
		return Placement{}, errors.New("That is not a whole path.")
	}
	picked = filepath.Clean(picked)
	current := c.Folder(projectID)
	pl := Placement{Dir: filepath.Join(picked, projectID), From: current}
	switch {
	case picked == current || isRepoOf(picked, repo):
		pl.Dir = picked
	case (Workspace{Dir: picked}).Exists():
		return pl, fmt.Errorf("%s is another git repository. Pick the folder it is in, or another one.", ShortPath(picked))
	}
	if pl.Dir == current {
		pl.How = PlaceSame
		return pl, nil
	}
	fetched := (Workspace{Dir: current}).Exists()
	if fetched && strings.HasPrefix(pl.Dir, current+string(filepath.Separator)) {
		return pl, errors.New("That is inside the folder the project has now.")
	}
	switch entries, err := os.ReadDir(pl.Dir); {
	case isRepoOf(pl.Dir, repo):
		pl.How = PlaceAdopt
	case err == nil && len(entries) > 0, err != nil && !errors.Is(err, os.ErrNotExist):
		return pl, fmt.Errorf("There is already something else in %s.", ShortPath(pl.Dir))
	case fetched:
		pl.How = PlaceMove
	default:
		pl.How = PlaceNew
	}
	return pl, nil
}

// Put carries a placement out and remembers it: the folder is moved when
// there is one to move, and the configuration is saved. With alsoNew,
// projects that have no folder yet are kept next to this one from now on.
func (c Config) Put(projectID string, pl Placement, alsoNew bool) (Config, error) {
	unlock, ok := lockFolders(4 * time.Second)
	if !ok {
		return c, errors.New("The agent is at work in the project folders, most likely running checks. Try again when it is done.")
	}
	defer unlock()
	if pl.How == PlaceMove {
		if err := os.MkdirAll(filepath.Dir(pl.Dir), 0o755); err != nil {
			return c, err
		}
		os.Remove(pl.Dir) // an empty folder in the way; anything else stays and stops the move
		if err := os.Rename(pl.From, pl.Dir); errors.Is(err, syscall.EXDEV) {
			return c, fmt.Errorf("%s is on another disk than %s. Move the folder there yourself, then pick it here.", ShortPath(pl.Dir), ShortPath(pl.From))
		} else if err != nil {
			return c, err
		}
	}
	if alsoNew {
		c = c.WithRoot(filepath.Dir(pl.Dir))
	}
	folders := maps.Clone(c.Folders)
	if folders == nil {
		folders = map[string]string{}
	}
	folders[projectID] = pl.Dir
	c.Folders = folders
	return c, c.Save()
}

// lockFolders holds the project folders still: the agent takes it while it
// works in them, and so does whoever moves one. It waits for as long as it
// is told to, or until it has the lock when that is less than nothing.
func lockFolders(wait time.Duration) (unlock func(), ok bool) {
	nothing := func() {}
	dir, err := configDir()
	if err != nil || os.MkdirAll(dir, 0o755) != nil {
		return nothing, false
	}
	f, err := os.OpenFile(filepath.Join(dir, "folders.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nothing, false
	}
	unlock = func() { f.Close() }
	if wait < 0 {
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX) != nil {
			f.Close()
			return nothing, false
		}
		return unlock, true
	}
	for until := time.Now().Add(wait); ; time.Sleep(50 * time.Millisecond) {
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			return unlock, true
		}
		if time.Now().After(until) {
			f.Close()
			return nothing, false
		}
	}
}
