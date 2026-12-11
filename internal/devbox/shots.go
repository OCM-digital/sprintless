package devbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

//go:embed shot.Dockerfile
var shotDockerfile []byte

// How large the window is a picture of a website is taken in, and how long
// the page gets to draw itself.
const (
	shotWindow = "1280,800"
	shotSettle = "6000" // milliseconds, as the page counts them
	shotMost   = 8 << 20
)

// The start of every PNG file.
var pngStart = []byte("\x89PNG\r\n\x1a\n")

// A project's ID is the name of its repository, and names the file its picture is kept in.
var shotName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// shotImage returns the image pictures are taken with, building it when it
// is not there.
func (m *Manager) shotImage(ctx context.Context) (string, error) {
	sum := sha256.Sum256(shotDockerfile)
	tag := "sprintless-shot:" + hex.EncodeToString(sum[:6])
	m.build.Lock()
	defer m.build.Unlock()
	if _, err := docker(ctx, nil, "image", "inspect", "--format", "{{.Id}}", tag); err == nil {
		return tag, nil
	}
	m.logf("Building the image pictures of running websites are taken with, %s. This takes a few minutes the first time", tag)
	if _, err := docker(ctx, shotDockerfile, "build", "--quiet", "--tag", tag, "-"); err != nil {
		return "", fmt.Errorf("the image could not be built: %w", err)
	}
	return tag, nil
}

func (p *Previews) shotPath(project string) string {
	if p.Shots == "" || !shotName.MatchString(project) {
		return ""
	}
	return filepath.Join(p.Shots, project+".png")
}

// Shot returns the file with the latest picture of a project's website as a
// preview showed it, and when it was taken. A project no preview has
// answered for has none.
func (p *Previews) Shot(project string) (path string, taken time.Time, ok bool) {
	path = p.shotPath(project)
	if path == "" {
		return "", taken, false
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return "", taken, false
	}
	return path, info.ModTime(), true
}

// shoot takes a picture of the website a preview's container serves, and
// keeps it as the picture of the project. The browser runs in a container
// of its own that shares the preview's network, so it asks the website where
// the website itself listens. A website that answers with an error is not
// pictured: the picture from before says more.
func (p *Previews) shoot(ctx context.Context, project string, c container) {
	path := p.shotPath(project)
	if path == "" {
		return
	}
	p.shooting.Lock()
	defer p.shooting.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	err := func() error {
		// Asked the way the server passes on what people ask it.
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+c.address+"/", nil)
		if err != nil {
			return err
		}
		req.Host = "localhost:3000"
		req.Header.Set("Accept", "text/html")
		res, err := (&http.Client{Timeout: 2 * time.Minute}).Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode >= 400 {
			return fmt.Errorf("its front page answers %d", res.StatusCode)
		}
		image, err := p.Boxes.shotImage(ctx)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		name := c.name + "-shot"
		docker(ctx, nil, "rm", "--force", name)
		browser := "chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage --hide-scrollbars --no-first-run" +
			" --window-size=" + shotWindow + " --virtual-time-budget=" + shotSettle +
			" --screenshot=/tmp/shot.png http://localhost:3000/ >/dev/null 2>&1; cat /tmp/shot.png"
		cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "--name", name, "--network", "container:"+c.name,
			"--label", "sprintless.org="+p.Boxes.Org, "--memory", "1g", "--pids-limit", "512", image, "sh", "-c", browser)
		var out, problem bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &problem
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("the browser: %v: %s", err, lastLine(problem.String()))
		}
		if !bytes.HasPrefix(out.Bytes(), pngStart) || out.Len() > shotMost {
			return fmt.Errorf("the browser gave no picture (%d bytes)", out.Len())
		}
		if err := os.MkdirAll(p.Shots, 0o755); err != nil {
			return err
		}
		// Written beside the file and moved over it, so nobody is served half a picture.
		if err := os.WriteFile(path+".new", out.Bytes(), 0o644); err != nil {
			return err
		}
		return os.Rename(path+".new", path)
	}()
	if err != nil {
		p.logf("No picture of %s was taken from the preview %s: %v", project, c.name, strings.TrimSpace(err.Error()))
		return
	}
	p.logf("Took a picture of %s from the preview %s", project, c.name)
}
