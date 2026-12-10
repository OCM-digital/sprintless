package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// A machine gets the build the server hands out for its kind, only when it
// has another one.
func TestUpdate(t *testing.T) {
	build := []byte("the new sprintless")
	sum := sha256.Sum256(build)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("platform") != Platform() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set(sumHeader, hex.EncodeToString(sum[:]))
		if r.Method == "GET" {
			w.Write(build)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	path := filepath.Join(t.TempDir(), "sprintless")
	if err := os.WriteFile(path, []byte("the old sprintless"), 0o755); err != nil {
		t.Fatal(err)
	}
	old, _ := fileSum(path)
	self := Self{Path: path, Sum: old}
	if newer, err := c.Newer(self); err != nil || !newer {
		t.Fatalf("newer: %v %v", newer, err)
	}
	if err := c.Update(self); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(build) {
		t.Fatalf("after the update: %q", got)
	}
	self.Sum, _ = fileSum(path)
	if newer, err := c.Newer(self); err != nil || newer {
		t.Errorf("after the update it is still newer: %v %v", newer, err)
	}
}
