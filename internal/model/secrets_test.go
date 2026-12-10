package model

import (
	"errors"
	"strings"
	"testing"

	"github.com/OCM-digital/sprintless/internal/vault"
)

func TestSecretsAreForThoseAllowed(t *testing.T) {
	s := NewDemoStore()
	webshop(t, s)
	s.SetCreator("webshop", "Anna")
	s.SetCreator("webshop", "Jonas") // too late: it has one
	if _, err := s.SetRoles("Jonas", []string{RoleDeveloper}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetRoles("Mikkel", []string{RoleDevOps}, true); err != nil {
		t.Fatal(err)
	}

	// The creator may from the start, and an administrator always; nobody else.
	v, err := s.SetSecrets("webshop", "prod", "Anna", map[string]string{"STRIPE_KEY": "sk_live"})
	if err != nil || v.SecretVersions["prod"] != 1 || v.Creator != "Anna" {
		t.Fatalf("the creator sets them: %+v, %v", v.SecretVersions, err)
	}
	if got, err := s.Secrets("webshop", "prod", "Mikkel", vault.Viewed); err != nil || got["STRIPE_KEY"] != "sk_live" {
		t.Errorf("an administrator sees %v, %v", got, err)
	}
	// Nothing an administrator is left out of takes it away.
	if _, err := s.SetSecretAccess("webshop", "prod", "Anna", SecretAccess{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSecrets("webshop", "staging", "Mikkel", map[string]string{"DB_URL": "postgres://x"}); err != nil {
		t.Errorf("an administrator changes them: %v", err)
	}
	for _, who := range []string{"Jonas", "Sara", "nobody"} {
		if _, err := s.Secrets("webshop", "prod", who, vault.Viewed); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s sees them: %v, want ErrForbidden", who, err)
		}
	}

	// Only the creator and an administrator decide who else may.
	access := SecretAccess{View: []Grant{{Role: RoleDeveloper}}, Edit: []Grant{{User: "Mikkel"}}}
	if _, err := s.SetSecretAccess("webshop", "prod", "Jonas", access); !errors.Is(err, ErrForbidden) {
		t.Errorf("a developer decides: %v, want ErrForbidden", err)
	}
	if _, err := s.SetSecretAccess("webshop", "prod", "Mikkel", access); err != nil {
		t.Errorf("an administrator decides: %v", err)
	}
	if _, err := s.SetSecretAccess("webshop", "prod", "Anna", SecretAccess{View: []Grant{{User: "Sara"}}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("someone without access to the project: %v, want ErrInvalid", err)
	}
	if _, err := s.SetSecretAccess("webshop", "prod", "Anna", SecretAccess{View: []Grant{{Role: "boss"}}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a role that does not exist: %v, want ErrInvalid", err)
	}

	// A role lets its people see; seeing is not changing.
	if got, err := s.Secrets("webshop", "prod", "Jonas", vault.Viewed); err != nil || got["STRIPE_KEY"] != "sk_live" {
		t.Errorf("Jonas sees %v, %v", got, err)
	}
	if _, err := s.SetSecrets("webshop", "prod", "Jonas", map[string]string{}); !errors.Is(err, ErrForbidden) {
		t.Errorf("Jonas changes them: %v, want ErrForbidden", err)
	}
	// Whoever may change may see.
	if _, err := s.SetSecrets("webshop", "prod", "Mikkel", map[string]string{"STRIPE_KEY": "sk_new"}); err != nil {
		t.Error(err)
	}
	if got, _ := s.Secrets("webshop", "prod", "Mikkel", vault.Viewed); got["STRIPE_KEY"] != "sk_new" {
		t.Errorf("Mikkel sees %v", got)
	}
	// It is per environment.
	if _, err := s.Secrets("webshop", "staging", "Jonas", vault.Viewed); !errors.Is(err, ErrForbidden) {
		t.Errorf("Jonas sees staging: %v, want ErrForbidden", err)
	}

	if _, err := s.SetSecrets("webshop", "prod", "Anna", map[string]string{"not a name": "x"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a name with a space: %v, want ErrInvalid", err)
	}
	if _, err := s.Secrets("webshop", "merge", "Anna", vault.Viewed); !errors.Is(err, ErrNotFound) {
		t.Errorf("a gate is no environment: %v, want ErrNotFound", err)
	}

	// The log is for whoever decides.
	if log, _ := s.SecretLog("webshop", "prod", "Jonas"); len(log) != 0 {
		t.Errorf("Jonas reads the log: %+v", log)
	}
	if log, _ := s.SecretLog("webshop", "prod", "Anna"); len(log) < 4 || log[0].By != "Mikkel" {
		t.Errorf("log = %+v", log)
	}
}

func TestEnvFile(t *testing.T) {
	got := EnvFile(map[string]string{
		"B_URL":   "https://example.com/a?b=c",
		"A_PLAIN": "abc123",
		"C_SPACE": "two words $HOME",
		"D_QUOTE": "it's \"quoted\"\nand $more",
		"E_EMPTY": "",
	})
	want := "A_PLAIN=abc123\n" +
		"B_URL='https://example.com/a?b=c'\n" +
		"C_SPACE='two words $HOME'\n" +
		"D_QUOTE=\"it's \\\"quoted\\\"\\nand \\$more\"\n" +
		"E_EMPTY=\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// keeper is a GitHub that remembers the secrets it was given.
type keeper struct {
	fakeForge
	got   map[string]string
	gone  []string
	env   string
	gitea bool // a Gitea, which has no secrets per environment
}

func (k *keeper) KeepsSecrets() bool { return !k.gitea }

func (k *keeper) SetEnvironmentSecrets(name, environment string, values map[string]string, gone []string) error {
	k.env, k.got, k.gone = name+"/"+environment, values, gone
	return nil
}

func TestSecretsCopiedToGitHub(t *testing.T) {
	s := NewDemoStore()
	webshop(t, s)
	if _, err := s.SetSecrets("webshop", "staging", "", map[string]string{"A": "1", "B": "2"}); err != nil {
		t.Fatal(err)
	}
	// Made-up projects have no GitHub.
	if _, err := s.SetSecretAccess("webshop", "staging", "", SecretAccess{GitHub: true}); !errors.Is(err, ErrInvalid) {
		t.Errorf("without GitHub: %v, want ErrInvalid", err)
	}
	k := &keeper{}
	s.Forge = k
	// Turned on, GitHub gets what there is; after that, every change.
	if _, err := s.SetSecretAccess("webshop", "staging", "", SecretAccess{GitHub: true}); err != nil {
		t.Fatal(err)
	}
	if k.env != "webshop/staging" || len(k.got) != 2 || k.got["A"] != "1" {
		t.Errorf("GitHub got %v for %s", k.got, k.env)
	}
	if _, err := s.SetSecrets("webshop", "staging", "", map[string]string{"A": "3"}); err != nil {
		t.Fatal(err)
	}
	if len(k.got) != 1 || k.got["A"] != "3" || len(k.gone) != 1 || k.gone[0] != "B" {
		t.Errorf("after a change GitHub got %v and lost %v", k.got, k.gone)
	}
	// An environment that does not copy is left out of it.
	k.env = ""
	if _, err := s.SetSecrets("webshop", "prod", "", map[string]string{"A": "1"}); err != nil || k.env != "" {
		t.Errorf("prod was copied to %q: %v", k.env, err)
	}

	// A Gitea has nowhere to copy to: turning it on is refused, and saving
	// an environment that was turned on before saves without a copy.
	k.gitea = true
	if _, err := s.SetSecretAccess("webshop", "prod", "", SecretAccess{GitHub: true}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "Gitea") {
		t.Errorf("turned on for a Gitea: %v", err)
	}
	if _, err := s.SetSecrets("webshop", "staging", "", map[string]string{"A": "4"}); err != nil || k.got["A"] != "3" {
		t.Errorf("saved on a Gitea: %v, the copy has %v", err, k.got)
	}
	if s.CopiesSecrets() {
		t.Error("a Gitea is said to take copies of secrets")
	}
}
