package agent

import (
	"strings"
	"testing"
)

func TestMissingTool(t *testing.T) {
	for printed, want := range map[string]string{
		"mise exec -- npm run test:unit\nmake: mise: No such file or directory\nmake: *** [test-unit] Error 1": "mise is not installed",
		"sh: 1: playwright: not found":                     "playwright is not installed",
		"bash: line 1: pnpm: command not found":            "pnpm is not installed",
		"FAIL lib/greeting.test.ts\nexpected 1 to equal 2": "",
		"make: *** No rule to make target 'test-unit'":     "",
	} {
		if got := missingTool(printed); !strings.HasPrefix(got, want) || (want == "") != (got == "") {
			t.Errorf("missingTool(%q) = %q, want it to start with %q", printed, got, want)
		}
	}
}
