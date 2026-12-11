package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/internal/offsite"
)

// An administrator says where the setup is backed up to. Saving makes a
// backup right away and tells the passphrase once; the secrets never come back.
func TestSetupBackupIsSetOnTheAdministrationPage(t *testing.T) {
	var mu sync.Mutex
	kept := map[string][]byte{}
	bucket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "PUT" {
			kept[r.URL.Path], _ = io.ReadAll(r.Body)
			return
		}
		w.Write([]byte("<ListBucketResult></ListBucketResult>"))
	}))
	defer bucket.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	store, err := model.OpenStore(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	keeper := &offsite.Keeper{
		Config: func() (offsite.Config, bool) {
			b := store.SetupBackup()
			return offsite.Config{Store: &offsite.S3{Endpoint: b.Endpoint, Bucket: b.Bucket, AccessKey: b.AccessKey, SecretKey: b.SecretKey}, Prefix: "sprintless-acme/", Passphrase: b.Passphrase, Days: b.Days}, b.Ready()
		},
		Files: func() []offsite.File { return []offsite.File{{Path: path, What: "the state"}} },
		Log:   t.Logf,
	}
	srv := httptest.NewServer(NewWith(store, nil, nil, Options{Offsite: keeper}))
	defer srv.Close()
	type answer struct {
		Error      string
		Passphrase string
		Offsite    offsite.Status
		Setup      model.SetupBackupView
	}
	ask := func(method, path string, body any) (answer, string) {
		t.Helper()
		data, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "a browser")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		var a answer
		json.Unmarshal(raw, &a)
		return a, string(raw)
	}
	if a, _ := ask("GET", "/api/backups", nil); a.Offsite.On || a.Setup.Ready {
		t.Fatalf("before anything is set: %+v", a)
	}
	settings := map[string]any{"endpoint": bucket.URL, "bucket": "setups", "accessKey": "access", "secretKey": "very-secret", "days": 14}
	a, raw := ask("PUT", "/api/backups/setup", settings)
	if a.Error != "" || len(a.Passphrase) < 30 || !a.Offsite.On || a.Offsite.Name == "" || a.Offsite.Problem != "" || !a.Setup.Ready || a.Setup.Days != 14 {
		t.Fatalf("after saving: %s", raw)
	}
	if strings.Contains(raw, "very-secret") {
		t.Error("the secret key came back")
	}
	mu.Lock()
	n := len(kept)
	mu.Unlock()
	if n != 1 {
		t.Errorf("%d backups were made on saving, not one", n)
	}
	// Looked at again, neither secret is told.
	if again, raw := ask("GET", "/api/backups", nil); again.Passphrase != "" || strings.Contains(raw, a.Passphrase) || strings.Contains(raw, "very-secret") {
		t.Errorf("the secrets are told again: %s", raw)
	}
	// A new passphrase is told once too, and what is kept on disk has it.
	fresh, _ := ask("POST", "/api/backups/setup/passphrase", nil)
	if fresh.Passphrase == "" || fresh.Passphrase == a.Passphrase {
		t.Errorf("a new passphrase: %+v", fresh)
	}
	if on, _ := os.ReadFile(path); !strings.Contains(string(on), fresh.Passphrase) {
		t.Error("the new passphrase was not kept")
	}
	if now, _ := ask("POST", "/api/backups/setup", nil); now.Error != "" || now.Offsite.Name == "" {
		t.Errorf("a backup made now: %+v", now)
	}
	// Stopped, the server forgets it all.
	if off, _ := ask("PUT", "/api/backups/setup", map[string]any{}); off.Offsite.On || off.Setup.SecretKeySet || off.Setup.PassphraseSet {
		t.Errorf("after stopping: %+v", off)
	}
}
