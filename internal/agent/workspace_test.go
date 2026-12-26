package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A test Sprintless comes with runs its own command, unless the project's
// Makefile has a target for it.
func TestRunSuiteThatComesWithSprintless(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte("test-own:\n\t@echo from the Makefile\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := Workspace{Dir: dir}
	ctx := context.Background()

	if passed, summary, _ := ws.RunSuite(ctx, "types", ""); passed || !strings.Contains(summary, "no test-types target") {
		t.Errorf("no target and no command: %v, %q", passed, summary)
	}
	if passed, _, log := ws.RunSuite(ctx, "types", "echo in $(basename $PWD)"); !passed || log != "in "+filepath.Base(dir) {
		t.Errorf("the command: %v, %q, want it run in the project's folder", passed, log)
	}
	if passed, summary, _ := ws.RunSuite(ctx, "types", "exit 3"); passed || !strings.HasPrefix(summary, "Failed") {
		t.Errorf("a failing command: %v, %q", passed, summary)
	}
	if passed, _, log := ws.RunSuite(ctx, "own", "echo from Sprintless"); !passed || log != "from the Makefile" {
		t.Errorf("the Makefile's own target: %v, %q, want it to take the command's place", passed, log)
	}
}

func TestWriteEnv(t *testing.T) {
	dir := t.TempDir()
	ws := Workspace{Dir: dir}
	if _, err := ws.git("init", "-q"); err != nil {
		t.Fatal(err)
	}
	wrote, err := ws.WriteEnv("Local", "KEY=one\n")
	if err != nil || !wrote {
		t.Fatalf("first time: %v, %v", wrote, err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if !strings.HasPrefix(string(data), envMark) || !strings.HasSuffix(string(data), "\nKEY=one\n") {
		t.Errorf(".env = %q", data)
	}
	if info, _ := os.Stat(filepath.Join(dir, ".env")); info.Mode().Perm() != 0o600 {
		t.Errorf(".env can be read by others: %v", info.Mode())
	}
	// Git leaves it out, though the project never said so.
	if status, _ := ws.git("status", "--porcelain"); status != "" {
		t.Errorf("git sees %q", status)
	}
	if wrote, _ := ws.WriteEnv("Local", "KEY=one\n"); wrote {
		t.Error("wrote the same again")
	}
	if wrote, _ := ws.WriteEnv("Local", "KEY=two\n"); !wrote {
		t.Error("did not write a change")
	}
	// A file the developer wrote is theirs.
	os.WriteFile(filepath.Join(dir, ".env"), []byte("MINE=1\n"), 0o600)
	if wrote, err := ws.WriteEnv("Local", "KEY=three\n"); wrote || err == nil {
		t.Errorf("wrote over the developer's own file: %v, %v", wrote, err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, ".env")); string(data) != "MINE=1\n" {
		t.Errorf(".env = %q", data)
	}
}

// A folder remembers that make setup went well, and only then.
func TestSetupIsRemembered(t *testing.T) {
	ws := Workspace{Dir: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(ws.Dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(makefile string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(ws.Dir, "Makefile"), []byte(makefile), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("setup:\n\t@echo broken && false\n")
	if err := ws.Setup(context.Background()); err == nil || ws.IsSetUp() {
		t.Fatalf("a setup that failed: err = %v, remembered = %v", err, ws.IsSetUp())
	}
	// What make prints when mise is not on the machine is told apart, so it can be installed.
	write("setup:\n\t@echo 'make: mise: No such file or directory' && false\n")
	if err := ws.Setup(context.Background()); !errors.Is(err, ErrNoMise) {
		t.Fatalf("a setup without mise: %v, want ErrNoMise", err)
	}
	write("setup:\n\t@true\n")
	if err := ws.Setup(context.Background()); err != nil || !ws.IsSetUp() {
		t.Fatalf("a setup that went well: err = %v, remembered = %v", err, ws.IsSetUp())
	}
	// A change that asks for other packages has the folder set up again.
	if err := os.WriteFile(filepath.Join(ws.Dir, "package.json"), []byte(`{"dependencies":{"next":"16"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if ws.IsSetUp() {
		t.Fatal("the folder still counts as set up after its packages changed")
	}
	if err := ws.Setup(context.Background()); err != nil || !ws.IsSetUp() {
		t.Fatalf("set up again: err = %v, remembered = %v", err, ws.IsSetUp())
	}
}

// A project that has test data gets it whenever it is set up, and a project
// without the command is set up as before.
func TestSetupSeeds(t *testing.T) {
	ws := Workspace{Dir: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(ws.Dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(makefile string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(ws.Dir, "Makefile"), []byte(makefile), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	seeded := func() string {
		data, _ := os.ReadFile(filepath.Join(ws.Dir, "seeded"))
		return string(data)
	}
	write("setup:\n\t@true\n")
	if err := ws.Setup(context.Background()); err != nil || !ws.IsSetUp() || seeded() != "" {
		t.Fatalf("a project without test data: err = %v, remembered = %v, seeded %q", err, ws.IsSetUp(), seeded())
	}
	// After the setup, so the data goes in with what the setup installed.
	write("setup:\n\t@echo set up > installed\nseed:\n\t@cat installed >> seeded\n")
	if err := ws.Setup(context.Background()); err != nil || !ws.IsSetUp() || seeded() != "set up\n" {
		t.Fatalf("a project with test data: err = %v, remembered = %v, seeded %q", err, ws.IsSetUp(), seeded())
	}
	// Test data that does not go in is a setup that has not gone well.
	write("setup:\n\t@true\nseed:\n\t@echo the database is not there && false\n")
	if err := ws.Setup(context.Background()); err == nil || !strings.Contains(err.Error(), "make seed failed: the database is not there") || ws.IsSetUp() {
		t.Fatalf("test data that failed: err = %v, remembered = %v", err, ws.IsSetUp())
	}
	// Asked for by itself, it says what it does.
	write("seed:\n\t@echo three notes\n")
	var out strings.Builder
	if err := ws.Seed(context.Background(), &out); err != nil || out.String() != "→ make seed\nthree notes\n" {
		t.Fatalf("seeding by itself: %v, printed %q", err, out.String())
	}
}
