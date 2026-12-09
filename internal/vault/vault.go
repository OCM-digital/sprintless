// Package vault keeps the secrets of environments: names and values, such
// as an API key a site needs. They are kept in a file of their own, where
// every value is encrypted with a key that only its environment has, and
// that key with the master key, which is kept somewhere else.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// LogKept is how many of the latest things that happened are remembered.
const LogKept = 2000

// What can happen to the secrets of an environment.
const (
	Viewed  = "viewed"
	Changed = "changed"
	Fetched = "fetched" // by the sprintless tool, to write a .env file
	Copied  = "copied"  // to GitHub, for what runs in GitHub Actions
)

// Entry is one thing that happened to the secrets of an environment. It
// never holds a value.
type Entry struct {
	At      time.Time `json:"at"`
	By      string    `json:"by,omitempty"`
	Project string    `json:"project"`
	Env     string    `json:"env"`
	What    string    `json:"what"`
	// Changed: the names that were added, given a new value or removed.
	Names []string `json:"names,omitempty"`
}

// environment is what the file holds for one environment.
type environment struct {
	Key     string            `json:"key"`    // its own key, encrypted with the master key
	Values  map[string]string `json:"values"` // each encrypted with its own key
	Version int               `json:"version"`
}

type file struct {
	Environments map[string]*environment `json:"environments"`
	Log          []Entry                 `json:"log"`
}

// Vault is the secrets of every environment of every project.
type Vault struct {
	mu     sync.Mutex
	path   string
	master cipher.AEAD
	data   file
}

// ErrKey is for a vault that was written with another master key.
var ErrKey = errors.New("the vault cannot be read with this key")

// NewKey makes a master key.
func NewKey() string {
	key := make([]byte, 32)
	rand.Read(key)
	return base64.StdEncoding.EncodeToString(key)
}

// LoadKey reads the master key from a file, and makes both when there is no
// such file yet. Only the owner of the file can read it.
func LoadKey(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		return strings.TrimSpace(string(data)), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	key := NewKey()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	return key, os.WriteFile(path, []byte(key+"\n"), 0o600)
}

func aead(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// seal encrypts text. about is what it belongs to: a value that is moved to
// another name or another environment cannot be opened there.
func seal(a cipher.AEAD, text []byte, about string) string {
	nonce := make([]byte, a.NonceSize())
	rand.Read(nonce)
	return base64.StdEncoding.EncodeToString(a.Seal(nonce, nonce, text, []byte(about)))
}

func open(a cipher.AEAD, sealed, about string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(data) < a.NonceSize() {
		return nil, ErrKey
	}
	text, err := a.Open(nil, data[:a.NonceSize()], data[a.NonceSize():], []byte(about))
	if err != nil {
		return nil, ErrKey
	}
	return text, nil
}

// Open returns the vault kept in the file at path, which need not be there
// yet. The master key is 32 bytes in base64, as NewKey makes them. With no
// path, nothing is kept between runs.
func Open(path, key string) (*Vault, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(key))
	if err != nil || len(raw) != 32 {
		return nil, errors.New("the vault's key must be 32 bytes in base64")
	}
	master, err := aead(raw)
	if err != nil {
		return nil, err
	}
	v := &Vault{path: path, master: master, data: file{Environments: map[string]*environment{}}}
	if path == "" {
		return v, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return v, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &v.data); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if v.data.Environments == nil {
		v.data.Environments = map[string]*environment{}
	}
	// Better to refuse to start than to find out when a secret is asked for.
	for id, e := range v.data.Environments {
		if _, err := open(master, e.Key, id); err != nil {
			return nil, fmt.Errorf("%s: %w", path, ErrKey)
		}
	}
	return v, nil
}

func id(project, env string) string { return project + "/" + env }

// save writes the file. It is called with the lock held.
func (v *Vault) save() error {
	if v.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(v.data, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(v.path), 0o755); err != nil {
		return err
	}
	// Written beside the file and moved over it, so a crash leaves the old one.
	if err := os.WriteFile(v.path+".new", data, 0o600); err != nil {
		return err
	}
	return os.Rename(v.path+".new", v.path)
}

func (v *Vault) log(e Entry) {
	e.At = time.Now().UTC()
	v.data.Log = append(v.data.Log, e)
	if n := len(v.data.Log); n > LogKept {
		v.data.Log = slices.Delete(v.data.Log, 0, n-LogKept)
	}
}

// key returns the key of an environment, opened.
func (v *Vault) key(e *environment, about string) (cipher.AEAD, error) {
	raw, err := open(v.master, e.Key, about)
	if err != nil {
		return nil, err
	}
	return aead(raw)
}

// Get returns the secrets of an environment, and records who asked and what
// for: Viewed or Fetched.
func (v *Vault) Get(project, env, by, what string) (map[string]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := map[string]string{}
	if e := v.data.Environments[id(project, env)]; e != nil {
		key, err := v.key(e, id(project, env))
		if err != nil {
			return nil, err
		}
		for name, sealed := range e.Values {
			text, err := open(key, sealed, id(project, env)+"/"+name)
			if err != nil {
				return nil, err
			}
			out[name] = string(text)
		}
	}
	v.log(Entry{By: by, Project: project, Env: env, What: what})
	return out, v.save()
}

// Set replaces the secrets of an environment and returns the names that
// were added, given a new value or removed.
func (v *Vault) Set(project, env, by string, values map[string]string) ([]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	about := id(project, env)
	e := v.data.Environments[about]
	if e == nil {
		raw := make([]byte, 32)
		rand.Read(raw)
		e = &environment{Key: seal(v.master, raw, about), Values: map[string]string{}}
	}
	key, err := v.key(e, about)
	if err != nil {
		return nil, err
	}
	var names []string
	next := map[string]string{}
	for name, value := range values {
		// A value that stays the same keeps what it is encrypted as.
		if sealed, had := e.Values[name]; had {
			if old, err := open(key, sealed, about+"/"+name); err == nil && string(old) == value {
				next[name] = sealed
				continue
			}
		}
		next[name] = seal(key, []byte(value), about+"/"+name)
		names = append(names, name)
	}
	for name := range e.Values {
		if _, kept := values[name]; !kept {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	slices.Sort(names)
	e.Values = next
	e.Version++
	v.data.Environments[about] = e
	v.log(Entry{By: by, Project: project, Env: env, What: Changed, Names: names})
	return names, v.save()
}

// Names returns what the secrets of an environment are called.
func (v *Vault) Names(project, env string) []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	names := []string{}
	if e := v.data.Environments[id(project, env)]; e != nil {
		for name := range e.Values {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// Version tells how many times the secrets of an environment have changed.
func (v *Vault) Version(project, env string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	if e := v.data.Environments[id(project, env)]; e != nil {
		return e.Version
	}
	return 0
}

// Remove forgets the secrets of an environment, for one that is gone.
func (v *Vault) Remove(project, env string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.data.Environments[id(project, env)]; !ok {
		return nil
	}
	delete(v.data.Environments, id(project, env))
	return v.save()
}

// Log returns the latest things that happened to the secrets of an
// environment, newest first.
func (v *Vault) Log(project, env string, most int) []Entry {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []Entry{}
	for _, e := range slices.Backward(v.data.Log) {
		if e.Project == project && e.Env == env {
			if out = append(out, e); len(out) == most {
				break
			}
		}
	}
	return out
}
