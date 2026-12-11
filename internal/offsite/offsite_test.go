package offsite

import (
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// bucket stands in for an object store: it keeps what it is given, and
// refuses what is not signed.
type bucket struct {
	mu      sync.Mutex
	objects map[string][]byte
	made    map[string]time.Time
}

func (b *bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=key/") || r.Header.Get("x-amz-content-sha256") == "" {
		http.Error(w, "<Error><Code>AccessDenied</Code><Message>not signed</Message></Error>", http.StatusForbidden)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/setups")
	key = strings.TrimPrefix(key, "/")
	switch {
	case r.Method == "PUT":
		b.objects[key], _ = io.ReadAll(r.Body)
		if _, had := b.made[key]; !had {
			b.made[key] = time.Now()
		}
	case r.Method == "DELETE":
		delete(b.objects, key)
	case key == "":
		type entry struct {
			Key          string
			Size         int
			LastModified time.Time
		}
		var list struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []entry
		}
		for k, data := range b.objects {
			if strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
				list.Contents = append(list.Contents, entry{k, len(data), b.made[k]})
			}
		}
		sort.Slice(list.Contents, func(i, j int) bool { return list.Contents[i].Key < list.Contents[j].Key })
		xml.NewEncoder(w).Encode(list)
	default:
		data, ok := b.objects[key]
		if !ok {
			http.Error(w, "<Error><Code>NoSuchKey</Code></Error>", http.StatusNotFound)
			return
		}
		w.Write(data)
	}
}

// A backup is made when something has changed, opens only with its
// passphrase, and puts every file back where it was.
func TestBackupAndRestore(t *testing.T) {
	b := &bucket{objects: map[string][]byte{}, made: map[string]time.Time{}}
	srv := httptest.NewServer(b)
	defer srv.Close()
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	state, key := write("state.json", `{"projects":[]}`), write("app.pem", "the key")
	t.Chdir(dir)
	set := true
	c := Config{Store: &S3{Endpoint: srv.URL, Bucket: "setups", AccessKey: "key", SecretKey: "secret"}, Prefix: "sprintless-acme/", Passphrase: "correct horse", Days: 30}
	k := &Keeper{
		Config: func() (Config, bool) { return c, set },
		Org:    "acme",
		Files: func() []File {
			return []File{{Path: "state.json", What: "the state"}, {Path: key, What: "the key"}, {Path: "not-there.vault", What: "the vault"}}
		},
		Log: t.Logf,
	}
	// Until an administrator has said where they go, there are none.
	set = false
	if _, err := k.Backup(true); err == nil || k.Status().On {
		t.Errorf("a backup was made to nowhere: %v %+v", err, k.Status())
	}
	set = true
	first, err := k.Backup(false)
	if err != nil || first == "" {
		t.Fatalf("the first backup: %q %v", first, err)
	}
	// Nothing has changed, so there is nothing new to keep.
	if again, err := k.Backup(false); err != nil || again != "" {
		t.Errorf("a backup of the same was made: %q %v", again, err)
	}
	if strings.Contains(string(b.objects[first]), "the key") || strings.Contains(string(b.objects[first]), "projects") {
		t.Error("the backup can be read without its passphrase")
	}
	if s := k.Status(); s.Name != first || s.Problem != "" || s.Where == "" || !s.On {
		t.Errorf("the status: %+v", s)
	}

	all, err := Backups(c.Store, c.Prefix)
	if err != nil || len(all) != 1 || all[0].Key != first {
		t.Fatalf("the backups there are: %+v %v", all, err)
	}
	data, err := c.Store.Get(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Unpack(data, "wrong"); err == nil {
		t.Error("a backup was opened with another passphrase")
	}
	m, err := Unpack(data, "correct horse")
	if err != nil || len(m.Files) != 2 || m.Org != "acme" {
		t.Fatalf("what the backup holds: %+v %v", m, err)
	}

	// On a new machine the files go where they were: the one the server
	// named from where it was started under the folder, the other at its place.
	os.Remove(key)
	os.WriteFile(state, []byte("something else"), 0o600)
	to := filepath.Join(t.TempDir(), "new")
	if _, err := Restore(m, to, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(to, "state.json")); string(got) != `{"projects":[]}` {
		t.Errorf("the state that was put back: %q", got)
	}
	if got, _ := os.ReadFile(key); string(got) != "the key" {
		t.Errorf("the key that was put back: %q", got)
	}
	if info, err := os.Stat(key); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the key can be read by others: %v %v", info, err)
	}
	// What is there already, with something else in it, is not written over unasked.
	if _, err := Restore(m, dir, false); err == nil {
		t.Error("a file that was there was written over")
	}
	if _, err := Restore(m, dir, true); err != nil {
		t.Error(err)
	}

	// Old backups go, but for the newest ones.
	b.mu.Lock()
	for i := range kept + 3 {
		name := c.Prefix + time.Date(2020, 1, 1+i, 0, 0, 0, 0, time.UTC).Format("2006-01-02T15-04-05Z") + Ending
		b.objects[name], b.made[name] = []byte("old"), time.Date(2020, 1, 1+i, 0, 0, 0, 0, time.UTC)
	}
	b.mu.Unlock()
	os.WriteFile(state, []byte(`{"projects":["webshop"]}`), 0o600)
	if name, err := k.Backup(false); err != nil || name == "" {
		t.Fatalf("a backup of what changed: %q %v", name, err)
	}
	if all, _ := Backups(c.Store, c.Prefix); len(all) != kept {
		t.Errorf("%d backups are kept, not %d", len(all), kept)
	}

	// A store that says no is said, with why.
	// Another passphrase is another backup, though the files are the same.
	c.Passphrase = "another passphrase"
	if name, err := k.Backup(false); err != nil || name == "" {
		t.Errorf("a new passphrase made no new backup: %q %v", name, err)
	}
	c.Store.AccessKey = "other"
	if _, err := k.Backup(true); err == nil || !strings.Contains(k.Status().Problem, "AccessDenied") {
		t.Errorf("a refusal was not told of: %v %+v", err, k.Status())
	}
}
