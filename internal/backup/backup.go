// Package backup keeps copies of the organization's repositories on the
// server, as a failsafe for the day they are gone from GitHub. Every day gets
// a folder of its own, named by its date, with one zip file per repository:
// a full clone of it, every branch and tag. A repository that has not changed
// since the backup before is not fetched again; its zip file is carried over.
package backup

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Source is where the repositories are: GitHub.
type Source interface {
	// Repositories returns the names of every repository of the organization.
	Repositories() ([]string, error)
	// GitRemote returns where git fetches a repository from, and what git
	// needs in its environment to be let in.
	GitRemote(name string) (address string, env []string, err error)
}

// DefaultDays is how long backups are kept when nothing else is set.
const DefaultDays = 30

// ErrRunning is what starting a backup gives while one is being made.
var ErrRunning = errors.New("A backup is being made already")

// Repo is one repository in a day's backup.
type Repo struct {
	Name string `json:"name"`
	// What its branches and tags pointed at, as one fingerprint. The same
	// fingerprint the next day means nothing has changed.
	Refs string `json:"refs,omitempty"`
	Size int64  `json:"size"`
	// The day its zip file was made. Earlier than the backup's own day when
	// it was carried over. Empty when there is no zip file.
	From string `json:"from,omitempty"`
	// It is no longer on GitHub; this is the last copy there is.
	Gone  bool   `json:"gone,omitempty"`
	Error string `json:"error,omitempty"` // why it could not be fetched this day
}

// Day is the backup of one day.
type Day struct {
	Date  string    `json:"date"` // 2006-01-02, also the name of its folder
	At    time.Time `json:"at"`
	Size  int64     `json:"size"`
	Repos []Repo    `json:"repos"`
}

// Status is what the administration page shows.
type Status struct {
	Running bool   `json:"running"`
	Done    int    `json:"done"`  // repositories dealt with so far
	Total   int    `json:"total"` // and how many there are
	Repo    string `json:"repo,omitempty"`
	Error   string `json:"error,omitempty"` // why the last backup could not be made
	Days    []Day  `json:"days"`            // the newest first
}

// Keeper makes the backups and keeps them in Dir.
type Keeper struct {
	Dir    string
	Source Source
	Days   func() int // how many days backups are kept
	Log    func(format string, args ...any)

	mu     sync.Mutex
	status Status
}

const (
	dateLayout = "2006-01-02"
	manifest   = "backup.json"
)

