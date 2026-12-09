// Package agent is the part of sprintless that lives on a developer's
// machine. It keeps one folder per project, switches it to the change the
// developer is working on, runs the checks that belong to local development
// and tells the Sprintless server how it goes.
package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// Config is what the tool remembers between runs: which server it talks to,
// who the developer is, what this machine is called and where projects live.
type Config struct {
	Server  string `json:"server"`
	User    string `json:"user"`
	Machine string `json:"machine"`
	Root    string `json:"root"` // a project with no folder of its own is kept in here
	// Folders are the projects the developer has picked a folder for.
	Folders map[string]string `json:"folders,omitempty"`
	// Token says who this machine belongs to, on a server people sign in to.
	Token string `json:"token,omitempty"`
}

func configDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sprintless"), nil
}

// ErrNotConnected means `sprintless connect` has not been run on this machine.
var ErrNotConnected = errors.New("this machine is not connected to a Sprintless server yet")

// LoadConfig reads the configuration written by `sprintless connect`.
func LoadConfig() (Config, error) {
	var c Config
	dir, err := configDir()
	if err != nil {
		return c, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c, ErrNotConnected
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(data, &c)
}

// Save writes the configuration for the next run.
func (c Config) Save() error {
	dir, err := configDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(filepath.Join(dir, "config.json"), append(data, '\n'), 0o600)
}

// Lock makes sure only one agent works in the project folders at a time. With
// wait it blocks until the other one is gone; without, ok is false when
// another agent is running. The lock is let go when the program ends.
func Lock(wait bool) (ok bool, err error) {
	dir, err := configDir()
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "agent.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return false, err
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return false, nil
		}
		return false, err
	}
	return true, nil // f stays open, and locked, for as long as the program runs
}
