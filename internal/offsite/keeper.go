package offsite

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Ending is how a backup's name in the object store ends.
const Ending = ".sprintless-backup"

// Keeper keeps a copy of the server's setup in an object store: a new one
// whenever something has changed since the last, and the old ones for a
// number of days.
type Keeper struct {
	// Config says where the backups go right now, and reports false when
	// that has not been set: an administrator can set it at any time.
	Config func() (Config, bool)
	// Files says which files make up the setup right now.
	Files   func() []File
	Org     string
	Version string
	Log     func(format string, args ...any)

	mu     sync.Mutex
	last   string // the sum of what the last backup holds
	status Status
}

// Config is where the backups go and what they are locked with.
type Config struct {
	Store      *S3
	Prefix     string // what every backup's name starts with, such as sprintless-acme/
	Passphrase string
	// Days is how long a backup is kept. The newest ones are kept however old.
	Days int
}

// Status is how the backups are going, for an administrator.
type Status struct {
	// On is false until an administrator has said where the backups go.
	On      bool      `json:"on"`
	Where   string    `json:"where"`
	Last    time.Time `json:"last"`           // when the newest backup was made
	Name    string    `json:"name,omitempty"` // what it is called in the store
	Size    int       `json:"size,omitempty"`
	Checked time.Time `json:"checked"`           // when it was last seen that nothing had changed, or a backup was made
	Problem string    `json:"problem,omitempty"` // why the last try failed
}

// Status returns how the backups are going.
func (k *Keeper) Status() Status {
	k.mu.Lock()
	defer k.mu.Unlock()
	s := k.status
	if c, ok := k.Config(); ok {
		s.On, s.Where = true, c.Store.Where()
	} else {
		s = Status{}
	}
	return s
}

// Run makes a backup now and then looks every so often whether something
// has changed since, until ctx ends.
func (k *Keeper) Run(ctx context.Context, every time.Duration) {
	for {
		if c, ok := k.Config(); ok {
			if _, err := k.Backup(false); err != nil {
				k.Log("The server's setup was not backed up to %s: %v", c.Store.Where(), err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// Backup makes a backup when something has changed since the last one, or
// whenever always is set, and returns what it is called. It returns nothing
// when there was nothing new to keep.
func (k *Keeper) Backup(always bool) (string, error) {
	name, err := k.backup(always)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.status.Problem = ""
	if err != nil {
		k.status.Problem = err.Error()
	} else {
		k.status.Checked = time.Now().UTC()
	}
	return name, err
}

func (k *Keeper) backup(always bool) (string, error) {
	c, ok := k.Config()
	if !ok {
		return "", errors.New("nobody has said where the server's setup is backed up to. An administrator does, on the administration page")
	}
	files, err := Read(k.Files())
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", fmt.Errorf("there is nothing to back up yet")
	}
	// Somewhere else, or locked with something else, it is a backup to make.
	sum := Sum(files) + " in " + c.Store.Where() + " " + c.Prefix + fmt.Sprintf(" %x", sha256.Sum256([]byte(c.Passphrase)))
	k.mu.Lock()
	same := sum == k.last
	k.mu.Unlock()
	if same && !always {
		return "", nil
	}
	now := time.Now().UTC()
	host, _ := os.Hostname()
	folder, _ := os.Getwd()
	data, err := Pack(Manifest{Made: now, Host: host, Org: k.Org, Folder: folder, Version: k.Version, Files: files}, c.Passphrase)
	if err != nil {
		return "", err
	}
	name := c.Prefix + now.Format("2006-01-02T15-04-05Z") + Ending
	if err := c.Store.Put(name, data); err != nil {
		return "", err
	}
	k.mu.Lock()
	k.last = sum
	k.status.Last, k.status.Name, k.status.Size = now, name, len(data)
	k.mu.Unlock()
	if k.Log != nil {
		k.Log("Backed up the server's setup to %s as %s (%d files, %d kB, locked with the passphrase)", c.Store.Where(), name, len(files), (len(data)+1023)/1024)
	}
	if err := prune(c, now); err != nil && k.Log != nil {
		k.Log("Old backups of the server's setup were not removed: %v", err)
	}
	return name, nil
}

// kept is how many of the newest backups stay however old they are.
const kept = 10

// prune removes the backups that are older than Days, but for the newest.
func prune(c Config, now time.Time) error {
	if c.Days <= 0 {
		return nil
	}
	all, err := Backups(c.Store, c.Prefix)
	if err != nil {
		return err
	}
	for i, o := range all {
		if i >= len(all)-kept || now.Sub(o.Modified) < time.Duration(c.Days)*24*time.Hour {
			continue
		}
		if err := c.Store.Delete(o.Key); err != nil {
			return err
		}
	}
	return nil
}

// Backups returns the backups in the store, the oldest first.
func Backups(store *S3, prefix string) ([]Object, error) {
	all, err := store.List(prefix)
	if err != nil {
		return nil, err
	}
	var backups []Object
	for _, o := range all {
		if strings.HasSuffix(o.Key, Ending) {
			backups = append(backups, o)
		}
	}
	// Their names are the time they were made, so by name is by age.
	sort.Slice(backups, func(i, j int) bool { return backups[i].Key < backups[j].Key })
	return backups, nil
}