var (
	isDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	// What GitHub lets a repository be called, which is also safe as a file name.
	isName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$|^\.[A-Za-z0-9_-][A-Za-z0-9._-]*$`)
)

// Status tells whether a backup is being made, and which ones there are.
func (k *Keeper) Status() Status {
	k.mu.Lock()
	st := k.status
	k.mu.Unlock()
	if st.Days = k.days(); st.Days == nil {
		st.Days = []Day{}
	}
	return st
}

// Start makes a backup now, without waiting for it.
func (k *Keeper) Start() error {
	if !k.begin() {
		return ErrRunning
	}
	go k.finish(k.run(time.Now()))
	return nil
}

// Run makes the backup of the day and returns when it is done. Made again on
// the same day, it replaces that day's: what has changed since is fetched.
func (k *Keeper) Run(now time.Time) error {
	if !k.begin() {
		return ErrRunning
	}
	err := k.run(now)
	k.finish(err)
	return err
}

// Loop makes a backup every day: whenever it looks and the day has none yet.
func (k *Keeper) Loop(ctx context.Context, every time.Duration) {
	for {
		now := time.Now()
		if days := k.days(); len(days) == 0 || days[0].Date != now.Format(dateLayout) {
			if err := k.Run(now); err != nil && !errors.Is(err, ErrRunning) {
				k.logf("The backup could not be made: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func (k *Keeper) begin() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.status.Running {
		return false
	}
	k.status = Status{Running: true}
	return true
}

func (k *Keeper) finish(err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.status = Status{}
	if err != nil {
		k.status.Error = err.Error()
	}
}

func (k *Keeper) logf(format string, args ...any) {
	if k.Log != nil {
		k.Log(format, args...)
	}
}

func (k *Keeper) run(now time.Time) error {
	if _, err := exec.LookPath("git"); err != nil {
		return errors.New("git is not installed on the server, and the backups are made with it")
	}
	names, err := k.Source.Repositories()
	if err != nil {
		return err
	}
	date := now.Format(dateLayout)
	dir := filepath.Join(k.Dir, date)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// What a backup that was cut short left behind.
	if stale, _ := filepath.Glob(filepath.Join(k.Dir, ".work-*")); len(stale) > 0 {
		for _, path := range stale {
			os.RemoveAll(path)
		}
	}
	// The backup before this one, which is this day's own when it is made again.
	var last Day
	if days := k.days(); len(days) > 0 {
		last = days[0]
	}
	before := map[string]Repo{}
	for _, r := range last.Repos {
		before[r.Name] = r
	}
	k.mu.Lock()
	k.status.Total = len(names)
	k.mu.Unlock()
	day := Day{Date: date, At: now, Repos: []Repo{}}
	fetched := 0
	for i, name := range names {
		k.mu.Lock()
		k.status.Done, k.status.Repo = i, name
		k.mu.Unlock()
		r := k.backUp(dir, date, name, last.Date, before[name])
		if r.Error != "" {
			k.logf("Backup of %s: %s", name, r.Error)
		}
		if r.From == date {
			fetched++
		}
		day.Repos = append(day.Repos, r)
	}
	// A repository that is gone from GitHub keeps its last copy, in every
	// backup from then on. That is what the backups are for.
	for _, r := range last.Repos {
		if slices.Contains(names, r.Name) || r.From == "" {
			continue
		}
		if err := carry(filepath.Join(k.Dir, last.Date), dir, r.Name); err != nil {
			k.logf("Backup of %s, which is gone from GitHub: %v", r.Name, err)
			continue
		}
		r.Gone, r.Error = true, ""
		day.Repos = append(day.Repos, r)
	}
	// What the day's folder held from an earlier backup the same day and no
	// longer should.
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			name, isZip := strings.CutSuffix(e.Name(), ".zip")
			if e.Name() == manifest || isZip && slices.ContainsFunc(day.Repos, func(r Repo) bool { return r.Name == name && r.From != "" }) {
				continue
			}
			os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
	for _, r := range day.Repos {
		day.Size += r.Size
	}
	data, _ := json.MarshalIndent(day, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, manifest+".new"), data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(dir, manifest+".new"), filepath.Join(dir, manifest)); err != nil {
		return err
	}
	k.logf("Backed up %d repositories to %s: %d fetched, the rest unchanged", len(day.Repos), dir, fetched)
	k.Prune(now)
	return nil
}

// backUp puts one repository in the day's folder: carried over from the
// backup before when nothing has changed, and cloned in full otherwise. When
// it cannot be fetched, the copy from before is carried over with the reason.
func (k *Keeper) backUp(dir, date, name, lastDate string, old Repo) Repo {
	keep := func(err error) Repo {
		r := Repo{Name: name, Error: err.Error()}
		if old.From != "" && carry(filepath.Join(k.Dir, lastDate), dir, name) == nil {
			r.Refs, r.Size, r.From = old.Refs, old.Size, old.From
		}
		return r
	}
	if !isName.MatchString(name) {
		return Repo{Name: name, Error: "its name cannot be the name of a file"}
	}
	address, env, err := k.Source.GitRemote(name)
	if err != nil {
		return keep(err)
	}
	listed, err := git(env, "ls-remote", address)
	if err != nil {
		return keep(err)
	}
	refs := fmt.Sprintf("%x", sha256.Sum256(listed))
	if old.From != "" && old.Refs == refs && old.Error == "" {
		if carry(filepath.Join(k.Dir, lastDate), dir, name) == nil {
			return Repo{Name: name, Refs: refs, Size: old.Size, From: old.From}
		}
	}
	work, err := os.MkdirTemp(k.Dir, ".work-")
	if err != nil {
		return keep(err)
	}
	defer os.RemoveAll(work)
	clone := filepath.Join(work, name+".git")
	if _, err := git(env, "clone", "--mirror", "--quiet", address, clone); err != nil {
		return keep(err)
	}
	file := filepath.Join(dir, name+".zip")
	size, err := zipDir(clone, file+".new", name+".git")
	if err == nil {
		err = os.Rename(file+".new", file)
	}
	if err != nil {
		os.Remove(file + ".new")
		return keep(err)
	}
	return Repo{Name: name, Refs: refs, Size: size, From: date}
}

// git runs git and returns what it printed. What it complains about is the error.
func git(env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0"), env...)
	var complaints strings.Builder
	cmd.Stderr = &complaints
	out, err := cmd.Output()
	if err != nil {
		if text := strings.TrimSpace(complaints.String()); text != "" {
			return nil, fmt.Errorf("git %s: %s", args[0], text)
		}
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}

// carry puts a repository's zip file from one day's folder in another's. The
// two share the file on the disk where the disk can do that, so an unchanged
// repository takes up its room once however many days it is in.
func carry(from, to, name string) error {
	src, dst := filepath.Join(from, name+".zip"), filepath.Join(to, name+".zip")
	if src == dst {
		_, err := os.Stat(src)
		return err
	}
	if _, err := os.Stat(src); err != nil {
		return err
	}
	os.Remove(dst)
	if os.Link(src, dst) == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}

// zipDir writes a folder to a zip file, under a name of its own in there,
// and returns how large the file became.
func zipDir(dir, file, as string) (int64, error) {
	out, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	zw := zip.NewWriter(out)
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		name := filepath.ToSlash(filepath.Join(as, rel))
		info, err := d.Info()
		if err != nil {
			return err
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name, header.Method = name, zip.Deflate
		if d.IsDir() {
			// Git needs its folders, also the empty ones.
			header.Name, header.Method = name+"/", zip.Store
			_, err = zw.CreateHeader(header)
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		w, err := zw.CreateHeader(header)
		if err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(w, in)
		return err
	})
	if err == nil {
		err = zw.Close()
	}
	if err != nil {
		return 0, err
	}
	info, err := out.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), out.Close()
}

// days returns the backups there are, the newest first. A folder without
// its list is a backup that was never finished, and is not one of them.
func (k *Keeper) days() []Day {
	entries, _ := os.ReadDir(k.Dir)
	var days []Day
	for _, e := range entries {
		if !e.IsDir() || !isDate.MatchString(e.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(k.Dir, e.Name(), manifest))
		if err != nil {
			continue
		}
		var day Day
		if json.Unmarshal(data, &day) != nil || day.Date != e.Name() {
			continue
		}
		days = append(days, day)
	}
	slices.SortFunc(days, func(a, b Day) int { return strings.Compare(b.Date, a.Date) })
	return days
}

// Prune removes the backups that are older than they are kept for. The
// newest one stays however old it is.
func (k *Keeper) Prune(now time.Time) {
	keep := DefaultDays
	if k.Days != nil && k.Days() > 0 {
		keep = k.Days()
	}
	oldest := now.AddDate(0, 0, -(keep - 1)).Format(dateLayout)
	days := k.days()
	entries, _ := os.ReadDir(k.Dir)
	for _, e := range entries {
		if !e.IsDir() || !isDate.MatchString(e.Name()) || e.Name() >= oldest {
			continue
		}
		if len(days) > 0 && days[0].Date == e.Name() {
			continue
		}
		if err := os.RemoveAll(filepath.Join(k.Dir, e.Name())); err != nil {
			k.logf("The backup of %s could not be removed: %v", e.Name(), err)
		} else {
			k.logf("Removed the backup of %s, which is older than the %d days backups are kept", e.Name(), keep)
		}
	}
}

// File returns where the zip file of a repository in a day's backup is.
func (k *Keeper) File(date, name string) (string, bool) {
	day, ok := k.Day(date)
	if !ok || !slices.ContainsFunc(day.Repos, func(r Repo) bool { return r.Name == name && r.From != "" }) {
		return "", false
	}
	return filepath.Join(k.Dir, date, name+".zip"), true
}

// Day returns the backup of a day.
func (k *Keeper) Day(date string) (Day, bool) {
	if !isDate.MatchString(date) {
		return Day{}, false
	}
	for _, d := range k.days() {
		if d.Date == date {
			return d, true
		}
	}
	return Day{}, false
}

// WriteDay writes a whole day's backup as one zip file, with the zip file
// of every repository in it.
func (k *Keeper) WriteDay(w io.Writer, date string) error {
	day, ok := k.Day(date)
	if !ok {
		return fs.ErrNotExist
	}
	zw := zip.NewWriter(w)
	for _, r := range day.Repos {
		if r.From == "" {
			continue
		}
		in, err := os.Open(filepath.Join(k.Dir, date, r.Name+".zip"))
		if err != nil {
			return err
		}
		// They are compressed already.
		out, err := zw.CreateHeader(&zip.FileHeader{Name: r.Name + ".zip", Method: zip.Store, Modified: day.At})
		if err == nil {
			_, err = io.Copy(out, in)
		}
		in.Close()
		if err != nil {
			return err
		}
	}
	return zw.Close()
}
