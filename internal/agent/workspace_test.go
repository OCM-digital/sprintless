package agent

import (
	"context"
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
