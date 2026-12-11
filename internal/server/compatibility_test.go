package server

import (
	"strings"
	"testing"

	"github.com/OCM-digital/sprintless/internal/model"
)

func TestCompatibilityIsOnlyAskedForWhereItCanBe(t *testing.T) {
	store := model.NewDemoStore()
	h := New(store, nil, nil)

	if rec := do(t, h, "GET", "/api/projects/webshop/compatibility", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"none"`) {
		t.Fatalf("nothing is suggested yet: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "POST", "/api/projects/webshop/compatibility", `{}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), "Anthropic key") {
		t.Errorf("without a key: %d %s", rec.Code, rec.Body)
	}
	store.SetAnthropicKey("sk-test")
	// Made-up projects have no repository to read or change.
	if rec := do(t, h, "POST", "/api/projects/webshop/compatibility", `{}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), "made up") {
		t.Errorf("a made-up project: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "POST", "/api/projects/webshop/compatibility/approve", `{"commit":"abc"}`); rec.Code != 400 {
		t.Errorf("approving what was never suggested: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "GET", "/api/projects/webshop/compatibility", ""); !strings.Contains(rec.Body.String(), `"state":"none"`) {
		t.Errorf("still nothing: %s", rec.Body)
	}
}
