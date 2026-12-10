package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// sumHeader is where the server tells which build of the tool it hands out.
const sumHeader = "X-Sprintless-Sum"

// Platform is the kind of machine this is, as the server names the builds of
// the tool: the system and the chip, such as darwin-arm64.
func Platform() string { return runtime.GOOS + "-" + runtime.GOARCH }

// ErrNotInstalled is for a sprintless that runs from somewhere it is not
// kept, such as `go run`, which there is no point in replacing.
var ErrNotInstalled = errors.New("this sprintless is not an installed one")

// Self is this program as it is installed: where it is, and which build.
type Self struct {
	Path string
	Sum  string // hex SHA-256 of the file
}

// Installed returns this program as it is installed.
func Installed() (Self, error) {
	exe, err := os.Executable()
	if err != nil {
		return Self{}, err
	}
	// Installed through a link, it is the file the link points at that changes.
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return Self{}, err
	}
	// One the Sprintless server put in a development environment it keeps
	// is the server's to replace.
	if strings.Contains(exe, string(filepath.Separator)+"go-build") || Managed() {
		return Self{}, ErrNotInstalled
	}
	sum, err := fileSum(exe)
	return Self{Path: exe, Sum: sum}, err
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func (c *Client) toolRequest(method string) (*http.Request, error) {
	req, err := http.NewRequest(method, c.Server+"/download/sprintless?platform="+Platform(), nil)
	if err == nil {
		c.sign(req)
	}
	return req, err
}

// Newer reports whether the server hands out another build of the tool for
// this kind of machine than this one.
func (c *Client) Newer(self Self) (bool, error) {
	req, err := c.toolRequest("HEAD")
	if err != nil {
		return false, err
	}
	res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return false, fmt.Errorf("the Sprintless server at %s does not answer", c.Server)
	}
	res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return false, fmt.Errorf("the server has no sprintless for %s", Platform())
	case res.StatusCode != http.StatusOK:
		return false, fmt.Errorf("the server has no sprintless to hand out: it answered %s", res.Status)
	}
	theirs := res.Header.Get(sumHeader)
	// A server from before it told which build it has is left alone.
	return theirs != "" && theirs != self.Sum, nil
}

// Update puts the tool the server hands out for this kind of machine in
// place of this one. What runs keeps being the old one until it is started
// again.
func (c *Client) Update(self Self) error {
	req, err := c.toolRequest("GET")
	if err != nil {
		return err
	}
	// The program is some megabytes, so it gets longer than a question does.
	res, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return fmt.Errorf("the Sprintless server at %s does not answer", c.Server)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the server has no sprintless for %s: it answered %s", Platform(), res.Status)
	}
	// The new one is written next to the old, so it can take its place in one
	// step: a download that stops halfway leaves the old one as it was.
	next, err := os.CreateTemp(filepath.Dir(self.Path), ".sprintless-update-*")
	if err != nil {
		return fmt.Errorf("sprintless cannot be replaced where it is, in %s: %w", filepath.Dir(self.Path), err)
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
	if want := res.Header.Get(sumHeader); want != "" && want != hex.EncodeToString(sum.Sum(nil)) {
		return errors.New("what was downloaded is not what the server said it would be")
	}
	if err := os.Chmod(next.Name(), 0o755); err != nil {
		return err
	}
	return os.Rename(next.Name(), self.Path)
}
