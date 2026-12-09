package main

import (
	"crypto/sha256"
	"debug/elf"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/OCM-digital/sprintless/internal/agent"
)

// runUpdate replaces this program with the one the server hands out. The
// server gives the tool as its own binary, so the latest there is, is the one
// the server runs. Nothing is changed when the two are the same already.
func runUpdate() error {
	cfg, err := agent.LoadConfig()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Installed through a link, it is the file the link points at that changes.
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	client := agent.NewClient(cfg.Server, cfg.Token)

	fmt.Printf("Asking %s for its sprintless\n", client.Server)
	req, err := http.NewRequest("GET", client.Server+"/download/sprintless", nil)
	if err != nil {
		return err
	}
	if client.Token != "" {
		req.Header.Set("Authorization", "Bearer "+client.Token)
	}
	// The program is some megabytes, so it gets longer than a question does.
	res, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return fmt.Errorf("the Sprintless server at %s does not answer", client.Server)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the server has no sprintless to hand out: it answered %s", res.Status)
	}

	// The new one is written next to the old, so it can take its place in one
	// step: a download that stops halfway leaves the old one as it was.
	next, err := os.CreateTemp(filepath.Dir(exe), ".sprintless-update-*")
	if err != nil {
		return fmt.Errorf("sprintless cannot be replaced where it is, in %s: %w", filepath.Dir(exe), err)
	}
	defer os.Remove(next.Name()) // nothing is left there once it has taken the old one's place
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(next, sum), res.Body)
	if closeErr := next.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("the download stopped before it was done: %w", err)
	}

	mine, err := sumOf(exe)
	if err != nil {
		return err
	}
	if string(sum.Sum(nil)) == mine {
		fmt.Println("Already up to date: this is the sprintless the server has.")
		return nil
	}
	// The server hands out the program it runs itself, which may be made for
	// another kind of machine than this one.
	theirs, err := machineOf(next.Name())
	if err != nil {
		return fmt.Errorf("what the server handed out is not a program for Linux: %w", err)
	}
	if ours, err := machineOf(exe); err == nil && ours != theirs {
		return fmt.Errorf("the server only has sprintless for %s, and this machine is %s", theirs, ours)
	}
	if err := os.Chmod(next.Name(), 0o755); err != nil {
		return err
	}
	if err := os.Rename(next.Name(), exe); err != nil {
		return err
	}
	fmt.Printf("Updated %s to the sprintless of %s.\n", agent.ShortPath(exe), client.Server)

	// A program that runs keeps being the old one until it is started again.
	const service = "sprintless-agent.service"
	if exec.Command("systemctl", "--user", "is-active", "--quiet", service).Run() == nil {
		if out, err := exec.Command("systemctl", "--user", "restart", service).CombinedOutput(); err != nil {
			fmt.Printf("The agent in the background still runs the old one: %s\n", out)
		} else {
			fmt.Println("The agent in the background was started again on the new one.")
		}
	} else {
		fmt.Println("A sprintless that is open, or an agent you started yourself, is the old one until it is started again.")
	}
	return nil
}

// sumOf is the SHA-256 of what is in a file.
func sumOf(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return string(sum.Sum(nil)), nil
}

// machineOf is the kind of processor a program is made for.
func machineOf(path string) (elf.Machine, error) {
	f, err := elf.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return f.Machine, nil
}
