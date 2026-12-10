package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/OCM-digital/sprintless/internal/agent"
)

// How often a running sprintless asks the server whether it has a newer one.
const updateEvery = 5 * time.Minute

// runUpdate replaces this program with the one the server hands out for this
// kind of machine. sprintless does so by itself when it starts and while it
// runs; this is for doing it now.
func runUpdate() error {
	cfg, err := agent.LoadConfig()
	if err != nil {
		return err
	}
	retireService()
	self, err := agent.Installed()
	if err != nil {
		return err
	}
	client := agent.NewClient(cfg.Server, cfg.Token)
	newer, err := client.Newer(self)
	if err != nil {
		return err
	}
	if !newer {
		fmt.Println("Already up to date: this is the sprintless the server has.")
		return nil
	}
	fmt.Printf("Updating sprintless to the one %s has\n", client.Server)
	if err := client.Update(self); err != nil {
		return err
	}
	fmt.Printf("Updated %s. A sprintless that is open updates itself within %s.\n", agent.ShortPath(self.Path), updateEvery)
	return nil
}

// updateFirst puts the newer sprintless in place before anything else is
// done, and starts it in place of this one. When there is none, or the server
// cannot be asked, this one goes on as it is.
func updateFirst(cfg agent.Config) {
	self, err := agent.Installed()
	if err != nil {
		return
	}
	client := agent.NewClient(cfg.Server, cfg.Token)
	if newer, err := client.Newer(self); err != nil || !newer {
		return
	}
	fmt.Printf("Updating sprintless to the one %s has …\n", client.Server)
	if err := client.Update(self); err != nil {
		fmt.Fprintf(os.Stderr, "Could not update: %v. Going on with this one.\n", err)
		return
	}
	restart(self)
}

// restart starts the installed sprintless again in place of this one, with
// the same arguments. What this one holds open, such as the agent's lock, is
// let go of on the way.
func restart(self agent.Self) {
	err := syscall.Exec(self.Path, os.Args, os.Environ())
	fmt.Fprintf(os.Stderr, "Updated, but could not start the new sprintless: %v. Start it again yourself.\n", err)
	os.Exit(1)
}

// keepUpdated asks the server every so often whether it has a newer
// sprintless, and when it has, puts it in place and starts it in place of
// this one. It is for `sprintless agent`, which shows nothing; the window
// does the same and shows it.
//
// stop ends the agent's work first and waits until it has: the local servers
// it started are stopped with it. Left running, they would hold on to their
// ports, and the new sprintless could not start them again.
func keepUpdated(cfg agent.Config, say func(string), stop func()) {
	self, err := agent.Installed()
	if err != nil {
		return
	}
	client := agent.NewClient(cfg.Server, cfg.Token)
	for range time.Tick(updateEvery) {
		if newer, err := client.Newer(self); err != nil || !newer {
			continue
		}
		say("Updating sprintless to the one " + client.Server + " has")
		if err := client.Update(self); err != nil {
			say("Could not update sprintless: " + err.Error())
			continue
		}
		stop()
		restart(self)
	}
}

// retireService stops and removes the agent that ran in the background
// before sprintless did its work only while it is open. Nothing is done on a
// machine that never had one.
func retireService() {
	if runtime.GOOS != "linux" {
		return
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	unit := filepath.Join(dir, "systemd", "user", "sprintless-agent.service")
	if _, err := os.Stat(unit); errors.Is(err, os.ErrNotExist) || err != nil {
		return
	}
	exec.Command("systemctl", "--user", "disable", "--now", "sprintless-agent.service").Run()
	if os.Remove(unit) == nil {
		exec.Command("systemctl", "--user", "daemon-reload").Run()
		fmt.Println("The sprintless agent no longer runs in the background: sprintless does its work while it is open.")
	}
}
