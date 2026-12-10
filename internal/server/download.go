package server

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"

	"github.com/OCM-digital/sprintless/internal/tools"
)

// SumHeader carries the SHA-256 of the tool the server hands out, so a
// machine can tell whether it has that one already without downloading it.
const SumHeader = "X-Sprintless-Sum"

// shelf is the tool, built for each kind of machine, as files to hand out.
// The builds the server carries are unpacked the first time they are asked
// for; without any, the server hands out the program it runs as, for the
// kind of machine it runs on.
type shelf struct {
	mu    sync.Mutex
	dir   string
	files map[string]tool
}

type tool struct {
	path, sum string
	at        int64 // when the file was changed, for the program the server runs as
}

// get returns the tool for a platform, such as darwin-arm64.
func (s *shelf) get(platform string) (tool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.files == nil {
		s.files = map[string]tool{}
	}
	if !tools.Bundled() {
		if platform != runtime.GOOS+"-"+runtime.GOARCH {
			return tool{}, os.ErrNotExist
		}
		exe, err := os.Executable()
		if err != nil {
			return tool{}, err
		}
		info, err := os.Stat(exe)
		if err != nil {
			return tool{}, err
		}
		// A server that is being worked on is built again while it runs.
		if t, ok := s.files[platform]; ok && t.at == info.ModTime().UnixNano() {
			return t, nil
		}
		sum, err := sumOf(exe)
		if err != nil {
			return tool{}, err
		}
		t := tool{path: exe, sum: sum, at: info.ModTime().UnixNano()}
		s.files[platform] = t
		return t, nil
	}
	if t, ok := s.files[platform]; ok {
		return t, nil
	}
	if !slices.Contains(tools.Platforms, platform) {
		return tool{}, os.ErrNotExist
	}
	in, ok := tools.Open(platform)
	if !ok {
		return tool{}, os.ErrNotExist
	}
	defer in.Close()
	if s.dir == "" {
		dir, err := os.MkdirTemp("", "sprintless-tools-")
		if err != nil {
			return tool{}, err
		}
		s.dir = dir
	}
	path := filepath.Join(s.dir, "sprintless-"+platform)
	out, err := os.Create(path)
	if err != nil {
		return tool{}, err
	}
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, sum), in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return tool{}, err
	}
	t := tool{path: path, sum: hex.EncodeToString(sum.Sum(nil))}
	s.files[platform] = t
	return t, nil
}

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
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// serve hands out the tool for the platform the request names, or for the
// server's own when it names none, as the tool did before it said.
func (s *shelf) serve(w http.ResponseWriter, r *http.Request) {
	platform := r.URL.Query().Get("platform")
	if platform == "" {
		platform = runtime.GOOS + "-" + runtime.GOARCH
	}
	t, err := s.get(platform)
	if os.IsNotExist(err) {
		http.Error(w, fmt.Sprintf("This server has no sprintless for %s.", platform), http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "The server cannot find the sprintless it hands out: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set(SumHeader, t.sum)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="sprintless"`)
	http.ServeFile(w, r, t.path)
}
