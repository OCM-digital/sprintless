package vault

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestVault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.vault")
	key := NewKey()
	v, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	names, err := v.Set("webshop", "prod", "Anna", map[string]string{"STRIPE_KEY": "sk_live_123", "DATABASE_URL": "postgres://prod"})
	if err != nil || !slices.Equal(names, []string{"DATABASE_URL", "STRIPE_KEY"}) {
		t.Fatalf("Set = %v, %v", names, err)
	}
	if _, err := v.Set("webshop", "local", "Anna", map[string]string{"STRIPE_KEY": "sk_test_456"}); err != nil {
		t.Fatal(err)
	}

	// Nothing that is a secret is readable in the file.
	data, _ := os.ReadFile(path)
	for _, secret := range []string{"sk_live_123", "postgres://prod", "sk_test_456"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("the file holds %q as it is", secret)
		}
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("the file can be read by others: %v", info.Mode())
	}

	// Opened again with the key, it gives them back, each environment its own.
	v, err = Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	got, err := v.Get("webshop", "prod", "Jonas", Viewed)
	if err != nil || got["STRIPE_KEY"] != "sk_live_123" || got["DATABASE_URL"] != "postgres://prod" || len(got) != 2 {
		t.Errorf("prod = %v, %v", got, err)
	}
	if got, _ := v.Get("webshop", "local", "Jonas", Fetched); got["STRIPE_KEY"] != "sk_test_456" {
		t.Errorf("local = %v", got)
	}
	if got, err := v.Get("webshop", "staging", "", Viewed); err != nil || len(got) != 0 {
		t.Errorf("an environment with none: %v, %v", got, err)
	}

	// Only what changes is told, and only that counts as a change.
	if names, _ := v.Set("webshop", "prod", "Anna", map[string]string{"STRIPE_KEY": "sk_live_123", "DATABASE_URL": "postgres://prod"}); names != nil || v.Version("webshop", "prod") != 1 {
		t.Errorf("saving the same again: %v, version %d", names, v.Version("webshop", "prod"))
	}
	names, _ = v.Set("webshop", "prod", "Anna", map[string]string{"STRIPE_KEY": "sk_live_789", "NEW": "x"})
	if !slices.Equal(names, []string{"DATABASE_URL", "NEW", "STRIPE_KEY"}) || v.Version("webshop", "prod") != 2 {
		t.Errorf("changed = %v, version %d", names, v.Version("webshop", "prod"))
	}

	// The log tells who did what, newest first, and never a value.
	log := v.Log("webshop", "prod", 10)
	if len(log) != 3 || log[0].What != Changed || log[0].By != "Anna" || log[1].What != Viewed || log[1].By != "Jonas" {
		t.Errorf("log = %+v", log)
	}

	// With another key it does not open at all.
	if _, err := Open(path, NewKey()); !errors.Is(err, ErrKey) {
		t.Errorf("with another key: %v, want ErrKey", err)
	}
	if _, err := Open(path, "too short"); err == nil {
		t.Error("a key that is no key was taken")
	}

	if err := v.Remove("webshop", "prod"); err != nil {
		t.Fatal(err)
	}
	if got, _ := v.Get("webshop", "prod", "", Viewed); len(got) != 0 {
		t.Errorf("after removing: %v", got)
	}
}

// A value cannot be moved to another environment in the file and read there.
func TestValuesBelongToTheirEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.vault")
	key := NewKey()
	v, _ := Open(path, key)
	v.Set("webshop", "prod", "", map[string]string{"KEY": "secret"})
	v.Set("webshop", "local", "", map[string]string{"KEY": "harmless"})
	v.data.Environments["webshop/local"] = v.data.Environments["webshop/prod"]
	v.save()
	if _, err := Open(path, key); !errors.Is(err, ErrKey) {
		t.Errorf("prod's secrets under local's name: %v, want ErrKey", err)
	}
}

func TestLoadKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "vault-key")
	first, err := LoadKey(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadKey(path)
	if err != nil || first != second {
		t.Errorf("the key changed between runs: %v", err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("the key can be read by others: %v", info.Mode())
	}
	if _, err := Open("", first); err != nil {
		t.Error(err)
	}
}
