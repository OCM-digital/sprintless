package model

import (
	"errors"
	"path/filepath"
	"testing"
)

// Where the setup is backed up to is set by an administrator. The passphrase
// is made by Sprintless and told once; the secrets are never shown again and
// stay when they are not typed anew.
func TestSetupBackupSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := OpenStore(path, &fakeForge{})
	if err != nil {
		t.Fatal(err)
	}
	if v := s.SetupBackupSettings(); v.Ready || v.Days != SetupBackupDays {
		t.Fatalf("before anything is set: %+v", v)
	}
	for what, b := range map[string]SetupBackup{
		"an address that is not one": {Endpoint: "objects", Bucket: "b", AccessKey: "a", SecretKey: "s"},
		"no secret key":              {Endpoint: "https://objects.example", Bucket: "b", AccessKey: "a"},
		"a file without its folder":  {Endpoint: "https://objects.example", Bucket: "b", AccessKey: "a", SecretKey: "s", Files: []string{"unit.service"}},
	} {
		if _, err := s.SetSetupBackup(b); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s was taken: %v", what, err)
		}
	}
	passphrase, err := s.SetSetupBackup(SetupBackup{Endpoint: " https://objects.example/ ", Bucket: "setups", AccessKey: "access", SecretKey: "secret", Files: []string{" /etc/unit.service ", ""}})
	if err != nil || len(passphrase) < 30 {
		t.Fatalf("the first time: %q %v", passphrase, err)
	}
	v := s.SetupBackupSettings()
	if !v.Ready || v.Endpoint != "https://objects.example" || !v.SecretKeySet || !v.PassphraseSet || len(v.Files) != 1 || v.Files[0] != "/etc/unit.service" {
		t.Errorf("as an administrator sees it: %+v", v)
	}
	// Saved again without the secret key, it and the passphrase stay, and
	// the passphrase is not told again.
	again, err := s.SetSetupBackup(SetupBackup{Endpoint: "https://objects.example", Bucket: "other", AccessKey: "access", Days: 7})
	if err != nil || again != "" {
		t.Fatalf("saved again: %q %v", again, err)
	}
	// It is all there when the server is started again.
	s, err = OpenStore(path, &fakeForge{})
	if err != nil {
		t.Fatal(err)
	}
	if b := s.SetupBackup(); b.SecretKey != "secret" || b.Passphrase != passphrase || b.Bucket != "other" || b.Days != 7 {
		t.Errorf("after a restart: %+v", b)
	}
	// A new passphrase is another one, told once.
	if fresh, err := s.NewSetupPassphrase(); err != nil || fresh == passphrase || s.SetupBackup().Passphrase != fresh {
		t.Errorf("a new passphrase: %q %v", fresh, err)
	}
	// With nothing named, the setup is no longer backed up and the secrets are forgotten.
	if _, err := s.SetSetupBackup(SetupBackup{}); err != nil || s.SetupBackup().Ready() || s.SetupBackup().SecretKey != "" {
		t.Errorf("after it was stopped: %+v %v", s.SetupBackup(), err)
	}
	if _, err := s.NewSetupPassphrase(); !errors.Is(err, ErrInvalid) {
		t.Errorf("a passphrase for backups that go nowhere: %v", err)
	}
}
