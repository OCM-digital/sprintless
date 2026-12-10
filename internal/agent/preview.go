package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/OCM-digital/sprintless/internal/link"
)

// This is the tool's side of a preview: a change that is shown running on
// the Sprintless server, in a container of its own, to whoever is to look at
// it before it is merged. The server starts the container with PreviewServe
// as what it runs, and then has PreviewFetch put the change's code in it.
//
// They are two commands so that what lets git in to the repository is only
// ever in the hands of the one that fetches. The website that is started has
// none of it.

// previewMark is the file that says the code of a start is in the folder. It
// is kept with git's own files.
func previewMark(dir string) string { return filepath.Join(dir, ".git", "sprintless-preview") }

// PreviewFetch puts the latest commit of the change's branch in the folder,
// with the secrets of the preview environment as its .env file, and says
// which commit it is. What the folder holds from an earlier commit that git
// does not keep, such as installed packages, stays.
func PreviewFetch(out io.Writer) error {
	dir, start := os.Getenv(link.PreviewDirEnv), os.Getenv(link.PreviewStartEnv)
	remote, branch := os.Getenv(link.PreviewRemoteEnv), os.Getenv(link.PreviewBranchEnv)
	if dir == "" || remote == "" || branch == "" {
		return errors.New("this is run by the Sprintless server in the container of a preview")
	}
	ws := Workspace{Dir: dir}
	if !ws.Exists() {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if _, err := ws.git("init", "--quiet"); err != nil {
			return err
		}
	}
	os.Remove(previewMark(dir))
	for _, args := range [][]string{
		{"fetch", "--quiet", "--depth", "1", remote, "refs/heads/" + branch},
		{"checkout", "--quiet", "--force", "--detach", "FETCH_HEAD"},
	} {
		if _, err := ws.git(args...); err != nil {
			return err
		}
	}
	// The .env file is Sprintless's: written from the secrets, and taken
	// away again when there are none any more.
	if secrets := os.Getenv(link.PreviewSecretsEnv); secrets != "" {
		if _, err := ws.WriteEnv(os.Getenv(link.PreviewSecretsNameEnv), secrets); err != nil {
			return err
		}
	} else if old, err := os.ReadFile(filepath.Join(dir, ".env")); err == nil && strings.HasPrefix(string(old), envMark) {
		os.Remove(filepath.Join(dir, ".env"))
	}
	head := ws.Head()
	if err := os.WriteFile(previewMark(dir), []byte(start+"\n"+head+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Fprintln(out, head)
	return nil
}

// How long a preview waits for its code before it gives up.
const previewWaits = 5 * time.Minute

// PreviewServe is what a preview's container runs: it waits for the code,
// installs what the project needs with make setup, and runs the website
// with make up until that stops. What is asked on link.PreviewPort is passed on
// to the website. It tells what it does as it goes, for whoever waits.
func PreviewServe(ctx context.Context, out io.Writer) error {
	dir, start := os.Getenv(link.PreviewDirEnv), os.Getenv(link.PreviewStartEnv)
	if dir == "" {
		return errors.New("this is run by the Sprintless server in the container of a preview")
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}
	fmt.Fprintln(out, "Fetching the change")
	head, err := awaitPreviewCode(ctx, dir, start)
	if err != nil {
		return err
	}
	ws := Workspace{Dir: dir, Machine: "the Sprintless server"}
	if !ws.IsSetUp() {
		fmt.Fprintf(out, "Installing what the project needs, with make setup, for the commit %.7s\n", head)
		if err := ws.Setup(ctx); err != nil {
			return err
		}
	}
	listener, err := net.Listen("tcp", ":"+link.PreviewPort)
	if err != nil {
		return err
	}
	defer listener.Close()
	go forward(listener, net.JoinHostPort("localhost", port))

	fmt.Fprintf(out, "Starting the website, with make up, on the commit %.7s\n", head)
	up := exec.Command("make", "-C", dir, "--no-print-directory", "up")
	up.Stdout, up.Stderr = out, out
	up.Env = append(os.Environ(), "PORT="+port)
	// Its own process group, so stopping it stops what it started too.
	up.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := up.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New(noMake.Text(ws.Machine))
		}
		return err
	}
	done := make(chan error, 1)
	go func() { done <- up.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			return errors.New("make up stopped by itself")
		}
		return fmt.Errorf("make up stopped by itself: %w", err)
	case <-ctx.Done():
		syscall.Kill(-up.Process.Pid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(8 * time.Second):
			syscall.Kill(-up.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
}

// awaitPreviewCode waits until the code of this start is in the folder, and
// returns the commit it is.
func awaitPreviewCode(ctx context.Context, dir, start string) (string, error) {
	until := time.Now().Add(previewWaits)
	for {
		if data, err := os.ReadFile(previewMark(dir)); err == nil {
			if lines := strings.Split(string(data), "\n"); len(lines) >= 2 && lines[0] == start {
				return lines[1], nil
			}
		}
		if time.Now().After(until) {
			return "", errors.New("the code of the change never arrived from the Sprintless server")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// forward passes every connection that comes in on to an address on this
// machine, and what is answered back. A website that only listens to its own
// machine, as many do while they are developed, is reached all the same.
func forward(listener net.Listener, to string) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			local, err := net.DialTimeout("tcp", to, 5*time.Second)
			if err != nil {
				return
			}
			defer local.Close()
			done := make(chan struct{}, 2)
			pass := func(dst, src net.Conn) {
				io.Copy(dst, src)
				// The other side is told that no more comes this way.
				if half, ok := dst.(*net.TCPConn); ok {
					half.CloseWrite()
				}
				done <- struct{}{}
			}
			go pass(local, conn)
			go pass(conn, local)
			<-done
			<-done
		}()
	}
}
